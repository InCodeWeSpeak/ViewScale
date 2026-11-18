package window

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// The parts every window this program draws is made of.

// registerClass registers a window class for proc. A dressed class has the
// ordinary window background and the arrow cursor, and one with icons carries
// the ViewScale icon; the tray's hidden window is neither.
func registerClass(name string, proc func(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr, dressed, icons bool) {
	cls := wndClassEx{
		size:      uint32(unsafe.Sizeof(wndClassEx{})),
		wndProc:   windows.NewCallback(proc),
		className: utf16(name),
	}
	if dressed {
		background, _, _ := procGetSysColor.Call(5) // COLOR_WINDOW
		cls.background, _, _ = procCreateBrush.Call(background)
		cls.cursor, _, _ = procLoadCursor.Call(0, 32512) // IDC_ARROW
	}
	if icons {
		cls.icon, cls.iconSm = loadIcon(32), loadIcon(16)
	}
	procRegisterClassEx.Call(uintptr(unsafe.Pointer(&cls)))
}

// pump is a thread's message loop. filter, when there is one, sees each
// message first: handled means it is not dispatched, and stop ends the loop.
// It answers true when the queue itself ended, false when filter stopped it.
func pump(filter func(msg *winMsg) (handled, stop bool)) bool {
	var msg winMsg
	for {
		got, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(got) <= 0 {
			return true
		}
		if filter != nil {
			handled, stop := filter(&msg)
			if stop {
				return false
			}
			if handled {
				continue
			}
		}
		procTranslateMsg.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

