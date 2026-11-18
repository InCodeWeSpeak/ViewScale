package screen

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
)

var (

	scrGetSystemMetrics   = platform.User32.NewProc("GetSystemMetrics")
	scrSetExecState       = platform.Kernel32.NewProc("SetThreadExecutionState")
	scrCreateCompatibleDC = platform.GDI32.NewProc("CreateCompatibleDC")
	scrDeleteDC           = platform.GDI32.NewProc("DeleteDC")
	scrCreateDIBSection   = platform.GDI32.NewProc("CreateDIBSection")
	scrSelectObject       = platform.GDI32.NewProc("SelectObject")
	scrDeleteObject       = platform.GDI32.NewProc("DeleteObject")
	scrBitBlt             = platform.GDI32.NewProc("BitBlt")
)

const (
	SmXVirtualScreen  = 76
	SmYVirtualScreen  = 77
	SmCXVirtualScreen = 78
	SmCYVirtualScreen = 79

	srcCopy    = 0x00CC0020
	captureBlt = 0x40000000
)

// A session signed in but disconnected has a desktop nobody is drawing: every
// capture of it succeeds and every capture of it is black.

type bitmapInfoHeader struct {
	size                         uint32
	width, height                int32
	planes, bitCount             uint16
	compression, sizeImage       uint32
	xPelsPerMeter, yPelsPerMeter int32
	clrUsed, clrImportant        uint32
}

type bitmapInfo struct {
	header bitmapInfoHeader
	colors [3]uint32
}

func SystemMetric(index int) int {
	value, _, _ := scrGetSystemMetrics.Call(uintptr(index))
	return int(int32(value))
}

// gdiScreen copies the whole virtual screen through a DIB section, whose bits
// are the frame buffer.
type gdiScreen struct {
	screenDC, memDC, bitmap, previous uintptr
	x, y, w, h                        int
	bits                              []byte
}

func newGDIScreen() (*gdiScreen, error) {
	// Which rectangle: every screen at once, or the one somebody chose.
	x, y, w, h := CaptureRect()
	s := &gdiScreen{x: x, y: y, w: w, h: h}
	if s.w <= 0 || s.h <= 0 {
		return nil, bridge.ErrNotDrawn
	}
	if s.screenDC, _, _ = platform.GetDC.Call(0); s.screenDC == 0 {
		return nil, bridge.ErrNotDrawn
	}
	if s.memDC, _, _ = scrCreateCompatibleDC.Call(s.screenDC); s.memDC == 0 {
		s.Release()
		return nil, bridge.ErrScreenUnreadable
	}
	// A negative height is a top-down bitmap, so row 0 is the top of the screen.
	info := bitmapInfo{header: bitmapInfoHeader{
		size:  uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		width: int32(s.w), height: int32(-s.h), planes: 1, bitCount: 32,
	}}
	var bits unsafe.Pointer
	s.bitmap, _, _ = scrCreateDIBSection.Call(s.screenDC,
		uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if s.bitmap == 0 || bits == nil {
		s.Release()
		return nil, bridge.ErrScreenUnreadable
	}
	s.bits = unsafe.Slice((*byte)(bits), s.w*s.h*4)
	s.previous, _, _ = scrSelectObject.Call(s.memDC, s.bitmap)
	return s, nil
}

func (s *gdiScreen) Origin() (int, int, int, int) { return s.x, s.y, s.w, s.h }

func (s *gdiScreen) Grab() ([]byte, error) {
	// A copy of the old rectangle still succeeds after the resolution changes,
	// with the new desktop in one corner of it, so a rectangle that moved reads
	// as access lost and the capture rebuilds at the new size.
	if x, y, w, h := CaptureRect(); x != s.x || y != s.y || w != s.w || h != s.h {
		return nil, bridge.ErrAccessLost
	}
	ok, _, _ := scrBitBlt.Call(s.memDC, 0, 0, uintptr(s.w), uintptr(s.h),
		s.screenDC, uintptr(int32(s.x)), uintptr(int32(s.y)), srcCopy|captureBlt)
	if ok == 0 {
		return nil, bridge.ErrAccessLost
	}
	return s.bits, nil
}

func (s *gdiScreen) Release() {
	if s.previous != 0 {
		scrSelectObject.Call(s.memDC, s.previous)
	}
	if s.bitmap != 0 {
		scrDeleteObject.Call(s.bitmap)
	}
	if s.memDC != 0 {
		scrDeleteDC.Call(s.memDC)
	}
	if s.screenDC != 0 {
		platform.ReleaseDC.Call(0, s.screenDC)
	}
	*s = gdiScreen{}
}

// Every grab is a GDI screen copy.
func OpenSource(role.Role) (grabber, error) {
	return newGDIScreen()
}

// A monitor that has powered down (the display sleeping, not the computer)
// captures black. keepDisplayAwake holds it on for the channel's life;
// WakeDisplay nudges a display that is already off back on.
const (
	esContinuous      = 0x80000000
	esDisplayRequired = 0x00000002
	esSystemRequired  = 0x00000001
)

func keepDisplayAwake(role.Role) {
	scrSetExecState.Call(uintptr(esContinuous | esDisplayRequired | esSystemRequired))
}

func releaseDisplay(role.Role) {
	scrSetExecState.Call(uintptr(esContinuous))
}

// WakeDisplay turns a slept monitor back on where SetThreadExecutionState
// alone does not. It takes a mouse move, so what drives the mouse sets it.
var WakeDisplay = func() {}

func wakeDisplay(role.Role) { WakeDisplay() }
