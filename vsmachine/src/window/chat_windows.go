package window

import (
	"context"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"math"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"golang.org/x/sys/windows"
)

// ---- the window ---- Drawn as window.go lays it out: who is connected across
// the top, the question card under it while one waits, the conversation, a
// line saying something stands allowed for the session, and the box to type in. Everything
// is drawn here (paint_windows.go) but the two text boxes, the message box and
// the command, which stay Windows' own so typing, selecting and copying behave
// as they do anywhere. The buttons are Windows' too, drawn by us, so Tab,
// Space and the keyboard focus are what anybody expects.

var (
	procGetClientRect       = user32.NewProc("GetClientRect")
	procKillTimer           = user32.NewProc("KillTimer")
	procIsDialogMessage     = user32.NewProc("IsDialogMessageW")
	procCallWindowProc      = user32.NewProc("CallWindowProcW")
	procSetWindowLongPtr    = user32.NewProc("SetWindowLongPtrW")
	procTrackMouseEvent     = user32.NewProc("TrackMouseEvent")
	procMonitorFromWindow   = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfo      = user32.NewProc("GetMonitorInfoW")
	procDrawIconEx          = user32.NewProc("DrawIconEx")
	procShowScrollBar       = user32.NewProc("ShowScrollBar")
	procEnableWindow        = user32.NewProc("EnableWindow")
	procSetScrollInfo       = user32.NewProc("SetScrollInfo")
	procGetScrollInfo       = user32.NewProc("GetScrollInfo")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
)

const (
	idChatSay     = 20
	idChatSend    = 21
	idChatList    = 22
	idChatCommand = 25
	idChatDeny    = 28
	idChatAllow   = 29
	idChatSession = 30
	idChatPeople  = 31
	idChatStop    = 32
	idChatQuit    = 33
	idChatConsent = 34
	idChatKeep    = 35
	idChatEnd     = 36
	idChatPop     = 37
	idChatSheet   = 38

	wsOverlappedWindow = 0x00CF0000
	wsClipChildren     = 0x02000000
	wsClipSiblings     = 0x04000000
	wsExControlParent  = 0x00010000
	bsOwnerDraw        = 0x000B
	esMultiline        = 0x0004
	esAutoVScroll      = 0x0040
	esAutoHScroll      = 0x0080
	esNoHideSel        = 0x0100
	esReadOnly         = 0x0800

	wmSize           = 0x0005
	wmSetText        = 0x000C
	wmEraseBkgnd     = 0x0014
	wmSettingChange  = 0x001A
	wmGetMinMaxInfo  = 0x0024
	wmDrawItem       = 0x002B
	wmKeyDown        = 0x0100
	wmVScroll        = 0x0115
	wmCtlColorEdit   = 0x0133
	wmCtlColorStatic = 0x0138
	wmMouseMove      = 0x0200
	wmLButtonDown    = 0x0201
	wmMouseWheel     = 0x020A
	wmMouseLeave     = 0x02A3
	wmDPIChanged     = 0x02E0
	wmThemeChanged   = 0x031A
	emSetSel         = 0x00B1
	emSetMargins     = 0x00D3
	emSetCueBanner   = 0x1501
	bmClick          = 0x00F5
	vkReturn         = 0x0D
	vkEscape         = 0x1B
	odsSelected      = 0x0001
	odsDisabled      = 0x0004
	odsFocus         = 0x0010

	// WM_APP+3: the question line changed.
	wmBar = 0x8000 + 3
	// The card's countdown, five times a second so its bar drains smoothly.
	barTimer = 2
	barTick  = 200
)

// look is how a button is drawn.
type look int

const (
	lookPlain   look = iota // a bordered box
	lookPrimary             // filled with the accent
	lookDanger              // filled with the refusal colour
	lookLink                // words in the accent alone
	lookSend                // the pill beside the message box
)

type button struct {
	hwnd  uintptr
	look  look
	label string
	// on is the colour the button sits on, which shows round its corners.
	on func(p *palette) color
}

// box is a rectangle as the window lays one out.
type box struct{ x, y, w, h int }

func (b box) bottom() int { return b.y + b.h }

// parts is where layout put each piece of the window, in its client area.
type parts struct {
	strip, card, list, allowed, composer, field box
	// Inside the card: its heading, who is asking, the command's box and the
	// countdown.
	head, who, cmd, timer box
}

type chatWindow struct {
	mu   sync.Mutex
	hwnd uintptr
	chat conversation
	// ready is closed once the window exists.
	ready chan struct{}
	once  sync.Once

	// consenting is the window showing the consent screen, set before it is
	// first built; consentSaid is the answer.
	consenting  bool
	consentSaid chan bool

	// Only the window's thread touches the rest.
	list, say, command, pop, sheet uintptr
	buttons                        map[uintptr]*button
	ask                            *BarAsk
	deadline                       time.Time
	behind                         int
	pal                            palette
	dark                           bool
	dpi                            int
	font                           fonts
	brushRaised, brushSurface      uintptr
	mark                           uintptr
	popUp, sheetUp, topmost        bool
	hover                          uintptr
	at                             parts
	// The conversation laid out at one width and version, how tall it all is,
	// how far it is scrolled, and whether it is kept at the newest line.
	rows    []row
	rowsFor [3]int
	content int
	scroll  int
	pinned  bool
}

// ChatDraws is whether this copy of the program has a desktop to put a window
// on.
var ChatDraws bool

var TheChatWindow = &chatWindow{ready: make(chan struct{}), pinned: true}

// ---- from other goroutines ----

// took is one answer from the service.
func (w *chatWindow) took(reply bridge.ChatReply) {
	// Drawn for an elevated session's service, the window is that session's
	// one window, up from the moment the service says so.
	opened := false
	if theUI.role.Child() {
		opened = reply.Session && !agentSession.Swap(reply.Session)
		if !reply.Session {
			agentSession.Store(false)
		}
	}
	n := w.chat.take(reply)
	if n.chime && ChatDraws {
		chime()
	}
	if !n.changed && !opened {
		return
	}
	// A line said, or a session opened, puts the window up. Who is connected
	// changing redraws a window that is up and builds none: a link that drops
	// and comes back changes the list twice and is nobody's business.
	if n.spoken || opened {
		w.surface()
	}
	w.post(wmRefresh)
}

// questioned is the question line changing. A question coming to the front
// puts the window up in front of whatever somebody is working in, keeps it
// there until it is answered or runs out, and asks for the keyboard.
func (w *chatWindow) questioned(arrived bool) {
	if arrived {
		w.surface()
		if w.hwnd != 0 {
			go procSetForeground.Call(w.hwnd)
		}
	}
	w.post(wmBar)
}

func (w *chatWindow) post(message uint32) {
	if w.hwnd != 0 {
		procPostMessage.Call(w.hwnd, uintptr(message), 0, 0)
	}
}

// surface puts the window up in front of whatever somebody is working in,
// building it if this is the first time anybody has needed one, without taking
// the keyboard: a line arriving must not send the keys somebody is typing
// somewhere else, at this computer or through a remote screen, into the chat
// box. SW_SHOWNOACTIVATE also restores a minimised window. Made topmost and at
// once not, it lands on top of the ordinary windows and stays one of them;
// while a question waits the window keeps itself topmost (drawCard). Its
// taskbar button flashes until it is looked at.
func (w *chatWindow) surface() {
	w.raise()
	if w.hwnd == 0 {
		return
	}
	procShowWindow.Call(w.hwnd, 4) // SW_SHOWNOACTIVATE
	procSetWindowPos.Call(w.hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActive)
	procSetWindowPos.Call(w.hwnd, hwndNoTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActive)
	w.flash()
}

// flash flashes the taskbar button until the window is looked at.
func (w *chatWindow) flash() {
	info := flashInfo{hwnd: w.hwnd, flags: 0x3 | 0xC} // FLASHW_ALL | FLASHW_TIMERNOFG
	info.size = uint32(unsafe.Sizeof(info))
	procFlashWindowEx.Call(uintptr(unsafe.Pointer(&info)))
}

// flashInfo is FLASHWINFO.
type flashInfo struct {
	size    uint32
	hwnd    uintptr
	flags   uint32
	count   uint32
	timeout uint32
}

var procFlashWindowEx = user32.NewProc("FlashWindowEx")

// hwndNoTopmost is (HWND)-2.
const hwndNoTopmost = ^uintptr(1)

// show is the tray asking for it, whether or not anything has been said: the
// person asked, so it also takes the keyboard.
func (w *chatWindow) show() {
	w.surface()
	if w.hwnd == 0 {
		return
	}
	go procSetForeground.Call(w.hwnd)
	w.post(wmRefresh)
	go func() {
		if reply, ok := chatAsk(bridge.AskChatPoll, bridge.ChatPollAsk{}); ok {
			w.took(reply)
		}
	}()
}

func (w *chatWindow) raise() {
	if !ChatDraws {
		return
	}
	w.once.Do(func() { go w.run() })
	<-w.ready
}

