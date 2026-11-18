package screen

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The helper drawing the console always runs as SYSTEM inside that session, and
// re-attaches to whichever desktop is receiving input before every grab and
// every keystroke.

var (
	scrGetUserObjectInformation = platform.User32.NewProc("GetUserObjectInformationW")
)

// Every DESKTOP_* right, so the same thread both reads pixels and drives input.


// UOI_NAME
const uoiName = 2

// AttachInputDesktop points the calling thread at whichever desktop is now
// receiving input — the normal desktop, the lock screen, the sign-in screen —
// and lets go of the one it held.
func AttachInputDesktop(previous windows.Handle) windows.Handle {
	h, _, _ := platform.OpenInputDesktop.Call(0, 0, platform.DesktopAllAccess)
	if h == 0 {
		return previous
	}
	if ok, _, _ := platform.SetThreadDesktop.Call(h); ok == 0 {
		platform.CloseDesktop.Call(h)
		return previous
	}
	if previous != 0 {
		platform.CloseDesktop.Call(uintptr(previous))
	}
	return windows.Handle(h)
}

// DesktopName is what the input desktop is called -- Default, Winlogon,
// Screen-saver.
func DesktopName(desk windows.Handle) string {
	if desk == 0 {
		return ""
	}
	var buf [64]uint16
	var need uint32
	ok, _, _ := scrGetUserObjectInformation.Call(uintptr(desk), uoiName,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&need)))
	if ok == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}
