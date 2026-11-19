package window

import (
	_ "embed"
	"encoding/binary"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"golang.org/x/sys/windows"
)

//go:embed viewscale.ico
var trayIco []byte

var (
	procShellNotifyIcon   = shell32.NewProc("Shell_NotifyIconW")
	procCreateIconFromRes = user32.NewProc("CreateIconFromResourceEx")
	procCreatePopupMenu   = user32.NewProc("CreatePopupMenu")
	procAppendMenu        = user32.NewProc("AppendMenuW")
	procDestroyMenu       = user32.NewProc("DestroyMenu")
	procTrackPopupMenu    = user32.NewProc("TrackPopupMenu")
	procGetCursorPos      = user32.NewProc("GetCursorPos")
	procSetForeground     = user32.NewProc("SetForegroundWindow")
)

// trayMessage is WM_APP+2: what the shell sends back for the icon.
const trayMessage = 0x8000 + 2

const (
	mfGrayed    = 0x0001
	mfChecked   = 0x0008
	mfSeparator = 0x0800
)

type notifyIconData struct {
	size        uint32
	hwnd        uintptr
	id          uint32
	flags       uint32
	callback    uint32
	icon        uintptr
	tip         [128]uint16
	state       uint32
	stateMask   uint32
	info        [256]uint16
	version     uint32
	infoTitle   [64]uint16
	infoFlags   uint32
	guid        windows.GUID
	balloonIcon uintptr
}

type trayIcon struct {
	hwnd  uintptr
	icon  uintptr
	added bool
}

// add puts the one icon in the notification area. The icon is loaded once and
// kept: with no shell to take it, at the sign-in screen, this is tried every two
// seconds, and an icon loaded each time is never freed.
func (t *trayIcon) add(hwnd uintptr) {
	if t.icon == 0 {
		t.icon = loadTrayIcon()
	}
	t.hwnd = hwnd
	data := t.data()
	data.flags = 0x01 | 0x02 | 0x04 // NIF_MESSAGE | NIF_ICON | NIF_TIP
	setTip(&data, "ViewScale")
	answer, _, _ := procShellNotifyIcon.Call(0 /*NIM_ADD*/, uintptr(unsafe.Pointer(&data)))
	t.added = answer != 0
}

// setTip is the tooltip's text, cut to fit and always ending in a NUL: a long
// name would otherwise fill the field with none.
func setTip(data *notifyIconData, text string) {
	copy(data.tip[:len(data.tip)-1], windows.StringToUTF16(strings.ReplaceAll(text, "\x00", "")))
}

func (t *trayIcon) data() notifyIconData {
	return notifyIconData{
		size: uint32(unsafe.Sizeof(notifyIconData{})), hwnd: t.hwnd, id: 1,
		callback: trayMessage, icon: t.icon,
	}
}

func (t *trayIcon) retitle(state string) {
	if !t.added {
		return
	}
	title := "ViewScale" + " · Connecting…"
	if state == "connected" {
		title = "ViewScale" + " · Connected"
	}
	data := t.data()
	data.flags = 0x04
	setTip(&data, title)
	procShellNotifyIcon.Call(1 /*NIM_MODIFY*/, uintptr(unsafe.Pointer(&data)))
}

func (t *trayIcon) clicked(u *windowsUI, hwnd uintptr, lparam uintptr) {
	switch lparam & 0xffff {
	case 0x0205, 0x0203, 0x007B: // WM_RBUTTONUP, WM_LBUTTONDBLCLK, WM_CONTEXTMENU
		h := uiHost{u}
		m := trayMenu(h)
		defer m.destroy()
		trayCommand(h, m.popupAtCursor(hwnd))
	}
}

// loadTrayIcon is the notification area's, which wants 32 pixels or less.
func loadTrayIcon() uintptr { return loadIcon(32) }

// loadIcon takes the largest image up to max pixels out of the .ico and hands
// its bytes straight to the shell.
func loadIcon(max int) uintptr {
	if len(trayIco) < 6 {
		return 0
	}
	count := int(binary.LittleEndian.Uint16(trayIco[4:]))
	best, bestWidth := -1, 0
	for i := 0; i < count; i++ {
		at := 6 + i*16
		if at+16 > len(trayIco) {
			break
		}
		width := int(trayIco[at])
		if width == 0 {
			width = 256
		}
		if width <= max && width > bestWidth {
			best, bestWidth = at, width
		}
	}
	if best < 0 {
		return 0
	}
	size := binary.LittleEndian.Uint32(trayIco[best+8:])
	offset := binary.LittleEndian.Uint32(trayIco[best+12:])
	if int(offset+size) > len(trayIco) {
		return 0
	}
	icon, _, _ := procCreateIconFromRes.Call(uintptr(unsafe.Pointer(&trayIco[offset])),
		uintptr(size), 1, 0x00030000, 0, 0, 0)
	return icon
}

// ---- menus ----

type menu struct{ handle uintptr }

func newMenu() menu {
	handle, _, _ := procCreatePopupMenu.Call()
	return menu{handle: handle}
}

func (m menu) item(id uintptr, text string, checked, enabled bool) {
	flags := uintptr(0)
	if checked {
		flags |= mfChecked
	}
	if !enabled {
		flags |= mfGrayed
	}
	procAppendMenu.Call(m.handle, flags, id, uintptr(unsafe.Pointer(utf16(text))))
}

func (m menu) separator() { procAppendMenu.Call(m.handle, mfSeparator, 0, 0) }

func (m menu) destroy() { procDestroyMenu.Call(m.handle) }

// TPM_RIGHTBUTTON | TPM_RETURNCMD, so the choice comes back here rather than as
// a WM_COMMAND the window would have to sort out.
func (m menu) popup(hwnd uintptr, x, y int32) uintptr {
	procSetForeground.Call(hwnd)
	chosen, _, _ := procTrackPopupMenu.Call(m.handle, 0x0002|0x0100,
		uintptr(x), uintptr(y), 0, hwnd, 0)
	return chosen
}

func (m menu) popupAtCursor(hwnd uintptr) uintptr {
	var at struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&at)))
	return m.popup(hwnd, at.x, at.y)
}

// uiHost is the menu in the session this process holds the connection for: a
// temporary session.
type uiHost struct{ u *windowsUI }

func (h uiHost) switches() store.PolicyFile       { return h.u.ctl.Switches() }
func (h uiHost) change(f func(*store.PolicyFile)) { h.u.ctl.SetSwitch(f) }
func (h uiHost) mayChange() bool                  { return true }
func (h uiHost) chatReady() bool                  { return true }
func (h uiHost) canEnd() bool                     { return h.u.session }
func (h uiHost) end()                             { h.u.ctl.End() }
func (h uiHost) openChat()                        { TheChatWindow.show() }
func (h uiHost) openLog() {
	if l := audit.Device(); l != nil && l.Path != "" {
		openLogFile(filepath.Dir(l.Path))
	}
}