// consent is the first thing a temporary session shows: the window, asking.
// Allow turns it into the session's window; Quit, or the close box, is no.
func (w *chatWindow) consent() bool {
	w.consenting = true
	w.consentSaid = make(chan bool, 1)
	ChatDraws = true
	w.raise()
	if w.hwnd == 0 {
		return false
	}
	procShowWindow.Call(w.hwnd, 5) // SW_SHOW
	procSetForeground.Call(w.hwnd)
	return <-w.consentSaid
}

// ---- the window's thread ----

// run owns the window for as long as there is one. It is drawn on the desktop
// this copy was started on -- a signed-in session's own, or the sign-in screen
// where nobody is signed in -- and stays there: signing in or out starts a new
// copy, on the desktop that comes next. Drawn instead on whichever desktop had
// the input when it was first needed, a copy started by a sign-in put it on the
// sign-in screen, still up at that moment, and it never left: a thread with a
// window on it cannot be moved to another desktop.
func (w *chatWindow) run() {
	// A window belongs to the thread that made it, so this one keeps its own.
	runtime.LockOSThread()
	perMonitorThread()
	registerClass("ViewScaleChat", w.wndProc, true, true)
	registerClass("ViewScaleChatList", w.listProc, true, false)
	registerClass("ViewScaleChatPeople", w.popProc, true, false)
	registerClass("ViewScaleChatSheet", w.sheetProc, true, false)
	w.build()
	close(w.ready)
	w.pump()
	w.tear()
}

// pump is the message loop.
func (w *chatWindow) pump() {
	pump(func(msg *winMsg) (bool, bool) {
		if msg.message == wmKeyDown {
			switch {
			// Ctrl+A selects everything in whichever box has the keyboard.
			case msg.wparam == 'A' && (msg.hwnd == w.say || msg.hwnd == w.command) && ctrlDown():
				procSendMessage.Call(msg.hwnd, emSetSel, 0, ^uintptr(0))
				return true, false
			// Ctrl+C on the conversation copies all of it.
			case msg.wparam == 'C' && msg.hwnd == w.list && ctrlDown():
				w.copyAll()
				return true, false
			// Enter in the box sends what is in it, the way every chat does, and on a
			// button presses it.
			case msg.wparam == vkReturn && msg.hwnd == w.say:
				w.send()
				return true, false
			case msg.wparam == vkReturn && w.buttonOf(msg.hwnd) != nil:
				procSendMessage.Call(msg.hwnd, bmClick, 0, 0)
				return true, false
			case msg.wparam == vkEscape && w.sheetUp:
				w.closeSheet()
				return true, false
			case msg.wparam == vkEscape && w.popUp:
				w.togglePeople()
				return true, false
			}
		}
		// Tab and Shift+Tab move between the controls, as in a dialog.
		if w.hwnd != 0 {
			if handled, _, _ := procIsDialogMessage.Call(w.hwnd, uintptr(unsafe.Pointer(msg))); handled != 0 {
				return true, false
			}
		}
		return false, false
	})
}

func ctrlDown() bool {
	state, _, _ := procGetKeyState.Call(platform.VkControl)
	return int16(state) < 0
}

func (w *chatWindow) tear() {
	if w.hwnd == 0 {
		return
	}
	w.mu.Lock()
	hwnd := w.hwnd
	w.hwnd = 0
	w.mu.Unlock()
	procDestroyWindow.Call(hwnd)
}

// px is a length at 100% at the window's scale now.
func (w *chatWindow) px(v float64) int { return int(math.Round(v * float64(w.dpi) / 96)) }

func (w *chatWindow) pxf(v float64) float64 { return v * float64(w.dpi) / 96 }

// fontOf is the window's font of a size in pixels at 100% and a weight.
func (w *chatWindow) fontOf(size int, weight int) uintptr {
	return w.font.get(w.dpi, fontKey{px: size, weight: weight})
}

func (w *chatWindow) monoOf(size int, weight int) uintptr {
	return w.font.get(w.dpi, fontKey{mono: true, px: size, weight: weight})
}

const (
	regular  = 400
	semibold = 600
	bold     = 700
)

// build makes the window, hidden: it is shown when there is something in it
// for somebody to see.
func (w *chatWindow) build() {
	class := utf16("ViewScaleChat")
	w.hwnd, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)),
		uintptr(unsafe.Pointer(utf16("ViewScale"))), wsOverlappedWindow|wsClipChildren,
		0x80000000, 0x80000000, 400, 560, 0, 0, 0, 0) // CW_USEDEFAULT
	if w.hwnd == 0 {
		return
	}
	w.dpi = dpiOf(w.hwnd)
	dc, _, _ := platform.GetDC.Call(0)
	pickFaces(dc)
	platform.ReleaseDC.Call(0, dc)
	w.place()
	w.mark = loadIcon(48)

	w.buttons = map[uintptr]*button{}
	onRaised := func(p *palette) color { return p.raised }
	onSurface := func(p *palette) color { return p.surface }
	onSoft := func(p *palette) color { return p.accentSoft }
	w.list = w.child(w.hwnd, "ViewScaleChatList", "", wsVScroll|wsTabStop, idChatList)
	w.say = w.child(w.hwnd, "EDIT", "", wsTabStop|esAutoHScroll, idChatSay)
	procSendMessage.Call(w.say, emSetMargins, 3, 0)
	procSendMessage.Call(w.say, emSetCueBanner, 1, uintptr(unsafe.Pointer(utf16(messageHint))))
	w.command = w.child(w.hwnd, "EDIT", "", wsVScroll|esMultiline|esReadOnly|esAutoVScroll|esNoHideSel, idChatCommand)
	procSendMessage.Call(w.command, emSetMargins, 3, 0)
	w.addButton(w.hwnd, idChatSend, "Send", lookSend, onSurface)
	w.addButton(w.hwnd, idChatPeople, "Show", lookLink, onRaised)
	w.addButton(w.hwnd, idChatStop, stopAllowing, lookLink, onSoft)
	w.addButton(w.hwnd, idChatDeny, "Deny", lookPlain, onRaised)
	// The card's second and third buttons are labelled with the answers the
	// question shown offers there.
	w.addButton(w.hwnd, idChatAllow, wire.ChoiceAllow.Label(), lookPlain, onRaised)
	w.addButton(w.hwnd, idChatSession, wire.ChoiceAlways.Label(), lookPlain, onRaised)
	w.addButton(w.hwnd, idChatQuit, "Quit", lookPlain, onSurface)
	w.addButton(w.hwnd, idChatConsent, "Allow", lookPrimary, onSurface)

	// The list of everybody, and the sheet the close box opens, are windows of
	// their own over the rest, each holding its own buttons.
	w.pop = w.childEx(w.hwnd, wsExControlParent, "ViewScaleChatPeople", "", 0, idChatPop)
	w.sheet = w.childEx(w.hwnd, wsExControlParent, "ViewScaleChatSheet", "", 0, idChatSheet)
	w.addButton(w.sheet, idChatKeep, "Keep open", lookPlain, onRaised)
	w.addButton(w.sheet, idChatEnd, "End session", lookDanger, onRaised)
	for _, over := range []uintptr{w.pop, w.sheet} {
		procShowWindow.Call(over, 0)                                                // SW_HIDE
		procSetWindowPos.Call(over, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActive) // HWND_TOP
	}

	w.retheme()
	w.refont()
	w.layout()
	w.drawCard()
	// The caret goes in the box for when the window is next clicked or shown
	// from the tray, because a plain window is not a dialog and nothing gives
	// one of its children the keyboard on its own.
	procSetFocus.Call(w.say)
}

// place sizes the window to 400 by 560 at the screen's scale and puts it at the
// bottom right of the screen it opened on. A temporary session on a computer
// with a Device installed opens beside where that one's window opens, so the
// two never sit on each other.
func (w *chatWindow) place() {
	monitor, _, _ := procMonitorFromWindow.Call(w.hwnd, 1) // MONITOR_DEFAULTTOPRIMARY
	info := struct {
		size        uint32
		whole, work platform.Rect
		flags       uint32
	}{}
	info.size = uint32(unsafe.Sizeof(info))
	procGetMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info)))
	width, height := w.px(400), w.px(560)
	x := int(info.work.Right) - width - w.px(24)
	y := int(info.work.Bottom) - height - w.px(24)
	if (w.consenting || temporarySession()) && len(host.InstalledDevices()) > 0 {
		x -= width + w.px(16)
	}
	x, y = max(x, int(info.work.Left)), max(y, int(info.work.Top))
	procSetWindowPos.Call(w.hwnd, 0, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0x0004|swpNoActive) // SWP_NOZORDER
}

func (w *chatWindow) child(parent uintptr, class, text string, style uintptr, id uintptr) uintptr {
	return w.childEx(parent, 0, class, text, style, id)
}

func (w *chatWindow) childEx(parent uintptr, exStyle uintptr, class, text string, style uintptr, id uintptr) uintptr {
	hwnd, _, _ := procCreateWindowEx.Call(exStyle, uintptr(unsafe.Pointer(utf16(class))),
		uintptr(unsafe.Pointer(utf16(text))), wsChild|wsVisible|wsClipSiblings|style,
		0, 0, 0, 0, parent, id, 0, 0)
	return hwnd
}

