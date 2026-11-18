package window

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"golang.org/x/sys/windows"
)

var (
	user32  = platform.User32
	gdi32   = platform.GDI32
	shell32 = windows.NewLazySystemDLL("shell32.dll")

	procDefWindowProc   = user32.NewProc("DefWindowProcW")
	procRegisterClassEx = user32.NewProc("RegisterClassExW")
	procCreateWindowEx  = user32.NewProc("CreateWindowExW")
	procDestroyWindow   = user32.NewProc("DestroyWindow")
	procShowWindow      = user32.NewProc("ShowWindow")
	procSetWindowPos    = user32.NewProc("SetWindowPos")
	procGetMessage      = user32.NewProc("GetMessageW")
	procGetKeyState     = user32.NewProc("GetKeyState")
	procTranslateMsg    = user32.NewProc("TranslateMessage")
	procDispatchMessage = user32.NewProc("DispatchMessageW")
	procPostQuitMessage = user32.NewProc("PostQuitMessage")
	procSendMessage     = user32.NewProc("SendMessageW")
	procPostMessage     = user32.NewProc("PostMessageW")
	procSetWindowText   = user32.NewProc("SetWindowTextW")
	procGetWindowText   = user32.NewProc("GetWindowTextW")
	procInvalidateRect  = user32.NewProc("InvalidateRect")
	procBeginPaint      = user32.NewProc("BeginPaint")
	procEndPaint        = user32.NewProc("EndPaint")
	procDrawText        = user32.NewProc("DrawTextW")
	procLoadCursor      = user32.NewProc("LoadCursorW")
	procMessageBox      = user32.NewProc("MessageBoxW")
	procSetTimer        = user32.NewProc("SetTimer")
	procSetFocus        = user32.NewProc("SetFocus")
	procMoveWindow      = user32.NewProc("MoveWindow")

	procCreateFont    = gdi32.NewProc("CreateFontW")
	procDeleteObject  = gdi32.NewProc("DeleteObject")
	procSelectObject  = gdi32.NewProc("SelectObject")
	procSetBkMode     = gdi32.NewProc("SetBkMode")
	procSetTextColor  = gdi32.NewProc("SetTextColor")
	procSetBkColor    = gdi32.NewProc("SetBkColor")
	procCreateBrush   = gdi32.NewProc("CreateSolidBrush")
	procGetSysColor   = user32.NewProc("GetSysColor")
	procShellExecuteW = shell32.NewProc("ShellExecuteW")
)

const (
	wsChild    = 0x40000000
	wsVisible  = 0x10000000
	wsTabStop  = 0x00010000
	wsVScroll  = 0x00200000
	wsCaption  = 0x00C00000
	wsSysMenu  = 0x00080000

	wmDestroy  = 0x0002
	wmClose    = 0x0010
	wmPaint    = 0x000F
	wmCommand  = 0x0111
	wmTimer    = 0x0113
	wmActivate = 0x0006
	// WM_MOUSEACTIVATE: clicked while inactive.
	wmMouseActivate = 0x0021
	wmSetFont       = 0x0030

	wmRefresh = 0x8000 + 1 // WM_APP+1: the state changed

	swpNoMove   = 0x0002
	swpNoSize   = 0x0001
	swpNoActive = 0x0010
)

// hwndTopmost is (HWND)-1.
const hwndTopmost = ^uintptr(0)

// utf16 drops any NUL first: StringToUTF16Ptr panics on one, and a chat line,
// a name or a held command can carry one.
func utf16(text string) *uint16 {
	return windows.StringToUTF16Ptr(strings.ReplaceAll(text, "\x00", ""))
}

// rgb is a COLORREF: 0x00BBGGRR.
func rgb(r, g, b uint32) uintptr { return uintptr(r | g<<8 | b<<16) }

type wndClassEx struct {
	size, style                        uint32
	wndProc                            uintptr
	clsExtra, wndExtra                 int32
	instance, icon, cursor, background uintptr
	menuName, className                *uint16
	iconSm                             uintptr
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wparam  uintptr
	lparam  uintptr
	time    uint32
	x, y    int32
	private uint32
}

type paintStruct struct {
	hdc       uintptr
	erase     int32
	paint     platform.Rect
	restore   int32
	incUpdate int32
	reserved  [32]byte
}

// ---- the UI ----

// The chat window is a temporary session's one window (chat_windows.go), and
// where a question is asked; the tray is every mode's, owned by a window
// nobody sees.
type windowsUI struct {
	ctl     Controls
	mu      sync.Mutex
	state   string
	hwnd    uintptr
	session bool // a temporary session, which the chat window ends when closed

	once  sync.Once
	ready chan struct{}
	tray  trayIcon
	// role is what this process is, said once by main.
	role role.Role
}

var theUI = &windowsUI{state: "connecting", ready: make(chan struct{})}

func NewUI(ctl Controls) UI {
	drawFor(ctl.WindowChat())
	theUI.ctl = ctl
	theUI.session = theUI.role.Kind == role.Session
	return theUI
}

// Start is what this process is, said once by main before anything is drawn.
func Start(r role.Role) { theUI.role = r }

// Consent is asked before there is a Device to own it, in the window that
// becomes the session's.
func Consent() bool {
	if !desktopSession() {
		return false
	}
	yes := TheChatWindow.consent()
	consented.Store(yes)
	return yes
}

func (u *windowsUI) Status(state string) {
	u.mu.Lock()
	u.state = state
	u.mu.Unlock()
	u.refresh()
	TheChatWindow.repaint()
}

