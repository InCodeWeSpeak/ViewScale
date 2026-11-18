package window

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"runtime"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/policy"
)

// ---- the tray on an install for this computer ---- A Device installed for
// the whole computer had no tray at all: the service lives in session 0, where
// there is no notification area to put one in, and its Policy updates were the
// command line.

var (
	procChangeMsgFilter = user32.NewProc("ChangeWindowMessageFilterEx")
	procRegisterWinMsg  = user32.NewProc("RegisterWindowMessageW")
	procOpenDesktop     = user32.NewProc("OpenDesktopW")
	systemTray          = &sysTray{}
	msgTaskbarCreated   uintptr
)

const wmContextMenu = 0x007B

type sysTray struct {
	hwnd     uintptr
	icon     trayIcon
	quitting bool
}

// WatchSystemTray is started by the helper, and owns a thread of its own
// because a window belongs to the thread that made it.
func WatchSystemTray() {
	if !theUI.role.Child() {
		return
	}
	systemTray.run()
}

// run puts this thread on the desktop the shell is on and leaves it there.
func (t *sysTray) run() {
	// A window belongs to the thread that made it, and that thread to a desktop.
	runtime.LockOSThread()
	desk, _, _ := procOpenDesktop.Call(uintptr(unsafe.Pointer(utf16("Default"))),
		0, 0, platform.DesktopAllAccess)
	if desk == 0 {
		return
	}
	defer platform.CloseDesktop.Call(desk)
	if ok, _, _ := platform.SetThreadDesktop.Call(desk); ok == 0 {
		return
	}

	t.register()
	if msgTaskbarCreated == 0 {
		msgTaskbarCreated, _, _ = procRegisterWinMsg.Call(uintptr(unsafe.Pointer(utf16("TaskbarCreated"))))
	}
	t.build()
	if t.hwnd == 0 {
		return
	}
	t.pump()
}

func (t *sysTray) register() { registerClass("ViewScaleSystemTray", t.wndProc, false, false) }

// build makes the window the icon hangs off.
func (t *sysTray) build() {
	t.hwnd, _, _ = procCreateWindowEx.Call(0,
		uintptr(unsafe.Pointer(utf16("ViewScaleSystemTray"))),
		uintptr(unsafe.Pointer(utf16("ViewScale"))), 0, 0, 0, 0, 0, 0, 0, 0, 0)
	if t.hwnd == 0 {
		return
	}
	// User Interface Privilege Isolation drops a message sent to a window running
	// higher than the sender.
	for _, message := range []uintptr{trayMessage, wmContextMenu, msgTaskbarCreated} {
		if message != 0 {
			procChangeMsgFilter.Call(t.hwnd, message, 1 /*MSGFLT_ALLOW*/, 0)
		}
	}
	t.offer()
}

// offer hands the icon to the shell, and says so the first time it is taken.
func (t *sysTray) offer() {
	if t.icon.added {
		return
	}
	t.icon.add(t.hwnd)
}

// pump is the message loop.
func (t *sysTray) pump() {
	procSetTimer.Call(t.hwnd, 1, 2000, 0)
	t.quitting = pump(func(msg *winMsg) (bool, bool) {
		if msg.message == wmTimer {
			t.offer()
			return true, false
		}
		return false, false
	})
}

func (t *sysTray) wndProc(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	switch {
	case msgTaskbarCreated != 0 && uintptr(message) == msgTaskbarCreated:
		// The shell was restarted, and every icon it was drawing went with it.
		t.icon.added = false
		t.icon.add(t.hwnd)
		return 0
	case message == trayMessage:
		switch lparam & 0xffff {
		case 0x0205, 0x0203, 0x007B: // WM_RBUTTONUP, WM_LBUTTONDBLCLK, WM_CONTEXTMENU
			h := systemHost{t}
			m := trayMenu(h)
			defer m.destroy()
			trayCommand(h, m.popupAtCursor(hwnd))
		}
		return 0
	case message == wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	answer, _, _ := procDefWindowProc.Call(hwnd, uintptr(message), wparam, lparam)
	return answer
}

// ---- what it holds ----

// systemHost is the menu on an install for the whole computer.
type systemHost struct{ t *sysTray }

func (h systemHost) switches() policy.File       { return policy.Open(host.SystemDir()).Get() }
func (h systemHost) change(f func(*policy.File)) { policy.Open(host.SystemDir()).Change(f) }
func (h systemHost) mayChange() bool             { return host.SessionUserIsAdmin() }
func (h systemHost) chatReady() bool             { return bridge.ChatLinked() }
func (h systemHost) canEnd() bool                { return temporarySession() }
func (h systemHost) end()                        { endSession() }
func (h systemHost) openChat()                   { TheChatWindow.show() }
func (h systemHost) openLog()                    { openLogFile(host.SystemDir()) }
