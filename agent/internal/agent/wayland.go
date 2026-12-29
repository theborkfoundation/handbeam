package agent

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Minimal Wayland client implementing the parts of the core protocol and
// wlr-screencopy-unstable-v1 needed to capture a wlroots output.

const (
	wlDisplayID = 1

	wlShmFormatARGB8888 = 0
	wlShmFormatXRGB8888 = 1
	wlShmFormatXBGR8888 = 0x34324258
	wlShmFormatABGR8888 = 0x34324241

	wlrScreencopyManager = "zwlr_screencopy_manager_v1"
)

type waylandGlobal struct {
	name    uint32
	iface   string
	version uint32
}

type waylandFrameEvent struct {
	opcode uint16
	u32s   []uint32
}

type waylandOutput struct {
	id     uint32
	name   string
	width  int
	height int
}

type wlShmBuffer struct {
	poolID   uint32
	bufferID uint32
	data     []byte
	format   uint32
	width    int
	height   int
	stride   int
}

type waylandConn struct {
	conn *net.UnixConn

	writeMu sync.Mutex
	nextID  uint32

	mu        sync.Mutex
	globals   []waylandGlobal
	outputs   map[uint32]*waylandOutput
	callbacks map[uint32]chan uint32
	frames    map[uint32]chan waylandFrameEvent
	registry  uint32
	shmID     uint32
	manager   uint32

	errOnce sync.Once
	errCh   chan error
	closed  bool
}

type wlReader struct {
	b   []byte
	off int
}

func (r *wlReader) u32() uint32 {
	if r.off+4 > len(r.b) {
		return 0
	}
	v := binary.LittleEndian.Uint32(r.b[r.off : r.off+4])
	r.off += 4
	return v
}

func (r *wlReader) i32() int32 { return int32(r.u32()) }

func (r *wlReader) str() string {
	n := int(r.u32())
	if n <= 0 || r.off+n > len(r.b) {
		return ""
	}
	s := string(r.b[r.off : r.off+n-1])
	r.off += (n + 3) &^ 3
	return s
}

func putU32(buf []byte, v uint32) []byte {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], v)
	return append(buf, tmp[:]...)
}

func putI32(buf []byte, v int32) []byte { return putU32(buf, uint32(v)) }

func putStr(buf []byte, s string) []byte {
	withNul := append([]byte(s), 0)
	buf = putU32(buf, uint32(len(withNul)))
	buf = append(buf, withNul...)
	for len(buf)%4 != 0 {
		buf = append(buf, 0)
	}
	return buf
}

func waylandSocketPath(display string) (string, error) {
	if display == "" {
		display = os.Getenv("WAYLAND_DISPLAY")
	}
	if display == "" {
		display = "wayland-0"
	}
	if filepath.IsAbs(display) {
		return display, nil
	}
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	return filepath.Join(runtimeDir, display), nil
}

func dialWayland(display string) (*waylandConn, error) {
	path, err := waylandSocketPath(display)
	if err != nil {
		return nil, err
	}
	addr := &net.UnixAddr{Name: path, Net: "unix"}
	conn, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		return nil, fmt.Errorf("connect to Wayland display %s: %w", path, err)
	}
	w := &waylandConn{
		conn:      conn,
		nextID:    2,
		outputs:   make(map[uint32]*waylandOutput),
		callbacks: make(map[uint32]chan uint32),
		frames:    make(map[uint32]chan waylandFrameEvent),
		errCh:     make(chan error, 1),
	}
	go w.readLoop()
	return w, nil
}

func (w *waylandConn) allocID() uint32 {
	id := w.nextID
	w.nextID++
	return id
}

func (w *waylandConn) fail(err error) {
	w.errOnce.Do(func() {
		w.errCh <- err
		w.conn.Close()
	})
}

func (w *waylandConn) send(obj uint32, opcode uint16, payload []byte, fds ...int) error {
	size := 8 + len(payload)
	msg := make([]byte, size)
	binary.LittleEndian.PutUint32(msg[0:4], obj)
	binary.LittleEndian.PutUint32(msg[4:8], (uint32(size)<<16)|uint32(opcode))
	copy(msg[8:], payload)

	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	if len(fds) > 0 {
		_, _, err := w.conn.WriteMsgUnix(msg, unix.UnixRights(fds...), nil)
		return err
	}
	_, err := w.conn.Write(msg)
	return err
}

