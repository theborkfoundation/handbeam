package agent

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Direct DRM plane capture. This uses the legacy GETFB path available on the
// R36S 4.4 kernel instead of going through ffmpeg's kmsgrab input, and copies
// the active plane framebuffer to CPU memory. During DRM handovers,
// GETPLANE/GETFB can briefly fail or report no framebuffer; the last captured
// frame is returned until a new framebuffer is available.

const (
	drmIoctlGetPlaneResources = 0xc01064b5
	drmIoctlGetPlane          = 0xc02064b6
	drmIoctlGetFB             = 0xc01c64ad
	drmIoctlPrimeHandleToFD   = 0xc00c642d
	drmIoctlSetClientCap      = 0x4010640d
	drmIoctlDropMaster        = 0x641f

	drmClientCapUniversalPlanes = 2
)

type drmSetClientCap struct {
	capability uint32
	_          uint32
	value      uint64
}

type drmModeGetPlaneResources struct {
	planeIDPtr  uint64
	countPlanes uint32
	_           uint32
}

type drmModeGetPlane struct {
	planeID          uint32
	crtcID           uint32
	fbID             uint32
	possibleCRTCs    uint32
	gammaSize        uint32
	countFormatTypes uint32
	formatTypePtr    uint64
}

type drmModeFBCmd struct {
	fbID   uint32
	width  uint32
	height uint32
	pitch  uint32
	bpp    uint32
	depth  uint32
	handle uint32
}

type drmPrimeHandle struct {
	handle uint32
	flags  uint32
	fd     int32
}

func drmIoctl(fd int, req uint64, arg unsafe.Pointer) error {
	for {
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(req), uintptr(arg))
		if errno == unix.EINTR {
			continue
		}
		if errno != 0 {
			return errno
		}
		runtime.KeepAlive(arg)
		return nil
	}
}

func openDRM(device string) (int, error) {
	fd, err := unix.Open(device, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	// Opening a primary node when no DRM master exists makes this fd the
	// master. Capture is read-only and must never hold the master token away
	// from EmulationStation, the loading image, or RetroArch.
	_, _, _ = unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(drmIoctlDropMaster), 0)
	cap := drmSetClientCap{capability: drmClientCapUniversalPlanes, value: 1}
	_ = drmIoctl(fd, drmIoctlSetClientCap, unsafe.Pointer(&cap))
	return fd, nil
}

type drmSource struct {
	mu      sync.Mutex
	device  string
	planeID uint32
	width   int
	height  int
	frame   []byte
	info    FrameInfo
	closed  bool
}

func drmPlaneIDs(fd int) ([]uint32, error) {
	res := drmModeGetPlaneResources{}
	if err := drmIoctl(fd, drmIoctlGetPlaneResources, unsafe.Pointer(&res)); err != nil {
		return nil, err
	}
	if res.countPlanes == 0 {
		return nil, nil
	}
	ids := make([]uint32, res.countPlanes)
	res.planeIDPtr = uint64(uintptr(unsafe.Pointer(&ids[0])))
	if err := drmIoctl(fd, drmIoctlGetPlaneResources, unsafe.Pointer(&res)); err != nil {
		return nil, err
	}
	runtime.KeepAlive(ids)
	return ids[:res.countPlanes], nil
}

func drmFindActivePlane(fd int) (uint32, error) {
	ids, err := drmPlaneIDs(fd)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		plane := drmModeGetPlane{planeID: id}
		if err := drmIoctl(fd, drmIoctlGetPlane, unsafe.Pointer(&plane)); err != nil {
			continue
		}
		if plane.fbID != 0 && plane.crtcID != 0 {
			return id, nil
		}
	}
	return 0, errors.New("no active DRM plane with a framebuffer")
}

func NewDRMSource(cfg *Config) (*drmSource, error) {
	device := cfg.KMSDevice
	if device == "" {
		device = "/dev/dri/card0"
	}
	fd, err := openDRM(device)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", device, err)
	}
	defer unix.Close(fd)
	fail := func(err error) (*drmSource, error) {
		return nil, err
	}

	planeID, err := drmFindActivePlane(fd)
	if err != nil {
		return fail(fmt.Errorf("%s: %w", device, err))
	}
	plane := drmModeGetPlane{planeID: planeID}
	if err := drmIoctl(fd, drmIoctlGetPlane, unsafe.Pointer(&plane)); err != nil {
		return fail(fmt.Errorf("%s: get plane %d: %w", device, planeID, err))
	}
	fb := drmModeFBCmd{fbID: plane.fbID}
	if err := drmIoctl(fd, drmIoctlGetFB, unsafe.Pointer(&fb)); err != nil {
		return fail(fmt.Errorf("%s: get framebuffer %d: %w", device, plane.fbID, err))
	}
	if fb.width == 0 || fb.height == 0 || fb.bpp != 32 || fb.pitch < fb.width*4 {
		return fail(fmt.Errorf("%s: unsupported framebuffer %dx%d bpp=%d pitch=%d", device, fb.width, fb.height, fb.bpp, fb.pitch))
	}

	return &drmSource{
		device:  device,
		planeID: planeID,
		width:   int(fb.width),
		height:  int(fb.height),
		frame:   make([]byte, int(fb.width)*int(fb.height)*4),
		info: FrameInfo{
			PixFmt: "bgra",
			Width:  int(fb.width),
			Height: int(fb.height),
		},
	}, nil
}

func (s *drmSource) Info() FrameInfo {
	return s.info
}

func (s *drmSource) NextFrame(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("drm source closed")
	}

	// Open and close the DRM node around every frame. When no other DRM
	// client is present during a KMSDRM handover, closing our client lets
	// the kernel run its last-close restore so the connector stays bound to
	// an encoder before RetroArch initializes.
	fd, err := openDRM(s.device)
	if err != nil {
		return s.frame, nil
	}
	defer unix.Close(fd)

	plane := drmModeGetPlane{planeID: s.planeID}
	if err := drmIoctl(fd, drmIoctlGetPlane, unsafe.Pointer(&plane)); err != nil {
		return s.frame, nil
	}
	if plane.fbID == 0 || plane.crtcID == 0 {
		return s.frame, nil
	}
	fb := drmModeFBCmd{fbID: plane.fbID}
	if err := drmIoctl(fd, drmIoctlGetFB, unsafe.Pointer(&fb)); err != nil {
		return s.frame, nil
	}
	if int(fb.width) != s.width || int(fb.height) != s.height ||
		fb.bpp != 32 || int(fb.pitch) < s.width*4 {
		return s.frame, nil
	}
	prime := drmPrimeHandle{handle: fb.handle}
	if err := drmIoctl(fd, drmIoctlPrimeHandleToFD, unsafe.Pointer(&prime)); err != nil || prime.fd < 0 {
		if prime.fd >= 0 {
			_ = unix.Close(int(prime.fd))
		}
		return s.frame, nil
	}
	dmaFD := int(prime.fd)
	size := int(fb.height * fb.pitch)
	data, err := unix.Mmap(dmaFD, 0, size, unix.PROT_READ, unix.MAP_SHARED)
	if err != nil {
		_ = unix.Close(dmaFD)
		return s.frame, nil
	}
	for y := 0; y < s.height; y++ {
		dst := s.frame[y*s.width*4 : (y+1)*s.width*4]
		src := data[y*int(fb.pitch) : y*int(fb.pitch)+s.width*4]
		copy(dst, src)
	}
	_ = unix.Munmap(data)
	_ = unix.Close(dmaFD)
	return s.frame, nil
}

func (s *drmSource) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}
