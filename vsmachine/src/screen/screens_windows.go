package screen

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"sync"
	"syscall"
	"unsafe"

)

// ---- which screen ---- A desk with two monitors is one virtual screen with
// both side by side, and that is what is captured unless somebody says
// otherwise.

var (
	scrEnumDisplayMonitors = platform.User32.NewProc("EnumDisplayMonitors")
	scrGetMonitorInfoW     = platform.User32.NewProc("GetMonitorInfoW")
)

type monitorInfoEx struct {
	size    uint32
	monitor platform.Rect
	work    platform.Rect
	flags   uint32
	device  [32]uint16
}

const monitorPrimary = 1

var (
	chosenMu sync.Mutex
	// "" is every screen at once, which is what a Device starts on.
	chosenID string
)

func ChosenScreen() string {
	chosenMu.Lock()
	defer chosenMu.Unlock()
	return chosenID
}

func ChooseScreen(id string) {
	chosenMu.Lock()
	chosenID = id
	chosenMu.Unlock()
}

var (
	monitorsMu    sync.Mutex
	monitorsFound []wire.ScreenInfo
	// One callback for every listing. Go hands out only about 2,000 for the
	// life of a process and exits when they run out, so one made per listing
	// would end the daemon after that many.
	monitorCallback = syscall.NewCallback(func(handle uintptr, _ uintptr, _ *platform.Rect, _ uintptr) uintptr {
		info := monitorInfoEx{size: uint32(unsafe.Sizeof(monitorInfoEx{}))}
		if ok, _, _ := scrGetMonitorInfoW.Call(handle, uintptr(unsafe.Pointer(&info))); ok == 0 {
			return 1
		}
		device := utf16Name(info.device[:])
		monitorsFound = append(monitorsFound, wire.ScreenInfo{
			ID:      device,
			Name:    device,
			X:       int(info.monitor.Left),
			Y:       int(info.monitor.Top),
			W:       int(info.monitor.Right - info.monitor.Left),
			H:       int(info.monitor.Bottom - info.monitor.Top),
			Primary: info.flags&monitorPrimary != 0,
		})
		return 1
	})
)

// Monitors asks Windows what is attached, left to right.
func Monitors() []wire.ScreenInfo {
	monitorsMu.Lock()
	defer monitorsMu.Unlock()
	monitorsFound = nil
	scrEnumDisplayMonitors.Call(0, 0, monitorCallback, 0)
	return Named(monitorsFound)
}

func utf16Name(chars []uint16) string {
	end := 0
	for end < len(chars) && chars[end] != 0 {
		end++
	}
	return syscall.UTF16ToString(chars[:end])
}

// CaptureRect is the part of the desktop being grabbed, and the part a pointer
// is measured against.
func CaptureRect() (x, y, w, h int) {
	if id := ChosenScreen(); id != "" {
		for _, m := range Monitors() {
			if m.ID == id && m.W > 0 && m.H > 0 {
				return m.X, m.Y, m.W, m.H
			}
		}
	}
	return SystemMetric(SmXVirtualScreen), SystemMetric(SmYVirtualScreen),
		SystemMetric(SmCXVirtualScreen), SystemMetric(SmCYVirtualScreen)
}


