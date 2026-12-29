package agent

import (
	"encoding/binary"
	"fmt"
	"log"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	evSyn = 0x00
	evKey = 0x01
	evAbs = 0x03

	synReport = 0x00

	btnSouth  = 0x130
	btnEast   = 0x131
	btnNorth  = 0x133
	btnWest   = 0x134
	btnTL     = 0x136
	btnTR     = 0x137
	btnTL2    = 0x138
	btnTR2    = 0x139
	btnSelect = 0x13a
	btnStart  = 0x13b
	btnMode   = 0x13c
	btnThumbL = 0x13d
	btnThumbR = 0x13e
	btnTouch  = 0x14a

	absX    = 0x00
	absY    = 0x01
	absZ    = 0x02
	absRX   = 0x03
	absRY   = 0x04
	absRZ   = 0x05
	absHatX = 0x10 // ABS_HAT0X
	absHatY = 0x11 // ABS_HAT0Y

	absMtSlot       = 0x2f // ABS_MT_SLOT
	absMtPositionX  = 0x35 // ABS_MT_POSITION_X
	absMtPositionY  = 0x36 // ABS_MT_POSITION_Y
	absMtTrackingID = 0x39 // ABS_MT_TRACKING_ID
	absMtPressure   = 0x3a // ABS_MT_PRESSURE

	busUSB = 0x03

	stickMax   = 32767
	triggerMax = 255

	inputPropDirect = 0x01

	uiSetEvBit   = 0x40045564
	uiSetKeyBit  = 0x40045565
	uiSetAbsBit  = 0x40045567
	uiSetPropBit = 0x4004556e
	uiDevSetup   = 0x405c5503
	uiAbsSetup   = 0x401c5504
	uiDevCreate  = 0x5501
	uiDevDestroy = 0x5502
)

type uinputInputID struct {
	Bustype uint16
	Vendor  uint16
	Product uint16
	Version uint16
}

type uinputSetup struct {
	ID           uinputInputID
	Name         [80]byte
	FFEffectsMax uint32
}

type inputAbsInfo struct {
	Value      int32
	Minimum    int32
	Maximum    int32
	Fuzz       int32
	Flat       int32
	Resolution int32
}

type uinputAbsSetup struct {
	Code    uint16
	_       uint16
	Absinfo inputAbsInfo
}

const (
	uinputAbsCount   = 64
	uinputEventSize  = 24
	uinputUserDevLen = 1116
)

type uinputDevice struct {
	fd     int
	name   string
	id     uinputInputID
	legacy bool
	absMin [uinputAbsCount]int32
	absMax [uinputAbsCount]int32
	absFuz [uinputAbsCount]int32
	absFlt [uinputAbsCount]int32
}

func openUinput(name string, vendor, product, version uint16) (*uinputDevice, error) {
	fd, err := unix.Open("/dev/uinput", unix.O_WRONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/uinput: %w", err)
	}
	dev := &uinputDevice{fd: fd, name: name}
	fail := func(err error) (*uinputDevice, error) {
		unix.Close(fd)
		return nil, err
	}
	var setup uinputSetup
	setup.ID = uinputInputID{Bustype: busUSB, Vendor: vendor, Product: product, Version: version}
	copy(setup.Name[:], name)
	var errno unix.Errno
	_, _, errno = unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uiDevSetup, uintptr(unsafe.Pointer(&setup)))
	if errno != 0 {
		// UI_DEV_SETUP and UI_ABS_SETUP were added after Linux 4.4. Fall back
		// to the legacy uinput_user_dev interface on older kernels.
		if errno == unix.EINVAL || errno == unix.ENOTTY || errno == unix.ENOSYS {
			dev.legacy = true
			dev.id = setup.ID
			return dev, nil
		}
		return fail(fmt.Errorf("UI_DEV_SETUP: %w", errno))
	}
	return dev, nil
}

func (d *uinputDevice) setEvBit(code int) error {
	if err := unix.IoctlSetInt(d.fd, uiSetEvBit, code); err != nil {
		return fmt.Errorf("UI_SET_EVBIT %d: %w", code, err)
	}
	return nil
}

func (d *uinputDevice) setKeyBit(code int) error {
	if err := unix.IoctlSetInt(d.fd, uiSetKeyBit, code); err != nil {
		return fmt.Errorf("UI_SET_KEYBIT %d: %w", code, err)
	}
	return nil
}