// addButton is one button, drawn by drawButton, with a word of its own.
func (w *chatWindow) addButton(parent uintptr, id uintptr, label string, how look, on func(*palette) color) {
	hwnd := w.child(parent, "BUTTON", label, wsTabStop|bsOwnerDraw, id)
	w.buttons[id] = &button{hwnd: hwnd, look: how, label: label, on: on}
	hoverable(hwnd)
}

func (w *chatWindow) buttonOf(hwnd uintptr) *button {
	for _, b := range w.buttons {
		if b.hwnd == hwnd {
			return b
		}
	}
	return nil
}

// relabel changes a button's word.
// answerButton is the card's button at index i pressed: the answer the
// question shown offers there.
func (w *chatWindow) answerButton(i int) {
	if w.ask == nil {
		return
	}
	if said := CardAnswer(w.ask.q, i); said != wire.ChoiceNone {
		theBar.Answer(w.ask, said)
	}
}

func (w *chatWindow) relabel(id uintptr, label string) {
	if b := w.buttons[id]; b != nil && b.label != label {
		b.label = label
		procSetWindowText.Call(b.hwnd, uintptr(unsafe.Pointer(utf16(label))))
		procInvalidateRect.Call(b.hwnd, 0, 0)
	}
}

// retheme reads the system's light or dark and draws in it.
func (w *chatWindow) retheme() {
	w.dark = systemDark()
	w.pal = lightPalette
	if w.dark {
		w.pal = darkPalette
	}
	darkTitle(w.hwnd, w.dark)
	for _, control := range []uintptr{w.list, w.command, w.say} {
		themeControl(control, w.dark)
	}
	for _, brush := range []uintptr{w.brushRaised, w.brushSurface} {
		if brush != 0 {
			procDeleteObject.Call(brush)
		}
	}
	w.brushRaised, _, _ = procCreateBrush.Call(w.pal.raised.colorref())
	w.brushSurface, _, _ = procCreateBrush.Call(w.pal.surface.colorref())
	w.rowsFor = [3]int{}
	w.invalidateAll()
}

// refont puts the window's type in its text boxes, at the scale now.
func (w *chatWindow) refont() {
	procSendMessage.Call(w.say, wmSetFont, w.fontOf(14, regular), 1)
	procSendMessage.Call(w.command, wmSetFont, w.monoOf(13, regular), 1)
	w.rowsFor = [3]int{}
}

func (w *chatWindow) invalidateAll() {
	for _, hwnd := range []uintptr{w.hwnd, w.list, w.pop, w.sheet} {
		procInvalidateRect.Call(hwnd, 0, 0)
	}
	for _, b := range w.buttons {
		procInvalidateRect.Call(b.hwnd, 0, 0)
	}
}

func (w *chatWindow) client(hwnd uintptr) (int, int) {
	var r platform.Rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return int(r.Right - r.Left), int(r.Bottom - r.Top)
}

// paintWith answers WM_PAINT for one of the window's parts, drawn by paint
// off screen and shown in one go.
func (w *chatWindow) paintWith(hwnd uintptr, paint func(*canvas)) {
	var ps paintStruct
	dc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	width, height := w.client(hwnd)
	if c := newCanvas(dc, width, height); c != nil {
		paint(c)
		c.show(dc, 0, 0)
		c.free()
	}
	procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
}

func (w *chatWindow) wndProc(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	switch message {
	case wmPaint:
		w.paintWith(hwnd, w.paintMain)
		return 0
	case wmEraseBkgnd:
		return 1
	case wmSize:
		if w.hwnd != 0 {
			w.layout()
		}
		return 0
	case wmGetMinMaxInfo:
		// MINMAXINFO: its smallest tracking size is the fourth point.
		limits := (*[5]struct{ x, y int32 })(unsafe.Pointer(lparam))
		if w.dpi != 0 {
			limits[3].x, limits[3].y = int32(w.px(340)), int32(w.px(420))
		}
		return 0
	case wmDPIChanged:
		w.dpi = int(wparam & 0xffff)
		suggested := (*platform.Rect)(unsafe.Pointer(lparam))
		w.refont()
		procSetWindowPos.Call(hwnd, 0, uintptr(suggested.Left), uintptr(suggested.Top),
			uintptr(suggested.Right-suggested.Left), uintptr(suggested.Bottom-suggested.Top), 0x0004|swpNoActive)
		w.layout()
		w.invalidateAll()
		return 0
	case wmSettingChange, wmThemeChanged:
		w.retheme()
		w.layout()
	case wmRefresh:
		w.refresh()
		return 0
	case wmBar:
		w.drawCard()
		return 0
	case wmTimer:
		if wparam == barTimer {
			theBar.Expire()
			w.tick()
		}
		return 0
	case wmMouseActivate:
		// Clicked, this window takes the keyboard -- MA_ACTIVATE -- and the click
		// lands where it was aimed.
		return 1
	case wmActivate:
		// Coming forward from the keyboard or from a new line puts the caret where
		// somebody would type, or on Deny while a question is up.
		if wparam&0xffff != 0 {
			w.focus()
		}
		return 0
	case wmDrawItem:
		w.drawButton(lparam)
		return 1
	case wmCtlColorEdit, wmCtlColorStatic:
		// The message box sits on the raised field, the command on the card's
		// sunken box; both in the window's ink.
		procSetTextColor.Call(wparam, w.pal.ink.colorref())
		if lparam == w.command {
			procSetBkColor.Call(wparam, w.pal.surface.colorref())
			return w.brushSurface
		}
		procSetBkColor.Call(wparam, w.pal.raised.colorref())
		return w.brushRaised
	case wmCommand:
		if lparam != 0 && wparam>>16 == 0 { // BN_CLICKED
			w.clicked(wparam & 0xffff)
		}
		return 0
	case wmClose:
		w.closeBox()
		return 0
	}
	answer, _, _ := procDefWindowProc.Call(hwnd, uintptr(message), wparam, lparam)
	return answer
}

// clicked is one of the window's buttons pressed.
func (w *chatWindow) clicked(id uintptr) {
	switch id {
	case idChatSend:
		w.send()
	case idChatDeny:
		theBar.Answer(w.ask, wire.ChoiceDeny)
	case idChatAllow:
		w.answerButton(1)
	case idChatSession:
		w.answerButton(2)
	case idChatPeople:
		w.togglePeople()
	case idChatStop:
		go func() {
			if reply, ok := chatAsk(bridge.AskChatStopAllowing, struct{}{}); ok {
				w.took(reply)
			}
		}()
	case idChatQuit:
		w.answerConsent(false)
	case idChatConsent:
		w.answerConsent(true)
	case idChatKeep:
		w.closeSheet()
	case idChatEnd:
		theBar.Closed(w.ask)
		w.closeSheet()
		go endSession()
	}
}

func (w *chatWindow) answerConsent(yes bool) {
	if !w.consenting {
		return
	}
	if yes {
		w.consenting = false
		w.layout()
		w.focus()
	}
	select {
	case w.consentSaid <- yes:
	default:
	}
}

// closeBox is the close box. Asking for consent, it is Quit. A temporary
// session's one window ends the session, there and then, and goes with it:
// closing is the answer, so nothing asks again. Any other window goes, and the
// conversation with it, until the next line or question brings it back; a
// question up is answered Deny, as the close box on the prompt before this
// window was.
func (w *chatWindow) closeBox() {
	switch {
	case w.consenting:
		w.answerConsent(false)
	case temporarySession():
		theBar.Closed(w.ask)
		procShowWindow.Call(w.hwnd, 0) // SW_HIDE
		go endSession()
	default:
		theBar.Closed(w.ask)
		w.chat.clear()
		procShowWindow.Call(w.hwnd, 0) // SW_HIDE
		w.refresh()
	}
}

// focus gives the keyboard to Deny while a question is up, to the sheet's Keep
// open while it is open, to Allow while consent is asked, and to the box
// somebody types in otherwise.
func (w *chatWindow) focus() {
	switch {
	case w.consenting:
		procSetFocus.Call(w.buttons[idChatConsent].hwnd)
	case w.sheetUp:
		procSetFocus.Call(w.buttons[idChatKeep].hwnd)
	case w.ask != nil:
		procSetFocus.Call(w.buttons[idChatDeny].hwnd)
	default:
		procSetFocus.Call(w.say)
	}
}

