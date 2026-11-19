package helper

import (
	"runtime"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
	"golang.org/x/sys/windows"
)

// osEnd is the secure helper's hold on the input desktop. That helper follows
// whichever desktop has the input -- the normal one, the lock screen, the
// sign-in screen -- so its screen and its keys each stay on one OS thread,
// re-attached to that desktop before every ask.
type osEnd struct {
	secure               bool
	screenDesk, keysDesk windows.Handle
	deskName             string
}

func (e *end) enter(l lane) {
	if e.secure && (l == laneScreen || l == laneKeys) {
		runtime.LockOSThread()
	}
}

// left closes the lane's desktop, after what it held there was let go of on
// it.
func (e *end) left(l lane) {
	desk := &e.screenDesk
	if l == laneKeys {
		desk = &e.keysDesk
	}
	if l != laneScreen && l != laneKeys || !e.secure {
		return
	}
	if *desk != 0 {
		platform.CloseDesktop.Call(uintptr(*desk))
		*desk = 0
	}
	runtime.UnlockOSThread()
}

// onScreen attaches the screen's thread to the input desktop. A grabber holds
// a device context belonging to the desktop it was made on, and goes on
// handing back that desktop's pixels -- black, because nothing is drawing
// there -- once the input has moved to another, so the capture is made again.
func (e *end) onScreen() string {
	if !e.secure {
		return ""
	}
	e.screenDesk = screen.AttachInputDesktop(e.screenDesk)
	name := screen.DesktopName(e.screenDesk)
	if name != e.deskName {
		if e.deskName != "" {
			e.reopen()
		}
		e.deskName = name
	}
	return name
}

// onKeys attaches the keys' thread to the input desktop, and names it.
func (e *end) onKeys() string {
	if !e.secure {
		return ""
	}
	e.keysDesk = screen.AttachInputDesktop(e.keysDesk)
	return screen.DesktopName(e.keysDesk)
}

func (e *end) setSecure(secure bool) { e.secure = secure }