func (d *uinputDevice) setAbsBit(code int) error {
	if err := unix.IoctlSetInt(d.fd, uiSetAbsBit, code); err != nil {
		return fmt.Errorf("UI_SET_ABSBIT %d: %w", code, err)
	}
	return nil
}

func (d *uinputDevice) setPropBit(code int) error {
	if err := unix.IoctlSetInt(d.fd, uiSetPropBit, code); err != nil {
		return fmt.Errorf("UI_SET_PROPBIT %d: %w", code, err)
	}
	return nil
}

func (d *uinputDevice) setAbsRange(code int, min, max, fuzz, flat int32) error {
	if d.legacy {
		if code < 0 || code >= uinputAbsCount {
			return fmt.Errorf("unsupported ABS code %d", code)
		}
		d.absMin[code] = min
		d.absMax[code] = max
		d.absFuz[code] = fuzz
		d.absFlt[code] = flat
		return nil
	}
	abs := uinputAbsSetup{Code: uint16(code), Absinfo: inputAbsInfo{
		Value:   0,
		Minimum: min,
		Maximum: max,
		Fuzz:    fuzz,
		Flat:    flat,
	}}
	var errno unix.Errno
	_, _, errno = unix.Syscall(unix.SYS_IOCTL, uintptr(d.fd), uiAbsSetup, uintptr(unsafe.Pointer(&abs)))
	if errno != 0 {
		return fmt.Errorf("UI_ABS_SETUP %d: %w", code, errno)
	}
	return nil
}

func (d *uinputDevice) createLegacy() error {
	var buf [uinputUserDevLen]byte
	copy(buf[0:80], d.name)
	binary.LittleEndian.PutUint16(buf[80:82], d.id.Bustype)
	binary.LittleEndian.PutUint16(buf[82:84], d.id.Vendor)
	binary.LittleEndian.PutUint16(buf[84:86], d.id.Product)
	binary.LittleEndian.PutUint16(buf[86:88], d.id.Version)
	for i := 0; i < uinputAbsCount; i++ {
		putI32At := func(offset int, value int32) {
			binary.LittleEndian.PutUint32(buf[offset+i*4:offset+i*4+4], uint32(value))
		}
		putI32At(92, d.absMax[i])
		putI32At(348, d.absMin[i])
		putI32At(604, d.absFuz[i])
		putI32At(860, d.absFlt[i])
	}
	n, err := unix.Write(d.fd, buf[:])
	if err != nil {
		return fmt.Errorf("legacy uinput setup: %w", err)
	}
	if n != len(buf) {
		return fmt.Errorf("legacy uinput setup: short write %d/%d", n, len(buf))
	}
	return nil
}

func (d *uinputDevice) create() error {
	if d.legacy {
		if err := d.createLegacy(); err != nil {
			return err
		}
	}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(d.fd), uiDevCreate, 0)
	if errno != 0 {
		return fmt.Errorf("UI_DEV_CREATE: %w", errno)
	}
	return nil
}

func (d *uinputDevice) emit(evType, code uint16, value int32) {
	var buf [uinputEventSize]byte
	// struct input_event: timeval (two 64-bit fields on 64-bit Linux),
	// then type, code and value.
	binary.LittleEndian.PutUint16(buf[16:18], evType)
	binary.LittleEndian.PutUint16(buf[18:20], code)
	binary.LittleEndian.PutUint32(buf[20:24], uint32(value))
	if _, err := unix.Write(d.fd, buf[:]); err != nil {
		log.Printf("uinput %s write: %v", d.name, err)
	}
}

func (d *uinputDevice) sync() {
	d.emit(evSyn, synReport, 0)
}

func (d *uinputDevice) destroy() {
	if d == nil || d.fd < 0 {
		return
	}
	_, _, _ = unix.Syscall(unix.SYS_IOCTL, uintptr(d.fd), uiDevDestroy, 0)
	unix.Close(d.fd)
	d.fd = -1
}

var buttonNames = map[string]int{
	"BTN_SOUTH":  btnSouth,
	"BTN_A":      btnSouth,
	"BTN_EAST":   btnEast,
	"BTN_B":      btnEast,
	"BTN_WEST":   btnWest,
	"BTN_X":      btnWest,
	"BTN_NORTH":  btnNorth,
	"BTN_Y":      btnNorth,
	"BTN_TL":     btnTL,
	"BTN_L1":     btnTL,
	"BTN_TR":     btnTR,
	"BTN_R1":     btnTR,
	"BTN_TL2":    btnTL2,
	"BTN_L2":     btnTL2,
	"BTN_TR2":    btnTR2,
	"BTN_R2":     btnTR2,
	"BTN_SELECT": btnSelect,
	"BTN_START":  btnStart,
	"BTN_MODE":   btnMode,
	"BTN_THUMBL": btnThumbL,
	"BTN_THUMBR": btnThumbR,
}