// Log is the file alone: no window lists it, and the tray's Local audit log opens it.
func (u *windowsUI) Log(string) {}

func (u *windowsUI) refresh() {
	if !desktopSession() {
		return
	}
	u.once.Do(func() { go u.run() })
	<-u.ready
	procPostMessage.Call(u.hwnd, wmRefresh, 0, 0)
}

func (u *windowsUI) stateNow() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state
}

// ---- what the chat window asks of a temporary session ----

// agentSession is, in the helper drawing an elevated session's desktop for its
// service, the service saying it is a session: it says so with every chat
// answer.
var agentSession atomic.Bool

// temporarySession is whether this copy is a temporary session -- or draws an
// elevated one's window: its chat window is its one window, and ends it when
// closed. Consent given, the window is the session's while
// it is still joining, before there is a Device to ask.
func temporarySession() bool {
	if theUI.role.Child() {
		return agentSession.Load()
	}
	theUI.mu.Lock()
	defer theUI.mu.Unlock()
	return theUI.session && theUI.ctl != nil || theUI.ctl == nil && consented.Load()
}

// endedEarly is a session closed before it joined: there is no Device to end,
// so main ends the process with this line.
var endedEarly = make(chan string, 1)

// EndedEarly is said once a session's window is closed before it joined.
func EndedEarly() <-chan string { return endedEarly }

// consented is consent given in the window, before the session it starts.
var consented atomic.Bool

// connectedNow is whether the session has reached the app server. A helper is only
// started by a service that is already through.
func connectedNow() bool { return theUI.role.Child() || theUI.stateNow() == "connected" }

// endSession ends a temporary session, or asks the service to end its
// elevated one.
func endSession() {
	if theUI.role.Child() {
		chatAsk(bridge.AskChatEnd, struct{}{})
		return
	}
	theUI.mu.Lock()
	ctl := theUI.ctl
	theUI.mu.Unlock()
	if ctl == nil {
		// Still joining: there is nothing to end but the process, which main
		// ends.
		select {
		case endedEarly <- "Ended before it started.":
		default:
		}
		return
	}
	ctl.End()
}

// ---- the tray's window ----

func (u *windowsUI) run() {
	runtime.LockOSThread()
	class := utf16("ViewScaleMachine")
	registerClass("ViewScaleMachine", u.wndProc, true, false)
	// Never shown: it is what the tray icon belongs to and talks to.
	u.hwnd, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)),
		uintptr(unsafe.Pointer(utf16("ViewScale"))), wsCaption|wsSysMenu,
		0, 0, 0, 0, 0, 0, 0, 0)
	u.tray.add(u.hwnd)
	close(u.ready)
	pump(nil)
}

func (u *windowsUI) wndProc(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	switch message {
	case wmRefresh:
		u.tray.retitle(u.stateNow())
		return 0
	case trayMessage:
		u.tray.clicked(u, hwnd, lparam)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	answer, _, _ := procDefWindowProc.Call(hwnd, uintptr(message), wparam, lparam)
	return answer
}

func newFont(face string, height int32, weight uintptr) uintptr {
	font, _, _ := procCreateFont.Call(uintptr(height), 0, 0, 0, weight, 0, 0, 0,
		1 /*DEFAULT_CHARSET*/, 0, 0, 5 /*CLEARTYPE_QUALITY*/, 0,
		uintptr(unsafe.Pointer(utf16(face))))
	return font
}

// Ask on a desktop session puts the question in the window's bar here; a
// SYSTEM service has no desktop, so it puts the question to every session
// that can draw one, through the helper and the trays, which run there and
// answer for them.
func (u *windowsUI) Ask(q wire.Question, wait time.Duration, gone <-chan struct{}) (wire.Choice, string) {
	if u.role.Service() {
		said, by, _ := bridge.Desk.Ask(q, wait, gone)
		return said, by
	}
	// A Device run in somebody's own session asks them, so whoever answers is
	// the account it runs as -- unless nobody does, which is a refusal.
	said := askHere(q, wait, gone)
	if said == wire.ChoiceNone {
		return wire.ChoiceNone, ""
	}
	return said, os.Getenv("USERNAME")
}

// desktopSession separates a window from a service, which is in session 0 and
// has no desktop to draw on.
func desktopSession() bool { return theUI.role.Kind == role.Session || theUI.role.Kind == role.CLI }

// ShowError says what stopped a session, in a box of its own, since a session
// started from a download has nowhere else to say it.
func ShowError(text string) {
	// MB_OK | MB_ICONERROR | MB_SETFOREGROUND
	procMessageBox.Call(0, uintptr(unsafe.Pointer(utf16(text))),
		uintptr(unsafe.Pointer(utf16("ViewScale"))), 0x10|0x10000)
}

// ShowNote says what happened, in the same box, for the same reason: an
// install from a permanent code, or a session ended for nobody connecting.
func ShowNote(text string) {
	// MB_OK | MB_ICONINFORMATION | MB_SETFOREGROUND
	procMessageBox.Call(0, uintptr(unsafe.Pointer(utf16(text))),
		uintptr(unsafe.Pointer(utf16("ViewScale"))), 0x40|0x10000)
}

// NotifyDesktop is a Linux concern: there a desktop no window could be drawn
// on is shown a chat line as a notification. On Windows the chat window shows
// it.
func NotifyDesktop(_, _ string, _ bool) {}