func (w *chatWindow) send() {
	if w.say == 0 || !w.chat.anybody() {
		return
	}
	var buf [chat.MaxText + 1]uint16
	length, _, _ := procGetWindowText.Call(w.say, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	said := strings.TrimSpace(windows.UTF16ToString(buf[:length]))
	if said == "" {
		return
	}
	procSetWindowText.Call(w.say, uintptr(unsafe.Pointer(utf16(""))))
	w.pinned = true
	// Off the window thread: the service is at the other end of a socket, and a
	// message loop that waits on one stops drawing.
	go func() {
		if reply, ok := chatAsk(bridge.AskChatSay, bridge.ChatSayAsk{Text: said}); ok {
			w.took(reply)
		}
	}()
}

func (w *chatWindow) copyAll() {
	lines, _, _, _ := w.chat.now()
	platform.SetClipboardText(transcript(lines, "\r\n"))
}

// refresh redraws what changed in the conversation and who is connected.
func (w *chatWindow) refresh() {
	procSetWindowText.Call(w.hwnd, uintptr(unsafe.Pointer(utf16("ViewScale"))))
	_, people, _, _ := w.chat.now()
	if len(people) < 2 && w.popUp {
		w.togglePeople()
	}
	w.layout()
	w.invalidateAll()
}

// ---- the question card ----

// drawCard shows the question first in line, or takes the card down when
// there is none. While one is up the window stays in front of every other,
// so a question asked while somebody works in something else is seen, and
// Deny has the keyboard.
func (w *chatWindow) drawCard() {
	a, deadline, behind := theBar.First()
	arrived := a != nil && a != w.ask
	w.deadline, w.behind = deadline, behind
	if a == w.ask {
		w.layout()
		w.tick()
		return
	}
	w.ask = a
	if a != nil {
		labels := CardButtons(a.q)
		if len(labels) > 1 {
			w.relabel(idChatAllow, labels[1])
		}
		if len(labels) > 2 {
			w.relabel(idChatSession, labels[2])
		}
		if a.q.Kind == wire.KindCommands {
			// An edit box breaks lines only where it is given CR LF.
			text := strings.ReplaceAll(strings.ReplaceAll(a.q.Command, "\r\n", "\n"), "\n", "\r\n")
			procSendMessage.Call(w.command, wmSetText, 0, uintptr(unsafe.Pointer(utf16(text))))
		}
		procSetTimer.Call(w.hwnd, barTimer, barTick, 0)
	} else {
		procKillTimer.Call(w.hwnd, barTimer)
	}
	if (a != nil) != w.topmost {
		w.topmost = a != nil
		after := hwndNoTopmost
		if w.topmost {
			after = hwndTopmost
		}
		procSetWindowPos.Call(w.hwnd, after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActive)
	}
	w.layout()
	if arrived {
		w.flash()
	}
	if front, _, _ := procGetForegroundWindow.Call(); front == w.hwnd || a == nil {
		w.focus()
	}
	w.invalidateAll()
}

// tick redraws the countdown.
func (w *chatWindow) tick() {
	if w.ask != nil {
		r := platform.Rect{Left: int32(w.at.timer.x), Top: int32(w.at.timer.y), Right: int32(w.at.timer.x + w.at.timer.w), Bottom: int32(w.at.timer.bottom())}
		procInvalidateRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r)), 0)
	}
}

// ---- layout ----

// layout works out where everything goes for the window's size and what it
// shows, and moves the controls there.
func (w *chatWindow) layout() {
	if w.hwnd == 0 || w.dpi == 0 {
		return
	}
	width, height := w.client(w.hwnd)
	_, people, allowed, _ := w.chat.now()
	place := map[uintptr]box{}

	if w.consenting {
		w.layoutConsent(width, height, place)
		w.arrange(place)
		return
	}

	w.at.strip = box{0, 0, width, w.stripHeight(width, people)}
	y := w.at.strip.bottom() + 1
	if len(people) > 1 {
		label := "Show"
		if w.popUp {
			label = "Hide"
		}
		w.relabel(idChatPeople, label)
		lw, _ := w.textSize(label, w.fontOf(12, semibold))
		right := width - w.px(16)
		if temporarySession() {
			right -= w.badgeWidth() + w.px(8)
		}
		place[idChatPeople] = box{right - lw - w.px(4), (w.at.strip.h - w.px(24)) / 2, lw + w.px(8), w.px(24)}
	}

	w.at.card = box{}
	if w.ask != nil {
		y = w.layoutCard(y, width, place)
	}

	bottom := height - w.px(60) - 1
	w.at.composer = box{0, bottom + 1, width, w.px(60)}
	sendW, _ := w.textSize("Send", w.fontOf(13, semibold))
	sendW += w.px(32)
	field := box{w.px(16), w.at.composer.y + w.px(12), width - w.px(32) - sendW - w.px(8), w.px(36)}
	w.at.field = field
	place[idChatSend] = box{field.x + field.w + w.px(8), field.y, sendW, field.h}
	_, lineH := w.textSize("Ag", w.fontOf(14, regular))
	lineH += w.px(4)
	place[idChatSay] = box{field.x + w.px(11), field.y + (field.h-lineH)/2, field.w - w.px(22), lineH}

	w.at.allowed = box{}
	if allowed {
		w.at.allowed = box{w.px(16), bottom - w.px(8) - w.px(30), width - w.px(32), w.px(30)}
		lw, _ := w.textSize(stopAllowing, w.fontOf(12, semibold))
		place[idChatStop] = box{w.at.allowed.x + w.at.allowed.w - w.px(10) - lw - w.px(4), w.at.allowed.y + w.px(3), lw + w.px(8), w.px(24)}
		bottom = w.at.allowed.y - w.px(8)
	}

	w.at.list = box{0, y, width, max(bottom-y, 0)}
	place[idChatList] = w.at.list

	if w.popUp {
		rows := min(len(people), 8)
		place[idChatPop] = box{w.px(12), w.at.strip.bottom() + w.px(4), width - w.px(24), rows*w.px(42) + w.px(16)}
	}
	if w.sheetUp {
		place = map[uintptr]box{idChatSheet: {0, 0, width, height}}
	}
	w.arrange(place)
	w.relist()
	procEnableWindow.Call(w.buttons[idChatSend].hwnd, boolArg(len(people) > 0))
}

func boolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// layoutCard lays the question card out from y, and answers where the
// conversation starts under it.
func (w *chatWindow) layoutCard(y, width int, place map[uintptr]box) int {
	q := w.ask.q
	card := box{w.px(12), y + w.px(12), width - w.px(24), 0}
	inner := box{card.x + w.px(15), card.y + w.px(12), card.w - w.px(29), 0}
	at := inner.y
	w.at.head = box{inner.x, at, inner.w, w.px(22)}
	at += w.px(22) + w.px(8)
	_, whoH := measure(w.measureDC(), cardAsker(q)+cardWants(q), w.fontOf(13, regular), inner.w, true)
	w.release()
	w.at.who = box{inner.x, at, inner.w, whoH}
	at += whoH
	w.at.cmd = box{}
	if q.Kind == wire.KindCommands {
		at += w.px(8)
		textW := inner.w - w.px(20)
		dc := w.measureDC()
		_, oneH := measure(dc, "Ag", w.monoOf(13, regular), textW, false)
		_, allH := measure(dc, q.Command, w.monoOf(13, regular), textW, true)
		w.release()
		lines := max(1, (allH+oneH-1)/max(oneH, 1))
		scrolls := lines > 5
		if scrolls {
			_, allH = measure(w.measureDC(), q.Command, w.monoOf(13, regular), textW-w.px(17), true)
			w.release()
			lines = 5
		}
		textH := lines*oneH + w.px(2)
		w.at.cmd = box{inner.x, at, inner.w, textH + w.px(16)}
		place[idChatCommand] = box{inner.x + w.px(8), at + w.px(8), inner.w - w.px(14), textH}
		procShowScrollBar.Call(w.command, 1, boolArg(scrolls))
		at = w.at.cmd.bottom()
	}
	at += w.px(10)
	w.at.timer = box{inner.x, at, inner.w, w.px(16)}
	at += w.px(16) + w.px(12)
	// The buttons share the width: one, one and one and a third for three,
	// halves for two. Each is drawn with room round it for its focus ring.
	ring := w.px(4)
	gap := w.px(8)
	weights := []float64{1, 1, 1.3}
	ids := []uintptr{idChatDeny, idChatAllow, idChatSession}
	if n := min(max(len(q.Offers), 1), len(ids)); n < len(ids) {
		weights, ids = weights[:n], ids[:n]
	}
	total := 0.0
	for _, weight := range weights {
		total += weight
	}
	free := float64(inner.w - gap*(len(ids)-1))
	x := float64(inner.x)
	for i, id := range ids {
		bw := free * weights[i] / total
		place[id] = box{int(math.Round(x)) - ring, at - ring, int(math.Round(bw)) + 2*ring, w.px(32) + 2*ring}
		x += bw + float64(gap)
	}
	at += w.px(32) + w.px(12)
	card.h = at - card.y
	w.at.card = card
	return card.bottom()
}

// layoutConsent centres the consent screen, the mark at its top left.
func (w *chatWindow) layoutConsent(width, height int, place map[uintptr]box) {
	inner := width - w.px(56)
	dc := w.measureDC()
	_, titleH := measure(dc, consentTitle, w.fontOf(20, semibold), inner, true)
	_, bodyH := measure(dc, consentBody(), w.fontOf(14, regular), inner, true)
	_, fineH := measure(dc, consentFine, w.fontOf(12, regular), inner, true)
	w.release()
	total := w.px(48) + w.px(16) + titleH + w.px(8) + bodyH + w.px(8) + fineH + w.px(22) + w.px(34)
	top := max((height-total)/2, w.px(28))
	buttonsY := top + total - w.px(34)
	ring := w.px(4)
	half := (inner - w.px(8)) / 2
	place[idChatQuit] = box{w.px(28) - ring, buttonsY - ring, half + 2*ring, w.px(34) + 2*ring}
	place[idChatConsent] = box{w.px(28) + half + w.px(8) - ring, buttonsY - ring, half + 2*ring, w.px(34) + 2*ring}
	w.at.card = box{w.px(28), top, inner, total}
}