var axisNames = map[string]int{
	"ABS_X":     absX,
	"ABS_Y":     absY,
	"ABS_RX":    absRX,
	"ABS_RY":    absRY,
	"ABS_Z":     absZ,
	"ABS_RZ":    absRZ,
	"ABS_HAT0X": absHatX,
	"ABS_HAT0Y": absHatY,
}

type InputManager struct {
	mu       sync.Mutex
	pad      *uinputDevice
	touch    *uinputDevice
	keysDown map[int]bool
	touchOn  bool
	closed   bool
}

func NewInputManager() *InputManager {
	m := &InputManager{keysDown: make(map[int]bool)}
	if pad, err := createGamepad(); err != nil {
		log.Printf("virtual gamepad unavailable: %v", err)
	} else {
		m.pad = pad
		log.Printf("created uinput gamepad %q", pad.name)
	}
	if touch, err := createTouchscreen(); err != nil {
		log.Printf("virtual touchscreen unavailable: %v", err)
	} else {
		m.touch = touch
		log.Printf("created uinput touchscreen %q", touch.name)
	}
	return m
}

func createGamepad() (*uinputDevice, error) {
	dev, err := openUinput("Handbeam Gamepad", 0x045e, 0x028e, 0x0114)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*uinputDevice, error) {
		dev.destroy()
		return nil, err
	}
	for _, ev := range []int{evKey, evAbs, evSyn} {
		if err := dev.setEvBit(ev); err != nil {
			return fail(err)
		}
	}
	keyBits := []int{btnSouth, btnEast, btnWest, btnNorth, btnTL, btnTR, btnSelect, btnStart, btnMode, btnThumbL, btnThumbR}
	for _, code := range keyBits {
		if err := dev.setKeyBit(code); err != nil {
			return fail(err)
		}
	}
	absBits := []int{absX, absY, absRX, absRY, absZ, absRZ, absHatX, absHatY}
	for _, code := range absBits {
		if err := dev.setAbsBit(code); err != nil {
			return fail(err)
		}
	}
	ranges := []struct {
		code                 int
		min, max, fuzz, flat int32
	}{
		{absX, -stickMax, stickMax, 16, 128},
		{absY, -stickMax, stickMax, 16, 128},
		{absRX, -stickMax, stickMax, 16, 128},
		{absRY, -stickMax, stickMax, 16, 128},
		{absZ, 0, triggerMax, 0, 0},
		{absRZ, 0, triggerMax, 0, 0},
		{absHatX, -1, 1, 0, 0},
		{absHatY, -1, 1, 0, 0},
	}
	for _, r := range ranges {
		if err := dev.setAbsRange(r.code, r.min, r.max, r.fuzz, r.flat); err != nil {
			return fail(err)
		}
	}
	if err := dev.create(); err != nil {
		return fail(err)
	}
	return dev, nil
}

func createTouchscreen() (*uinputDevice, error) {
	dev, err := openUinput("Handbeam Touchscreen", 0x1209, 0x0001, 0x0100)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*uinputDevice, error) {
		dev.destroy()
		return nil, err
	}
	for _, ev := range []int{evKey, evAbs, evSyn} {
		if err := dev.setEvBit(ev); err != nil {
			return fail(err)
		}
	}
	if err := dev.setKeyBit(btnTouch); err != nil {
		return fail(err)
	}
	for _, code := range []int{absX, absY, absMtSlot, absMtPositionX, absMtPositionY, absMtTrackingID, absMtPressure} {
		if err := dev.setAbsBit(code); err != nil {
			return fail(err)
		}
	}
	if err := dev.setPropBit(inputPropDirect); err != nil {
		return fail(err)
	}
	for _, r := range [][5]int32{
		{absX, 0, 32767, 0, 0},
		{absY, 0, 32767, 0, 0},
		{absMtSlot, 0, 0, 0, 0},
		{absMtPositionX, 0, 32767, 0, 0},
		{absMtPositionY, 0, 32767, 0, 0},
		{absMtTrackingID, -1, 65535, 0, 0},
		{absMtPressure, 0, 255, 0, 0},
	} {
		if err := dev.setAbsRange(int(r[0]), r[1], r[2], r[3], r[4]); err != nil {
			return fail(err)
		}
	}
	if err := dev.create(); err != nil {
		return fail(err)
	}
	return dev, nil
}