func (w *waylandConn) readLoop() {
	var pending []byte
	tmp := make([]byte, 64*1024)
	oob := make([]byte, 1024)
	for {
		n, oobn, _, _, err := w.conn.ReadMsgUnix(tmp, oob)
		if oobn > 0 {
			if msgs, parseErr := unix.ParseSocketControlMessage(oob[:oobn]); parseErr == nil {
				for _, m := range msgs {
					if fds, parseErr := unix.ParseUnixRights(&m); parseErr == nil {
						for _, fd := range fds {
							_ = unix.Close(fd)
						}
					}
				}
			}
		}
		if n > 0 {
			pending = append(pending, tmp[:n]...)
			pending = w.dispatchMessages(pending)
		}
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				w.fail(fmt.Errorf("Wayland connection closed: %w", err))
			}
			return
		}
	}
}

func (w *waylandConn) dispatchMessages(buf []byte) []byte {
	off := 0
	for len(buf)-off >= 8 {
		obj := binary.LittleEndian.Uint32(buf[off : off+4])
		word := binary.LittleEndian.Uint32(buf[off+4 : off+8])
		size := int(word >> 16)
		opcode := uint16(word & 0xffff)
		if size < 8 || off+size > len(buf) {
			break
		}
		payload := buf[off+8 : off+size]
		w.dispatch(obj, opcode, payload)
		off += size
	}
	if off == 0 {
		return buf
	}
	return append([]byte(nil), buf[off:]...)
}

func (w *waylandConn) dispatch(obj uint32, opcode uint16, payload []byte) {
	r := &wlReader{b: payload}
	switch obj {
	case wlDisplayID:
		if opcode == 0 {
			objID := r.u32()
			code := r.u32()
			msg := r.str()
			w.fail(fmt.Errorf("Wayland protocol error on object %d (code %d): %s", objID, code, msg))
		}
		return
	}

	w.mu.Lock()
	registry := w.registry
	shmID := w.shmID
	output := w.outputs[obj]
	cb, isCB := w.callbacks[obj]
	frameCh, isFrame := w.frames[obj]
	w.mu.Unlock()

	switch {
	case registry != 0 && obj == registry:
		if opcode == 0 {
			name := r.u32()
			iface := r.str()
			version := r.u32()
			w.mu.Lock()
			w.globals = append(w.globals, waylandGlobal{name: name, iface: iface, version: version})
			w.mu.Unlock()
		}
	case shmID != 0 && obj == shmID:
		// wl_shm.format events are informational.
	case output != nil:
		switch opcode {
		case 0: // geometry
			_ = r.i32()
			_ = r.i32()
			_ = r.i32()
			_ = r.i32()
			_ = r.i32()
			_ = r.str()
			_ = r.str()
			_ = r.i32()
		case 1: // mode
			flags := r.u32()
			width := r.i32()
			height := r.i32()
			_ = r.i32()
			w.mu.Lock()
			if flags&1 != 0 || output.width == 0 {
				output.width = int(width)
				output.height = int(height)
			}
			w.mu.Unlock()
		case 3: // scale
			_ = r.i32()
		case 4: // name
			name := r.str()
			w.mu.Lock()
			output.name = name
			w.mu.Unlock()
		case 5: // description
			_ = r.str()
		}
	case isCB && opcode == 0:
		select {
		case cb <- r.u32():
		default:
		}
	case isFrame:
		ev := waylandFrameEvent{opcode: opcode}
		switch opcode {
		case 0: // buffer: format, width, height, stride
			ev.u32s = []uint32{r.u32(), r.u32(), r.u32(), r.u32()}
		case 1: // flags
			ev.u32s = []uint32{r.u32()}
		case 2: // ready
			ev.u32s = []uint32{r.u32(), r.u32(), r.u32()}
		case 3: // failed
		}
		select {
		case frameCh <- ev:
		default:
		}
	}
}

func (w *waylandConn) syncRoundtrip(timeout time.Duration) error {
	id := w.allocID()
	ch := make(chan uint32, 1)
	w.mu.Lock()
	w.callbacks[id] = ch
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		delete(w.callbacks, id)
		w.mu.Unlock()
	}()

	if err := w.send(wlDisplayID, 0, putU32(nil, id)); err != nil { // wl_display.sync
		return err
	}
	select {
	case <-ch:
		return nil
	case err := <-w.errCh:
		return err
	case <-time.After(timeout):
		return errors.New("timed out waiting for Wayland roundtrip")
	}
}

func (w *waylandConn) bind(registry uint32, global waylandGlobal, version uint32, iface string, id uint32) error {
	payload := putU32(nil, global.name)
	payload = putStr(payload, iface)
	payload = putU32(payload, version)
	payload = putU32(payload, id)
	return w.send(registry, 0, payload)
}

type WaylandFrame struct {
	Data   []byte
	PixFmt string
	Width  int
	Height int
}

type WaylandSource struct {
	conn     *waylandConn
	outputID uint32
	output   string
	buffer   *wlShmBuffer
	pending  *WaylandFrame
	info     FrameInfo
	closed   bool
}