// arrange moves every control to where layout put it, and hides the rest.
func (w *chatWindow) arrange(place map[uintptr]box) {
	controls := map[uintptr]uintptr{idChatList: w.list, idChatSay: w.say, idChatCommand: w.command, idChatPop: w.pop, idChatSheet: w.sheet}
	for id, b := range w.buttons {
		if id != idChatKeep && id != idChatEnd {
			controls[id] = b.hwnd
		}
	}
	for id, hwnd := range controls {
		b, shown := place[id]
		if !shown {
			procShowWindow.Call(hwnd, 0) // SW_HIDE
			continue
		}
		procMoveWindow.Call(hwnd, uintptr(b.x), uintptr(b.y), uintptr(b.w), uintptr(b.h), 1)
		procShowWindow.Call(hwnd, 8) // SW_SHOWNA
	}
	if w.sheetUp {
		w.layoutSheet()
	}
	procInvalidateRect.Call(w.hwnd, 0, 0)
}

// measureDC is a DC to measure text with; release lets it go.
var measuring uintptr

func (w *chatWindow) measureDC() uintptr {
	measuring, _, _ = platform.GetDC.Call(w.hwnd)
	return measuring
}

func (w *chatWindow) release() {
	if measuring != 0 {
		platform.ReleaseDC.Call(w.hwnd, measuring)
		measuring = 0
	}
}

func (w *chatWindow) textSize(words string, font uintptr) (int, int) {
	width, height := measure(w.measureDC(), words, font, 1<<15, false)
	w.release()
	return width, height
}

// ---- painting the window ----

func (w *chatWindow) paintMain(c *canvas) {
	p := &w.pal
	c.fill(0, 0, c.w, c.h, p.surface)
	if w.consenting {
		w.paintConsent(c)
		return
	}
	w.paintStrip(c)
	if w.ask != nil {
		w.paintCard(c)
	}
	if w.at.allowed.h > 0 {
		b := w.at.allowed
		c.round(float64(b.x), float64(b.y), float64(b.w), float64(b.h), even(w.pxf(8)), p.accentSoft)
		_, lineH := w.textSize(allowedBarLine, w.fontOf(12, regular))
		c.text(allowedBarLine, w.fontOf(12, regular), p.ink, b.x+w.px(10), b.y+(b.h-lineH)/2, b.w-w.px(120), lineH, dtSingleLine|dtEndEllipsis)
	}
	b := w.at.composer
	c.fill(0, b.y-1, c.w, 1, p.line)
	f := w.at.field
	c.framed(float64(f.x), float64(f.y), float64(f.w), float64(f.h), even(float64(f.h)/2), p.raised, p.line, 1)
}

// paintStrip is who is connected: their faces and the line beside them.
func (w *chatWindow) paintStrip(c *canvas) {
	p := &w.pal
	_, people, _, _ := w.chat.now()
	s := w.at.strip
	c.fill(0, 0, s.w, s.h, p.raised)
	c.fill(0, s.h, s.w, 1, p.line)
	x := w.px(16)
	connecting := temporarySession() && !connectedNow()
	under, nobodyH := w.nobodyText(s.w, people)
	var name string
	switch {
	case connecting:
		w.ghost(c, x, (s.h-w.px(32))/2)
		x += w.px(32)
		name = "Connecting…"
	case len(people) == 0:
		w.ghost(c, x, (s.h-w.px(32))/2)
		x += w.px(32)
		name = stripName(people)
	default:
		x = w.paintFaces(c, x, (s.h-w.px(34))/2, people)
		name = stripName(people)
	}
	x += w.px(10)
	if temporarySession() {
		w.paintBadge(c, s.w-w.px(16)-w.badgeWidth(), (s.h-w.px(20))/2)
	}
	right := w.stripRight(s.w, people)
	nameFont, underFont := w.fontOf(14, semibold), w.fontOf(12, regular)
	_, nameH := w.textSize("Ag", nameFont)
	_, underH := w.textSize("Ag", underFont)
	switch {
	case connecting:
		underH = 0
	case len(people) == 0:
		underH = nobodyH
	}
	top := (s.h - nameH - underH) / 2
	c.text(name, nameFont, p.ink, x, top, max(right-x, 0), nameH, dtSingleLine|dtEndEllipsis)
	switch {
	case connecting:
	case len(people) == 0:
		c.text(under, underFont, p.muted, x, top+nameH, max(right-x, 0), underH, dtWordBreak|dtEditCtl)
	default:
		dot := w.pxf(7)
		c.circle(float64(x), float64(top+nameH)+(float64(underH)-dot)/2+w.pxf(1), dot, p.ok)
		c.text(connectedLine, underFont, p.ok, x+w.px(13), top+nameH, max(right-x-w.px(13), 0), underH, dtSingleLine)
	}
}

// stripRight is where the strip's words end: short of the badge a temporary
// session has, and of Show where there is more than one person.
func (w *chatWindow) stripRight(width int, people []wire.PresentOn) int {
	right := width - w.px(16)
	if temporarySession() {
		right -= w.badgeWidth() + w.px(8)
	}
	if len(people) > 1 {
		lw, _ := w.textSize("Hide", w.fontOf(12, semibold))
		right -= lw + w.px(12)
	}
	return right
}

// nobodyText is the grey line under "Nobody connected.", broken to fit, and
// how tall it comes out.
func (w *chatWindow) nobodyText(width int, people []wire.PresentOn) (string, int) {
	if len(people) > 0 || (temporarySession() && !connectedNow()) {
		return "", 0
	}
	text := nobodyLine(temporarySession())
	_, height := measure(w.measureDC(), text, w.fontOf(12, regular), w.stripRight(width, people)-w.px(58), true)
	w.release()
	return text, height
}

// stripHeight is the strip's: 58 at 100%, more where the line under nobody
// takes two.
func (w *chatWindow) stripHeight(width int, people []wire.PresentOn) int {
	_, under := w.nobodyText(width, people)
	_, nameH := w.textSize("Ag", w.fontOf(14, semibold))
	return max(w.px(58), nameH+under+w.px(24))
}

// ghost is the face of nobody: an empty dashed circle with a dash in it.
func (w *chatWindow) ghost(c *canvas, x, y int) {
	d := w.pxf(32)
	c.circle(float64(x), float64(y), d, w.pal.line)
	c.circle(float64(x)+1, float64(y)+1, d-2, w.pal.surface)
	c.text("—", w.fontOf(12, semibold), w.pal.muted, x, y, int(d), int(d), dtCenter|dtVCenter|dtSingleLine)
}

// paintFaces draws everybody's face from x: one alone at 32, several stacked
// at 34 with a ring of the strip's colour between them, at most four. A person
// with their agent is one entry, the agent's face tucked behind theirs on the
// left, closer than the stack. It answers where the faces end.
func (w *chatWindow) paintFaces(c *canvas, x, y int, people []wire.PresentOn) int {
	p := &w.pal
	if len(people) == 1 && !(people[0].Person && people[0].Agent) {
		size := 32.0
		bg, fg := p.faces[0].bg, p.faces[0].fg
		letters := initials(people[0].Name)
		if !people[0].Person {
			bg, fg, letters = p.attnSoft, p.attn, agentFace
		}
		w.face(c, float64(x), float64(y)+w.pxf(1), size, letters, bg, fg, false)
		return x + w.px(size)
	}
	end := x
	for i, person := range people {
		if i == 4 {
			break
		}
		bg, fg := p.faces[i%4].bg, p.faces[i%4].fg
		switch {
		case person.Person && person.Agent:
			w.face(c, float64(x), float64(y)+w.pxf(3), 28, agentFace, p.attnSoft, p.attn, false)
			w.face(c, float64(x)+w.pxf(13), float64(y), 34, initials(person.Name), bg, fg, true)
			end = x + w.px(47)
		case person.Agent:
			w.face(c, float64(x), float64(y), 34, agentFace, p.attnSoft, p.attn, true)
			end = x + w.px(34)
		default:
			w.face(c, float64(x), float64(y), 34, initials(person.Name), bg, fg, true)
			end = x + w.px(34)
		}
		x = end - w.px(10)
	}
	return end
}

// face is one face, size across at 100%; ringed has a 2px ring of the strip's
// colour round it, so a face over another stands apart from it.
func (w *chatWindow) face(c *canvas, x, y, size float64, letters string, bg, fg color, ringed bool) {
	d := w.pxf(size)
	if ringed {
		c.circle(x, y, d, w.pal.raised)
		x, y, d = x+w.pxf(2), y+w.pxf(2), d-w.pxf(4)
	}
	c.circle(x, y, d, bg)
	c.text(letters, w.fontOf(int(math.Round(size*0.37)), semibold), fg, int(x), int(y), int(math.Ceil(d)), int(math.Ceil(d)), dtCenter|dtVCenter|dtSingleLine)
}