func (m *InputManager) GamepadAvailable() bool { return m != nil && m.pad != nil }
func (m *InputManager) TouchAvailable() bool   { return m != nil && m.touch != nil }

func (m *InputManager) HandleButton(name string, down bool) {
	if m == nil {
		return
	}
	code, ok := buttonNames[name]
	if !ok {
		log.Printf("unknown button %q", name)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pad == nil {
		return
	}
	if code == btnTL2 || code == btnTR2 {
		axis := absZ
		if code == btnTR2 {
			axis = absRZ
		}
		value := int32(0)
		if down {
			value = triggerMax
		}
		m.pad.emit(evAbs, uint16(axis), value)
		m.pad.sync()
		return
	}
	value := int32(0)
	if down {
		value = 1
		m.keysDown[code] = true
	} else {
		delete(m.keysDown, code)
	}
	m.pad.emit(evKey, uint16(code), value)
	m.pad.sync()
}

func (m *InputManager) HandleAxis(name string, value int) {
	if m == nil {
		return
	}
	code, ok := axisNames[name]
	if !ok {
		log.Printf("unknown axis %q", name)
		return
	}
	max := int32(stickMax)
	switch code {
	case absZ, absRZ:
		max = triggerMax
	case absHatX, absHatY:
		max = 1
	}
	v := int32(value)
	if v > max {
		v = max
	}
	if v < -max {
		v = -max
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pad == nil {
		return
	}
	m.pad.emit(evAbs, uint16(code), v)
	m.pad.sync()
}

func (m *InputManager) HandleTouch(action string, x, y float64) {
	if m == nil {
		return
	}
	if x < 0 {
		x = 0
	}
	if x > 1 {
		x = 1
	}
	if y < 0 {
		y = 0
	}
	if y > 1 {
		y = 1
	}
	ax := int32(x * 32767)
	ay := int32(y * 32767)

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.touch == nil {
		return
	}
	switch action {
	case "down":
		m.touch.emit(evAbs, absMtSlot, 0)
		if !m.touchOn {
			m.touchOn = true
			m.touch.emit(evAbs, absMtTrackingID, 1)
		}
		m.touch.emit(evAbs, absMtPositionX, ax)
		m.touch.emit(evAbs, absMtPositionY, ay)
		m.touch.emit(evAbs, absMtPressure, 255)
		m.touch.emit(evAbs, absX, ax)
		m.touch.emit(evAbs, absY, ay)
		m.touch.emit(evKey, btnTouch, 1)
		m.touch.sync()
	case "move":
		if !m.touchOn {
			return
		}
		m.touch.emit(evAbs, absMtSlot, 0)
		m.touch.emit(evAbs, absMtPositionX, ax)
		m.touch.emit(evAbs, absMtPositionY, ay)
		m.touch.emit(evAbs, absX, ax)
		m.touch.emit(evAbs, absY, ay)
		m.touch.sync()
	case "up":
		if !m.touchOn {
			return
		}
		m.touchOn = false
		m.touch.emit(evAbs, absMtSlot, 0)
		m.touch.emit(evAbs, absMtTrackingID, -1)
		m.touch.emit(evKey, btnTouch, 0)
		m.touch.sync()
	}
}

func (m *InputManager) ReleaseAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pad != nil {
		for code := range m.keysDown {
			m.pad.emit(evKey, uint16(code), 0)
		}
		m.keysDown = make(map[int]bool)
		for _, code := range []int{absX, absY, absRX, absRY, absZ, absRZ, absHatX, absHatY} {
			m.pad.emit(evAbs, uint16(code), 0)
		}
		m.pad.sync()
	}
	if m.touch != nil && m.touchOn {
		m.touchOn = false
		m.touch.emit(evAbs, absMtSlot, 0)
		m.touch.emit(evAbs, absMtTrackingID, -1)
		m.touch.emit(evKey, btnTouch, 0)
		m.touch.sync()
	}
}

func (m *InputManager) Close() {
	if m == nil {
		return
	}
	m.ReleaseAll()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.closed = true
	if m.pad != nil {
		m.pad.destroy()
		m.pad = nil
	}
	if m.touch != nil {
		m.touch.destroy()
		m.touch = nil
	}
}