func NewWaylandSource(cfg *Config) (*WaylandSource, error) {
	conn, err := dialWayland(cfg.WaylandDisplay)
	if err != nil {
		return nil, err
	}
	src := &WaylandSource{conn: conn}
	if err := src.initialize(cfg.WaylandOutput); err != nil {
		conn.conn.Close()
		return nil, err
	}

	frame, err := src.captureFrame(3 * time.Second)
	if err != nil {
		src.Close()
		return nil, err
	}
	src.pending = frame
	src.info = FrameInfo{PixFmt: frame.PixFmt, Width: frame.Width, Height: frame.Height}
	return src, nil
}

func (s *WaylandSource) initialize(wantOutput string) error {
	w := s.conn
	registry := w.allocID()
	w.mu.Lock()
	w.registry = registry
	w.mu.Unlock()
	if err := w.send(wlDisplayID, 1, putU32(nil, registry)); err != nil { // get_registry
		return err
	}
	if err := w.syncRoundtrip(3 * time.Second); err != nil {
		return err
	}

	w.mu.Lock()
	globals := append([]waylandGlobal(nil), w.globals...)
	w.mu.Unlock()

	var outputs []waylandGlobal
	for _, g := range globals {
		switch g.iface {
		case "wl_shm":
			if w.shmID == 0 {
				id := w.allocID()
				w.shmID = id
				if err := w.bind(registry, g, 1, "wl_shm", id); err != nil {
					return err
				}
			}
		case wlrScreencopyManager:
			if w.manager == 0 {
				id := w.allocID()
				w.manager = id
				if err := w.bind(registry, g, 1, wlrScreencopyManager, id); err != nil {
					return err
				}
			}
		case "wl_output":
			outputs = append(outputs, g)
		}
	}
	if w.shmID == 0 || w.manager == 0 {
		return errors.New("compositor does not expose wl_shm and wlr-screencopy-unavailable compositor support is required")
	}
	if len(outputs) == 0 {
		return errors.New("Wayland compositor exposes no wl_output")
	}

	ids := make([]uint32, 0, len(outputs))
	for _, g := range outputs {
		version := g.version
		if version > 4 {
			version = 4
		}
		id := w.allocID()
		out := &waylandOutput{id: id}
		w.mu.Lock()
		w.outputs[id] = out
		w.mu.Unlock()
		if err := w.bind(registry, g, version, "wl_output", id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := w.syncRoundtrip(3 * time.Second); err != nil {
		return err
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.outputs) == 0 {
		return errors.New("failed to bind Wayland output")
	}
	for _, id := range ids {
		out := w.outputs[id]
		if wantOutput != "" {
			if out.name == wantOutput {
				s.outputID = id
				s.output = out.name
				return nil
			}
			continue
		}
		if s.outputID == 0 {
			s.outputID = id
			s.output = out.name
		}
	}
	if s.outputID == 0 {
		return fmt.Errorf("Wayland output %q not found", wantOutput)
	}
	return nil
}

func (s *WaylandSource) Info() FrameInfo { return s.info }

func (s *WaylandSource) NextFrame(ctx context.Context) ([]byte, error) {
	if s.pending != nil {
		frame := s.pending.Data
		s.pending = nil
		return frame, nil
	}
	type result struct {
		frame *WaylandFrame
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		f, err := s.captureFrame(3 * time.Second)
		ch <- result{frame: f, err: err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		if r.frame.Width != s.info.Width || r.frame.Height != s.info.Height || r.frame.PixFmt != s.info.PixFmt {
			return nil, errors.New("Wayland output geometry or format changed")
		}
		return r.frame.Data, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *WaylandSource) captureFrame(timeout time.Duration) (*WaylandFrame, error) {
	w := s.conn
	frameID := w.allocID()
	evCh := make(chan waylandFrameEvent, 16)
	w.mu.Lock()
	w.frames[frameID] = evCh
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		delete(w.frames, frameID)
		w.mu.Unlock()
	}()

	payload := putU32(nil, frameID)
	payload = putI32(payload, 0) // overlay_cursor
	payload = putU32(payload, s.outputID)
	if err := w.send(w.manager, 0, payload); err != nil { // capture_output
		return nil, err
	}

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	var flags uint32
	for {
		select {
		case ev := <-evCh:
			switch ev.opcode {
			case 0: // buffer(format, width, height, stride)
				if len(ev.u32s) != 4 {
					return nil, errors.New("short screencopy buffer event")
				}
				format, width, height, stride := ev.u32s[0], int(ev.u32s[1]), int(ev.u32s[2]), int(ev.u32s[3])
				buf, err := s.ensureBuffer(format, width, height, stride)
				if err != nil {
					return nil, err
				}
				if err := w.send(frameID, 0, putU32(nil, buf.bufferID)); err != nil { // frame.copy
					return nil, err
				}
			case 1: // flags
				if len(ev.u32s) == 1 {
					flags = ev.u32s[0]
				}
			case 2: // ready
				_ = w.send(frameID, 1, nil) // frame.destroy
				return s.frameFromBuffer(flags)
			case 3: // failed
				_ = w.send(frameID, 1, nil)
				return nil, errors.New("compositor failed to copy the Wayland frame")
			}
		case err := <-w.errCh:
			return nil, err
		case <-deadline.C:
			return nil, errors.New("timed out waiting for screencopy frame")
		}
	}
}

func (s *WaylandSource) ensureBuffer(format uint32, width, height, stride int) (*wlShmBuffer, error) {
	w := s.conn
	if s.buffer != nil && s.buffer.format == format && s.buffer.width == width &&
		s.buffer.height == height && s.buffer.stride == stride {
		return s.buffer, nil
	}
	if s.buffer != nil {
		_ = w.send(s.buffer.bufferID, 0, nil) // wl_buffer.destroy
		_ = w.send(s.buffer.poolID, 1, nil)   // wl_shm_pool.destroy
		_ = unix.Munmap(s.buffer.data)
		s.buffer = nil
	}
	if shmPixFormat(format) == "" {
		return nil, fmt.Errorf("unsupported wl_shm format 0x%x", format)
	}
	size := stride * height
	fd, err := unix.MemfdCreate("handbeam-shm", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("memfd_create: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = unix.Close(fd)
		}
	}()
	if err := unix.Ftruncate(fd, int64(size)); err != nil {
		return nil, fmt.Errorf("ftruncate shm: %w", err)
	}
	data, err := unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		return nil, fmt.Errorf("mmap shm: %w", err)
	}

	poolID := w.allocID()
	payload := putU32(nil, poolID)
	payload = putI32(payload, int32(size))
	if err := w.send(w.shmID, 0, payload, fd); err != nil { // wl_shm.create_pool
		_ = unix.Munmap(data)
		return nil, err
	}
	bufferID := w.allocID()
	payload = putU32(nil, bufferID)
	payload = putI32(payload, 0)
	payload = putI32(payload, int32(width))
	payload = putI32(payload, int32(height))
	payload = putI32(payload, int32(stride))
	payload = putU32(payload, format)
	if err := w.send(poolID, 0, payload); err != nil { // wl_shm_pool.create_buffer
		_ = unix.Munmap(data)
		return nil, err
	}
	ok = true
	s.buffer = &wlShmBuffer{
		poolID:   poolID,
		bufferID: bufferID,
		data:     data,
		format:   format,
		width:    width,
		height:   height,
		stride:   stride,
	}
	return s.buffer, nil
}

func shmPixFormat(format uint32) string {
	switch format {
	case wlShmFormatXRGB8888:
		return "bgr0"
	case wlShmFormatARGB8888:
		return "bgra"
	case wlShmFormatXBGR8888:
		return "rgb0"
	case wlShmFormatABGR8888:
		return "rgba"
	default:
		return ""
	}
}

func (s *WaylandSource) frameFromBuffer(flags uint32) (*WaylandFrame, error) {
	buf := s.buffer
	pixFmt := shmPixFormat(buf.format)
	if pixFmt == "" {
		return nil, fmt.Errorf("unsupported wl_shm format 0x%x", buf.format)
	}
	rowBytes := buf.width * 4
	if buf.stride == rowBytes && flags&1 == 0 {
		return &WaylandFrame{
			Data:   buf.data[:buf.height*buf.stride],
			PixFmt: pixFmt,
			Width:  buf.width,
			Height: buf.height,
		}, nil
	}
	out := make([]byte, rowBytes*buf.height)
	for y := 0; y < buf.height; y++ {
		srcY := y
		if flags&1 != 0 {
			srcY = buf.height - 1 - y
		}
		src := buf.data[srcY*buf.stride : srcY*buf.stride+rowBytes]
		copy(out[y*rowBytes:(y+1)*rowBytes], src)
	}
	return &WaylandFrame{Data: out, PixFmt: pixFmt, Width: buf.width, Height: buf.height}, nil
}

func (s *WaylandSource) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.buffer != nil {
		_ = s.conn.send(s.buffer.bufferID, 0, nil)
		_ = s.conn.send(s.buffer.poolID, 1, nil)
		_ = unix.Munmap(s.buffer.data)
		s.buffer = nil
	}
	if s.conn != nil && s.conn.conn != nil {
		_ = s.conn.conn.Close()
	}
	return nil
}