func (w *chatWindow) badgeWidth() int {
	lw, _ := w.textSize(temporaryBadge, w.fontOf(11, semibold))
	return lw + w.px(16)
}

func (w *chatWindow) paintBadge(c *canvas, x, y int) {
	bw := w.badgeWidth()
	c.round(float64(x), float64(y), float64(bw), w.pxf(20), even(w.pxf(10)), w.pal.attnSoft)
	c.text(temporaryBadge, w.fontOf(11, semibold), w.pal.attn, x, y, bw, w.px(20), dtCenter|dtVCenter|dtSingleLine)
}

// paintCard is the question: what is asked, by whom, the command and the rule
// that held it, and the time left. Its buttons are drawn as buttons.
func (w *chatWindow) paintCard(c *canvas) {
	p := &w.pal
	q := w.ask.q
	k := w.at.card
	x, y, cw, ch := float64(k.x), float64(k.y), float64(k.w), float64(k.h)
	radius := even(w.pxf(10))
	c.shadow(x, y, cw, ch, radius, w.pxf(8), w.pxf(2), 0.08)
	c.framed(x, y, cw, ch, radius, p.raised, p.line, 1)
	// The attention stripe down its left edge, inside its rounded corners.
	stripe := w.pxf(3)
	c.shape(x, y, stripe+1, ch, p.attn, func(px, py float64) float64 {
		return clamp01(0.5-boxDistance(px, py, x, y, cw, ch, radius)) * clamp01(x+stripe-px+0.5)
	})

	h := w.at.head
	icon := w.pxf(22)
	c.round(float64(h.x), float64(h.y), icon, icon, even(w.pxf(6)), p.attnSoft)
	if q.Kind == wire.KindCommands {
		c.text(">_", w.monoOf(10, bold), p.attn, h.x, h.y, int(icon), int(icon), dtCenter|dtVCenter|dtSingleLine)
	} else {
		c.text("●", w.fontOf(10, bold), p.attn, h.x, h.y, int(icon), int(icon), dtCenter|dtVCenter|dtSingleLine)
	}
	titleX := h.x + int(icon) + w.px(8)
	right := h.x + h.w
	if w.behind > 0 {
		chip := waitingBehind(w.behind)
		lw, lh := w.textSize(chip, w.fontOf(11, semibold))
		chipW, chipH := lw+w.px(18), lh+w.px(6)
		cx, cy := right-chipW, h.y+(h.h-chipH)/2
		c.framed(float64(cx), float64(cy), float64(chipW), float64(chipH), even(float64(chipH)/2), p.surface, p.line, 1)
		c.text(chip, w.fontOf(11, semibold), p.muted, cx, cy, chipW, chipH, dtCenter|dtVCenter|dtSingleLine)
		right = cx - w.px(8)
	}
	c.text(cardTitle(q), w.fontOf(15, semibold), p.ink, titleX, h.y, max(right-titleX, 0), h.h, dtVCenter|dtSingleLine|dtEndEllipsis)

	// Who is asking, by name in the ink, and what they want in grey; on one line
	// where it fits, and all grey, wrapped, where it does not.
	who := w.at.who
	asker, wants := cardAsker(q), cardWants(q)
	nameW, lineH := w.textSize(asker, w.fontOf(13, semibold))
	restW, _ := w.textSize(wants, w.fontOf(13, regular))
	if nameW+restW <= who.w {
		c.text(asker, w.fontOf(13, semibold), p.ink, who.x, who.y, nameW, lineH, dtSingleLine)
		c.text(wants, w.fontOf(13, regular), p.muted, who.x+nameW, who.y, who.w-nameW, lineH, dtSingleLine)
	} else {
		c.text(asker+wants, w.fontOf(13, regular), p.muted, who.x, who.y, who.w, who.h, dtWordBreak|dtEditCtl)
	}

	if w.at.cmd.h > 0 {
		b := w.at.cmd
		c.framed(float64(b.x), float64(b.y), float64(b.w), float64(b.h), even(w.pxf(6)), p.surface, p.line, 1)
	}

	t := w.at.timer
	secsW := w.px(36)
	barW := float64(t.w - secsW - w.px(10))
	barY := float64(t.y) + float64(t.h)/2 - w.pxf(2)
	c.round(float64(t.x), barY, barW, w.pxf(4), even(w.pxf(2)), p.line)
	fill := p.accent
	if time.Until(w.deadline) <= barLow {
		fill = p.attn
	}
	if share := left(w.ask, w.deadline); share > 0 {
		c.round(float64(t.x), barY, max(barW*share, w.pxf(4)), w.pxf(4), even(w.pxf(2)), fill)
	}
	c.text(Remaining(w.deadline), w.fontOf(12, semibold), p.muted, t.x+t.w-secsW, t.y, secsW, t.h, dtRight|dtVCenter|dtSingleLine)
}

// paintConsent is the consent screen: the mark, the question, and what it
// allows.
func (w *chatWindow) paintConsent(c *canvas) {
	p := &w.pal
	k := w.at.card
	if w.mark != 0 {
		procDrawIconEx.Call(c.dc, uintptr(k.x), uintptr(k.y), w.mark, uintptr(w.px(48)), uintptr(w.px(48)), 0, 0, 3) // DI_NORMAL
	}
	y := k.y + w.px(48) + w.px(16)
	dc := w.measureDC()
	_, titleH := measure(dc, consentTitle, w.fontOf(20, semibold), k.w, true)
	_, bodyH := measure(dc, consentBody(), w.fontOf(14, regular), k.w, true)
	_, fineH := measure(dc, consentFine, w.fontOf(12, regular), k.w, true)
	w.release()
	c.text(consentTitle, w.fontOf(20, semibold), p.ink, k.x, y, k.w, titleH, dtWordBreak)
	y += titleH + w.px(8)
	c.text(consentBody(), w.fontOf(14, regular), p.ink, k.x, y, k.w, bodyH, dtWordBreak|dtEditCtl)
	y += bodyH + w.px(8)
	c.text(consentFine, w.fontOf(12, regular), p.muted, k.x, y, k.w, fineH, dtWordBreak)
}

// ---- buttons ----

// drawItem is DRAWITEMSTRUCT.
type drawItem struct {
	ctlType, ctlID, itemID, itemAction, itemState uint32
	hwndItem, hdc                                 uintptr
	item                                          platform.Rect
	itemData                                      uintptr
}

// drawButton draws one of the window's buttons in its look: a body with room
// round it for the focus ring, which shows while it has the keyboard; a link
// is its words alone. Disabled is the body at 45%, held down 70%, under the
// pointer 85%.
func (w *chatWindow) drawButton(lparam uintptr) {
	item := (*drawItem)(unsafe.Pointer(lparam))
	b := w.buttonOf(item.hwndItem)
	if b == nil {
		return
	}
	p := &w.pal
	width, height := int(item.item.Right-item.item.Left), int(item.item.Bottom-item.item.Top)
	c := newCanvas(item.hdc, width, height)
	if c == nil {
		return
	}
	defer c.free()
	on := b.on(p)
	c.fill(0, 0, width, height, on)
	strength := 1.0
	switch {
	case item.itemState&odsDisabled != 0:
		strength = 0.45
	case item.itemState&odsSelected != 0:
		strength = 0.7
	case w.hover == b.hwnd:
		strength = 0.85
	}
	font := w.fontOf(13, semibold)
	if b.look == lookLink {
		c.text(b.label, w.fontOf(12, semibold), mix(p.accent, on, strength), 0, 0, width, height, dtCenter|dtVCenter|dtSingleLine)
		c.show(item.hdc, int(item.item.Left), int(item.item.Top))
		return
	}
	ring := 0.0
	if b.look != lookSend {
		ring = w.pxf(4)
	}
	x, y, bw, bh := ring, ring, float64(width)-2*ring, float64(height)-2*ring
	radius := even(w.pxf(6))
	body, edge, ink := p.surface, p.line, p.ink
	switch b.look {
	case lookPrimary:
		body, edge, ink = p.accent, p.accent, p.accentInk
	case lookDanger:
		body, edge, ink = p.no, p.no, p.raised
	case lookSend:
		body, edge, ink = p.accent, p.accent, p.accentInk
		radius = even(bh / 2)
	}
	body, edge, ink = mix(body, on, strength), mix(edge, on, strength), mix(ink, mix(body, on, strength), strength)
	c.framed(x, y, bw, bh, radius, body, edge, 1)
	if item.itemState&odsFocus != 0 && b.look != lookSend {
		c.ring(0, 0, float64(width), float64(height), even(w.pxf(8)), w.pxf(2), p.accent)
	}
	c.text(b.label, font, ink, int(x), int(y), int(bw), int(bh), dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
	c.show(item.hdc, int(item.item.Left), int(item.item.Top))
}

// hoverable notes the pointer coming onto a button and leaving it, which a
// button drawn by its owner is not told on its own, by standing in front of
// its window procedure.
var (
	hoverOnce  sync.Once
	hoverProc  uintptr
	hoverOrig  = map[uintptr]uintptr{}
	hoverMutex sync.Mutex
)

func hoverable(hwnd uintptr) {
	hoverOnce.Do(func() { hoverProc = windows.NewCallback(hoverWndProc) })
	old, _, _ := procSetWindowLongPtr.Call(hwnd, ^uintptr(3), hoverProc) // GWLP_WNDPROC, -4
	hoverMutex.Lock()
	hoverOrig[hwnd] = old
	hoverMutex.Unlock()
}

func hoverWndProc(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	w := TheChatWindow
	switch message {
	case wmMouseMove:
		if w.hover != hwnd {
			w.hover = hwnd
			track := struct {
				size, flags uint32
				hwnd        uintptr
				hover       uint32
			}{flags: 2, hwnd: hwnd} // TME_LEAVE
			track.size = uint32(unsafe.Sizeof(track))
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&track)))
			procInvalidateRect.Call(hwnd, 0, 0)
		}
	case wmMouseLeave:
		if w.hover == hwnd {
			w.hover = 0
		}
		procInvalidateRect.Call(hwnd, 0, 0)
	}
	hoverMutex.Lock()
	old := hoverOrig[hwnd]
	hoverMutex.Unlock()
	answer, _, _ := procCallWindowProc.Call(old, hwnd, uintptr(message), wparam, lparam)
	return answer
}

// ---- the people list and the sheet ----

func (w *chatWindow) togglePeople() {
	w.popUp = !w.popUp
	w.layout()
	if w.popUp {
		procSetWindowPos.Call(w.pop, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActive)
	}
	procInvalidateRect.Call(w.pop, 0, 0)
}

func (w *chatWindow) popProc(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	switch message {
	case wmPaint:
		w.paintWith(hwnd, w.paintPeople)
		return 0
	case wmEraseBkgnd:
		return 1
	}
	answer, _, _ := procDefWindowProc.Call(hwnd, uintptr(message), wparam, lparam)
	return answer
}

// paintPeople is everybody connected, one row each.
func (w *chatWindow) paintPeople(c *canvas) {
	p := &w.pal
	c.fill(0, 0, c.w, c.h, p.surface)
	c.framed(0, 0, float64(c.w), float64(c.h), even(w.pxf(10)), p.raised, p.line, 1)
	_, people, _, _ := w.chat.now()
	y := w.px(8)
	nameFont, underFont := w.fontOf(14, semibold), w.fontOf(12, regular)
	_, nameH := w.textSize("Ag", nameFont)
	_, underH := w.textSize("Ag", underFont)
	for i, person := range people {
		if y+w.px(42) > c.h {
			break
		}
		x := w.px(12)
		bg, fg := p.faces[i%4].bg, p.faces[i%4].fg
		switch {
		case person.Person && person.Agent:
			w.face(c, float64(x), float64(y)+w.pxf(5), 28, agentFace, p.attnSoft, p.attn, false)
			w.face(c, float64(x)+w.pxf(13), float64(y)+w.pxf(2), 34, initials(person.Name), bg, fg, true)
			x += w.px(47)
		case person.Agent:
			w.face(c, float64(x), float64(y)+w.pxf(5), 32, agentFace, p.attnSoft, p.attn, false)
			x += w.px(32)
		default:
			w.face(c, float64(x), float64(y)+w.pxf(5), 32, initials(person.Name), bg, fg, false)
			x += w.px(32)
		}
		x += w.px(10)
		top := y + (w.px(42)-nameH-underH)/2
		c.text(presentName(person), nameFont, p.ink, x, top, c.w-x-w.px(12), nameH, dtSingleLine|dtEndEllipsis)
		dot := w.pxf(7)
		c.circle(float64(x), float64(top+nameH)+(float64(underH)-dot)/2+w.pxf(1), dot, p.ok)
		c.text(connectedLine, underFont, p.ok, x+w.px(13), top+nameH, c.w-x-w.px(25), underH, dtSingleLine)
		y += w.px(42)
	}
}

func (w *chatWindow) closeSheet() {
	w.sheetUp = false
	w.layout()
	w.focus()
}

// layoutSheet puts the sheet's buttons along its foot.
func (w *chatWindow) layoutSheet() {
	width, height := w.client(w.hwnd)
	ring := w.px(4)
	inner := width - w.px(32)
	half := (inner - w.px(8)) / 2
	y := height - w.px(16) - w.px(32)
	procMoveWindow.Call(w.buttons[idChatKeep].hwnd, uintptr(w.px(16)-ring), uintptr(y-ring), uintptr(half+2*ring), uintptr(w.px(32)+2*ring), 1)
	procMoveWindow.Call(w.buttons[idChatEnd].hwnd, uintptr(w.px(16)+half+w.px(8)-ring), uintptr(y-ring), uintptr(half+2*ring), uintptr(w.px(32)+2*ring), 1)
}

func (w *chatWindow) sheetProc(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	switch message {
	case wmPaint:
		w.paintWith(hwnd, w.paintSheet)
		return 0
	case wmEraseBkgnd:
		return 1
	case wmDrawItem:
		w.drawButton(lparam)
		return 1
	case wmCommand:
		if lparam != 0 && wparam>>16 == 0 {
			w.clicked(wparam & 0xffff)
		}
		return 0
	}
	answer, _, _ := procDefWindowProc.Call(hwnd, uintptr(message), wparam, lparam)
	return answer
}

// paintSheet is the window as it is, dimmed, with "End the session?" rising
// from its foot over it.
func (w *chatWindow) paintSheet(c *canvas) {
	p := &w.pal
	// The controls under the sheet are put away while it is up, so what they
	// show is drawn here instead.
	w.paintMain(c)
	if l := w.at.list; l.w > 0 && l.h > 0 {
		if list := newCanvas(c.dc, l.w, l.h); list != nil {
			w.paintList(list, l.w, l.h)
			procGdiFlush.Call()
			procBitBlt.Call(c.dc, uintptr(l.x), uintptr(l.y), uintptr(l.w), uintptr(l.h), list.dc, 0, 0, 0x00CC0020)
			list.free()
		}
	}
	f := w.at.field
	if text := windowText(w.say); text != "" {
		_, lineH := w.textSize("Ag", w.fontOf(14, regular))
		c.text(text, w.fontOf(14, regular), p.ink, f.x+w.px(14), f.y+(f.h-lineH)/2, f.w-w.px(28), lineH, dtSingleLine|dtEndEllipsis)
	}
	if b := w.at.cmd; w.ask != nil && b.h > 0 {
		c.text(w.ask.q.Command, w.monoOf(13, regular), p.ink, b.x+w.px(10), b.y+w.px(8), b.w-w.px(20), b.h-w.px(16), dtWordBreak|dtEditCtl)
	}
	procGdiFlush.Call()
	for i, px := range c.pix {
		c.pix[i] = uint32(mix(p.dim, color(px&0xffffff), 0.4))
	}
	height := w.px(16) + w.px(20) + w.px(12) + w.px(32) + w.px(16)
	top := c.h - height
	c.round(0, float64(top), float64(c.w), float64(height)+w.pxf(14), corners{w.pxf(14), w.pxf(14), 0, 0}, p.raised)
	c.text(endTitle, w.fontOf(15, semibold), p.ink, w.px(16), top+w.px(16), c.w-w.px(32), w.px(20), dtSingleLine|dtVCenter)
}

func windowText(hwnd uintptr) string {
	var buf [chat.MaxText + 1]uint16
	length, _, _ := procGetWindowText.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:length])
}

// ---- the conversation ----

// row is one line of the conversation laid out: where it sits in the whole
// of it, how tall it is, and the box its words go in.
type row struct {
	line   chatLine
	y, h   int
	bubble box
	words  box
	nameH  int
	timeH  int
}

// relist lays the conversation out again when its lines or the list's width
// have changed, and keeps it at the newest line when it was there.
func (w *chatWindow) relist() {
	lines, _, _, version := w.chat.now()
	width, height := w.at.list.w, w.at.list.h
	if w.list != 0 {
		width, height = w.client(w.list)
	}
	key := [3]int{version, width, w.dpi}
	if key != w.rowsFor {
		w.rowsFor = key
		w.rows, w.content = w.layoutRows(lines, width)
	}
	if w.pinned {
		w.scroll = max(w.content-height, 0)
	}
	w.scroll = min(max(w.scroll, 0), max(w.content-height, 0))
	info := scrollInfo{mask: 0x1 | 0x2 | 0x4, max: int32(max(w.content-1, 0)), page: uint32(max(height, 0)), pos: int32(w.scroll)}
	info.size = uint32(unsafe.Sizeof(info))
	procSetScrollInfo.Call(w.list, 1, uintptr(unsafe.Pointer(&info)), 1)
	procInvalidateRect.Call(w.list, 0, 0)
}

// scrollInfo is SCROLLINFO.
type scrollInfo struct {
	size, mask uint32
	min, max   int32
	page       uint32
	pos, track int32
}

// layoutRows lays every line out for a list this wide, and answers how tall
// all of them are. Their lines on the left, at most 82% of the width and 290
// across; the person's own on the right; ViewScale's centred.
func (w *chatWindow) layoutRows(lines []chatLine, width int) ([]row, int) {
	dc := w.measureDC()
	defer w.release()
	inner := width - w.px(32)
	most := min(w.px(290), inner*82/100)
	y := w.px(12)
	rows := make([]row, 0, len(lines))
	_, timeH := measure(dc, "9", w.fontOf(11, regular), inner, false)
	_, nameH := measure(dc, "Ag", w.fontOf(12, semibold), inner, false)
	for _, l := range lines {
		r := row{line: l, y: y, timeH: timeH}
		switch l.kind {
		case lineDay, lineSystem:
			text := l.text
			if l.kind == lineSystem {
				text += "  " + clock(l.at)
			}
			tw, th := measure(dc, text, w.fontOf(12, regular), inner*94/100, true)
			r.words = box{w.px(16) + (inner-tw)/2, w.px(4), tw, th}
			r.h = th + w.px(8)
		case lineOutcome:
			_, th := measure(dc, "Ag", w.fontOf(12, regular), inner, false)
			r.bubble = box{w.px(16), w.px(4), inner, th + w.px(12)}
			r.h = r.bubble.h + w.px(8)
		case lineTheirs, lineMine:
			tw, th := measure(dc, l.text, w.fontOf(14, regular), most-w.px(24), true)
			bw, bh := tw+w.px(24), th+w.px(16)
			top := w.px(4)
			if l.kind == lineTheirs {
				r.nameH = nameH
				top += nameH + w.px(2)
				r.bubble = box{w.px(16), top, bw, bh}
			} else {
				r.bubble = box{w.px(16) + inner - bw, top, bw, bh}
			}
			r.words = box{r.bubble.x + w.px(12), r.bubble.y + w.px(8), tw, th}
			r.h = top + bh + w.px(2) + timeH + w.px(4)
		}
		rows = append(rows, r)
		y += r.h
	}
	return rows, y + w.px(12)
}

func (w *chatWindow) listProc(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	switch message {
	case wmPaint:
		var ps paintStruct
		dc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		width, height := w.client(hwnd)
		if c := newCanvas(dc, width, height); c != nil {
			w.paintList(c, width, height)
			c.show(dc, 0, 0)
			c.free()
		}
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmEraseBkgnd:
		return 1
	case wmSize:
		w.relist()
		return 0
	case wmVScroll:
		_, height := w.client(hwnd)
		step := w.px(48)
		switch wparam & 0xffff {
		case 0: // SB_LINEUP
			w.scrollBy(-step)
		case 1: // SB_LINEDOWN
			w.scrollBy(step)
		case 2: // SB_PAGEUP
			w.scrollBy(-height)
		case 3: // SB_PAGEDOWN
			w.scrollBy(height)
		case 4, 5: // SB_THUMBPOSITION, SB_THUMBTRACK
			info := scrollInfo{mask: 0x10}
			info.size = uint32(unsafe.Sizeof(info))
			procGetScrollInfo.Call(hwnd, 1, uintptr(unsafe.Pointer(&info)))
			w.scrollBy(int(info.track) - w.scroll)
		case 6: // SB_TOP
			w.scrollBy(-w.content)
		case 7: // SB_BOTTOM
			w.scrollBy(w.content)
		}
		return 0
	case wmMouseWheel:
		w.scrollBy(-int(int16(wparam>>16)) * w.px(48) / 120)
		return 0
	case wmLButtonDown:
		procSetFocus.Call(hwnd)
		return 0
	case wmContextMenu:
		m := newMenu()
		m.item(1, "Copy", false, true)
		chosen := m.popupAtCursor(w.hwnd)
		m.destroy()
		if chosen == 1 {
			w.copyAll()
		}
		return 0
	}
	answer, _, _ := procDefWindowProc.Call(hwnd, uintptr(message), wparam, lparam)
	return answer
}

// scrollBy moves the conversation, and keeps it at the newest line from then
// on when that is where it stopped.
func (w *chatWindow) scrollBy(dy int) {
	_, height := w.client(w.list)
	most := max(w.content-height, 0)
	w.scroll = min(max(w.scroll+dy, 0), most)
	w.pinned = w.scroll >= most
	info := scrollInfo{mask: 0x4, pos: int32(w.scroll)}
	info.size = uint32(unsafe.Sizeof(info))
	procSetScrollInfo.Call(w.list, 1, uintptr(unsafe.Pointer(&info)), 1)
	procInvalidateRect.Call(w.list, 0, 0)
}

// paintList draws the conversation into c, which is the list's size: the
// newest lines at the foot, as a chat does, and "No messages." when there are
// none.
func (w *chatWindow) paintList(c *canvas, width, height int) {
	ox, oy := 0, 0
	p := &w.pal
	c.fill(ox, oy, width, height, p.surface)
	if len(w.rows) == 0 {
		c.text(noMessages, w.fontOf(13, regular), p.muted, ox, oy, width, height, dtCenter|dtVCenter|dtSingleLine)
		return
	}
	// Short of the list's height, the lines sit at its foot.
	shift := max(height-w.content, 0)
	for _, r := range w.rows {
		top := oy + shift + r.y - w.scroll
		if top+r.h < oy || top > oy+height {
			continue
		}
		w.paintRow(c, r, ox, top, width)
	}
}

func (w *chatWindow) paintRow(c *canvas, r row, ox, top, width int) {
	p := &w.pal
	l := r.line
	switch l.kind {
	case lineDay, lineSystem:
		text := l.text
		if l.kind == lineSystem {
			text += "  " + clock(l.at)
		}
		c.text(text, w.fontOf(12, regular), p.muted, ox+r.words.x, top+r.words.y, r.words.w, r.words.h, dtCenter|dtWordBreak|dtEditCtl)
	case lineOutcome:
		b := r.bubble
		x, y := float64(ox+b.x), float64(top+b.y)
		c.framed(x, y, float64(b.w), float64(b.h), even(w.pxf(8)), p.raised, p.line, 1)
		mark, markColor := "✓", p.ok
		if !l.ok {
			mark, markColor = "✕", p.no
		}
		at := ox + b.x + w.px(10)
		lineY, lineH := top+b.y+w.px(6), b.h-w.px(12)
		markW, _ := w.textSize(mark, w.fontOf(12, bold))
		c.text(mark, w.fontOf(12, bold), markColor, at, lineY, markW, lineH, dtSingleLine|dtVCenter)
		at += markW + w.px(6)
		labelW, _ := w.textSize(l.text, w.fontOf(12, regular))
		c.text(l.text, w.fontOf(12, regular), p.ink, at, lineY, labelW, lineH, dtSingleLine|dtVCenter)
		at += labelW + w.px(4)
		when := clock(l.at)
		whenW, _ := w.textSize(when, w.fontOf(11, regular))
		end := ox + b.x + b.w - w.px(10)
		c.text(when, w.fontOf(11, regular), p.muted, end-whenW, lineY, whenW, lineH, dtSingleLine|dtVCenter)
		c.text(audit.OneLine(l.command, 300), w.monoOf(12, regular), p.ink, at, lineY, max(end-whenW-w.px(8)-at, 0), lineH, dtSingleLine|dtVCenter|dtEndEllipsis)
	case lineTheirs, lineMine:
		b := r.bubble
		x, y := float64(ox+b.x), float64(top+b.y)
		if l.kind == lineTheirs {
			nameColor := p.muted
			if l.agent {
				nameColor = p.attn
			}
			c.text(l.who, w.fontOf(12, semibold), nameColor, ox+b.x+w.px(4), top+w.px(4), w.px(290), r.nameH, dtSingleLine|dtEndEllipsis)
			c.framed(x, y, float64(b.w), float64(b.h), corners{w.pxf(4), w.pxf(14), w.pxf(14), w.pxf(14)}, p.raised, p.line, 1)
			c.text(l.text, w.fontOf(14, regular), p.ink, ox+r.words.x, top+r.words.y, r.words.w+w.px(2), r.words.h, dtWordBreak|dtEditCtl)
			c.text(clock(l.at), w.fontOf(11, regular), p.muted, ox+b.x+w.px(4), top+b.bottom()+w.px(2), w.px(120), r.timeH, dtSingleLine)
		} else {
			c.round(x, y, float64(b.w), float64(b.h), corners{w.pxf(14), w.pxf(4), w.pxf(14), w.pxf(14)}, p.accent)
			c.text(l.text, w.fontOf(14, regular), p.accentInk, ox+r.words.x, top+r.words.y, r.words.w+w.px(2), r.words.h, dtWordBreak|dtEditCtl)
			c.text(clock(l.at), w.fontOf(11, regular), p.muted, ox+b.x+b.w-w.px(124), top+b.bottom()+w.px(2), w.px(120), r.timeH, dtSingleLine|dtRight)
		}
	}
}

// ---- where the window comes from ----

// StartChatWindow is for a Device running in somebody's own session, where the
// window and the socket are the same process.
func StartChatWindow(ctx context.Context) {
	if !desktopSession() || theUI.role.Child() {
		return
	}
	ChatDraws = true
	go WatchChat(ctx)
	// It is a temporary session's one window, so it is up from the start.
	if temporarySession() {
		go TheChatWindow.show()
	}
}

// repaint redraws the window, for a state that changed.
func (w *chatWindow) repaint() { w.post(wmRefresh) }
