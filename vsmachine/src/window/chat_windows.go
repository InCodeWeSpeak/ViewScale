package window

import (
	"context"
	_ "embed"
	"encoding/binary"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/helper"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"golang.org/x/sys/windows"
)

// ---- the window ---- Windows' own controls and nothing drawn by hand, in
// the light colours of palette.go: the title says the state, a button at the
// top right lists who is connected, a group box asks a question while one
// waits and goes once it is answered, the conversation is a read-only text
// box, and the message box and Send are at the foot. A temporary session asks
// for consent in the same window first.

//go:embed viewscale.ico
var iconFile []byte

var (
	procGetClientRect       = user32.NewProc("GetClientRect")
	procKillTimer           = user32.NewProc("KillTimer")
	procIsDialogMessage     = user32.NewProc("IsDialogMessageW")
	procMonitorFromWindow   = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfo      = user32.NewProc("GetMonitorInfoW")
	procEnableWindow        = user32.NewProc("EnableWindow")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procSetForeground       = user32.NewProc("SetForegroundWindow")
	procFlashWindowEx       = user32.NewProc("FlashWindowEx")
	procCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	procAppendMenu          = user32.NewProc("AppendMenuW")
	procDestroyMenu         = user32.NewProc("DestroyMenu")
	procTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	procClientToScreen      = user32.NewProc("ClientToScreen")
	procCreateIconFromRes   = user32.NewProc("CreateIconFromResourceEx")
	procSetThreadDpiContext = user32.NewProc("SetThreadDpiAwarenessContext")
	procGetDpiForWindow     = user32.NewProc("GetDpiForWindow")
	procGetTextExtent       = gdi32.NewProc("GetTextExtentPoint32W")
	procFillRect            = user32.NewProc("FillRect")
	procInitCommonControls  = windows.NewLazySystemDLL("comctl32.dll").NewProc("InitCommonControlsEx")
)

const (
	idSay     = 20
	idSend    = 21
	idList    = 22
	idCommand = 25
	idAnswer  = 28 // and the two after it, one for each answer offered
	idPeople  = 31
	idStop    = 32
	idQuit    = 33
	idConsent = 34
	idGroup   = 35
	idAsking  = 36
	idBar     = 37
	idLeft    = 38
	idAllowed = 39
	idTitle   = 40
	idBody    = 41
	idFine    = 42

	wsOverlappedWindow = 0x00CF0000
	wsClipChildren     = 0x02000000
	wsBorder           = 0x00800000
	wsExClientEdge     = 0x00000200
	bsDefPushButton    = 0x0001
	bsGroupBox         = 0x0007
	ssNoPrefix         = 0x0080
	ssRight            = 0x0002
	esMultiline        = 0x0004
	esAutoVScroll      = 0x0040
	esAutoHScroll      = 0x0080
	esNoHideSel        = 0x0100
	esReadOnly         = 0x0800

	wmSize           = 0x0005
	wmEraseBkgnd     = 0x0014
	wmSetText        = 0x000C
	wmGetMinMaxInfo  = 0x0024
	wmKeyDown        = 0x0100
	wmCtlColorEdit   = 0x0133
	wmCtlColorBtn    = 0x0135
	wmCtlColorStatic = 0x0138
	wmDPIChanged     = 0x02E0
	emSetSel         = 0x00B1
	emScrollCaret    = 0x00B7
	emSetCueBanner   = 0x1501
	bmClick          = 0x00F5
	pbmSetRange32    = 0x0406
	pbmSetPos        = 0x0402
	pbmSetState      = 0x0410
	vkReturn         = 0x0D

	// WM_APP+3: the question line changed.
	wmBar = 0x8000 + 3
	// The countdown, five times a second so its bar drains smoothly.
	barTimer = 2
	barTick  = 200
)

// hwndNoTopmost is (HWND)-2.
const hwndNoTopmost = ^uintptr(1)

func (c color) colorref() uintptr { return rgb(uint32(c>>16&0xff), uint32(c>>8&0xff), uint32(c&0xff)) }

// box is a rectangle as the window lays one out.
type box struct{ x, y, w, h int }

type chatWindow struct {
	mu   sync.Mutex
	hwnd uintptr
	chat conversation
	// ready is closed once the window exists.
	ready chan struct{}
	once  sync.Once

	// consenting is the window asking for consent, set before it is first
	// built; consentSaid is the answer.
	consenting  bool
	consentSaid chan bool

	// Only the window's thread touches the rest.
	controls          map[uintptr]uintptr
	ask               *BarAsk
	deadline          time.Time
	behind            int
	dpi               int
	font, bold, mono  uintptr
	title             uintptr
	brushSurface      uintptr
	brushWhite        uintptr
	topmost           bool
	shownVersion      int
	shownTitle        string
	shownPeopleButton string
}

// ChatDraws is whether this copy of the program has a desktop to put a window
// on.
var ChatDraws bool

var TheChatWindow = &chatWindow{ready: make(chan struct{}), shownVersion: -1}

// ---- from other goroutines ----

// took is one answer from the service.
func (w *chatWindow) took(reply helper.ChatReply) {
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
	// changing redraws a window that is up and builds none.
	if n.spoken || opened {
		w.surface()
	}
	w.post(wmRefresh)
}

// questioned is the question line changing. A question coming to the front
// puts the window up in front of whatever somebody is working in and asks for
// the keyboard.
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

// repaint redraws the window, for a state that changed.
func (w *chatWindow) repaint() { w.post(wmRefresh) }

// surface puts the window up in front of whatever somebody is working in,
// building it the first time, without taking the keyboard: a line arriving
// must not send keys typed somewhere else into the message box.
// SW_SHOWNOACTIVATE also restores a minimised window. Made topmost and at once
// not, it lands on top of the ordinary windows and stays one of them. Its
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
	info := struct {
		size         uint32
		hwnd         uintptr
		flags, count uint32
		timeout      uint32
	}{hwnd: w.hwnd, flags: 0x3 | 0xC} // FLASHW_ALL | FLASHW_TIMERNOFG
	info.size = uint32(unsafe.Sizeof(info))
	procFlashWindowEx.Call(uintptr(unsafe.Pointer(&info)))
}

// show is a temporary session's window up from the start, with the keyboard.
func (w *chatWindow) show() {
	w.surface()
	if w.hwnd == 0 {
		return
	}
	go procSetForeground.Call(w.hwnd)
	w.post(wmRefresh)
	go func() {
		if reply, ok := chatAsk(helper.AskChatPoll, struct{}{}); ok {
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

// run owns the window for as long as there is one, on the desktop this copy
// was started on: a thread with a window on it cannot move to another desktop,
// so signing in or out starts a new copy instead.
func (w *chatWindow) run() {
	// A window belongs to the thread that made it, so this one keeps its own.
	runtime.LockOSThread()
	// Per-monitor DPI awareness, v2, for this thread alone: the window draws at
	// the screen's own scale rather than stretched and blurred.
	if procSetThreadDpiContext.Find() == nil {
		procSetThreadDpiContext.Call(^uintptr(3)) // (HANDLE)-4
	}
	controls := struct{ size, classes uint32 }{8, 0x20} // ICC_PROGRESS_CLASS
	procInitCommonControls.Call(uintptr(unsafe.Pointer(&controls)))
	registerClass("ViewScaleChat", w.wndProc, true, true)
	w.build()
	close(w.ready)
	w.pump()
}

// pump is the message loop: Enter in the message box sends, Ctrl+A selects
// all of a text box, and Tab moves between the controls as in a dialog.
func (w *chatWindow) pump() {
	pump(func(msg *winMsg) (bool, bool) {
		if msg.message == wmKeyDown {
			switch {
			case msg.wparam == 'A' && ctrlDown() && (msg.hwnd == w.controls[idSay] || msg.hwnd == w.controls[idList] || msg.hwnd == w.controls[idCommand]):
				procSendMessage.Call(msg.hwnd, emSetSel, 0, ^uintptr(0))
				return true, false
			case msg.wparam == vkReturn && msg.hwnd == w.controls[idSay]:
				w.send()
				return true, false
			}
		}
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

// px is a length at 100% at the window's scale now.
func (w *chatWindow) px(v int) int { return v * w.dpi / 96 }

// build makes the window, hidden: it is shown when there is something in it
// for somebody to see.
func (w *chatWindow) build() {
	w.hwnd, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(utf16("ViewScaleChat"))),
		uintptr(unsafe.Pointer(utf16("ViewScale"))), wsOverlappedWindow|wsClipChildren,
		0x80000000, 0x80000000, 400, 560, 0, 0, 0, 0) // CW_USEDEFAULT
	if w.hwnd == 0 {
		return
	}
	w.dpi = dpiOf(w.hwnd)
	w.brushSurface, _, _ = procCreateBrush.Call(lightPalette.surface.colorref())
	w.brushWhite, _, _ = procCreateBrush.Call(lightPalette.raised.colorref())

	w.controls = map[uintptr]uintptr{}
	add := func(id uintptr, class, text string, style uintptr, ex uintptr) {
		w.controls[id], _, _ = procCreateWindowEx.Call(ex, uintptr(unsafe.Pointer(utf16(class))),
			uintptr(unsafe.Pointer(utf16(text))), wsChild|style, 0, 0, 0, 0, w.hwnd, id, 0, 0)
	}
	add(idPeople, "BUTTON", "", wsTabStop, 0)
	add(idGroup, "BUTTON", "", bsGroupBox, 0)
	add(idAsking, "STATIC", "", ssNoPrefix, 0)
	add(idCommand, "EDIT", "", wsTabStop|wsVScroll|esMultiline|esReadOnly|esAutoVScroll|esNoHideSel, wsExClientEdge)
	add(idBar, "msctls_progress32", "", 0, 0)
	add(idLeft, "STATIC", "", ssRight, 0)
	for i := uintptr(0); i < 3; i++ {
		add(idAnswer+i, "BUTTON", "", wsTabStop, 0)
	}
	add(idList, "EDIT", "", wsTabStop|wsVScroll|esMultiline|esReadOnly|esAutoVScroll|esNoHideSel, wsExClientEdge)
	add(idAllowed, "STATIC", allowedBarLine, ssNoPrefix, 0)
	add(idStop, "BUTTON", stopAllowing, wsTabStop, 0)
	add(idSay, "EDIT", "", wsTabStop|esAutoHScroll, wsExClientEdge)
	add(idSend, "BUTTON", "Send", wsTabStop, 0)
	add(idTitle, "STATIC", consentTitle, ssNoPrefix, 0)
	add(idBody, "STATIC", consentBody(), ssNoPrefix, 0)
	add(idFine, "STATIC", consentFine, ssNoPrefix, 0)
	add(idQuit, "BUTTON", "Quit", wsTabStop, 0)
	add(idConsent, "BUTTON", "Allow", wsTabStop|bsDefPushButton, 0)
	procSendMessage.Call(w.controls[idSay], emSetCueBanner, 1, uintptr(unsafe.Pointer(utf16(messageHint))))
	procSendMessage.Call(w.controls[idBar], pbmSetRange32, 0, 1000)

	w.place()
	w.refont()
	w.refresh()
	w.drawCard()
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
	if (w.consenting || temporarySession()) && len(store.InstalledDevices()) > 0 {
		x -= width + w.px(16)
	}
	x, y = max(x, int(info.work.Left)), max(y, int(info.work.Top))
	procSetWindowPos.Call(w.hwnd, 0, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0x0004|swpNoActive) // SWP_NOZORDER
}

// refont makes the window's three faces at its scale now and gives them to
// its controls: Segoe UI 9 point, its bold for the consent question, and
// Consolas for a command.
func (w *chatWindow) refont() {
	for _, f := range []uintptr{w.font, w.bold, w.mono, w.title} {
		if f != 0 {
			procDeleteObject.Call(f)
		}
	}
	w.font = newFont("Segoe UI", -int32(w.px(12)), 400)
	w.bold = newFont("Segoe UI", -int32(w.px(12)), 700)
	w.title = newFont("Segoe UI", -int32(w.px(16)), 600)
	w.mono = newFont("Consolas", -int32(w.px(12)), 400)
	for id, hwnd := range w.controls {
		font := w.font
		switch id {
		case idCommand:
			font = w.mono
		case idTitle:
			font = w.title
		}
		procSendMessage.Call(hwnd, wmSetFont, font, 1)
	}
}

func (w *chatWindow) client() (int, int) {
	var r platform.Rect
	procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r)))
	return int(r.Right - r.Left), int(r.Bottom - r.Top)
}

func (w *chatWindow) wndProc(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	switch message {
	case wmEraseBkgnd:
		var r platform.Rect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		procFillRect.Call(wparam, uintptr(unsafe.Pointer(&r)), w.brushSurface)
		return 1
	case wmSize:
		if w.controls != nil {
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
		return 0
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
	case wmActivate:
		// Coming forward puts the caret where somebody would type, or on Deny
		// while a question is up.
		if wparam&0xffff != 0 {
			w.focus()
		}
		return 0
	case wmCtlColorStatic, wmCtlColorBtn, wmCtlColorEdit:
		// The window's own colours: white text boxes, the rest on the surface.
		// A read-only text box asks as a static does.
		procSetTextColor.Call(wparam, lightPalette.ink.colorref())
		switch lparam {
		case w.controls[idAsking], w.controls[idLeft], w.controls[idFine]:
			procSetTextColor.Call(wparam, lightPalette.muted.colorref())
		case w.controls[idList], w.controls[idCommand], w.controls[idSay]:
			procSetBkColor.Call(wparam, lightPalette.raised.colorref())
			return w.brushWhite
		}
		procSetBkColor.Call(wparam, lightPalette.surface.colorref())
		return w.brushSurface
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
	switch {
	case id == idSend:
		w.send()
	case id >= idAnswer && id < idAnswer+3:
		if w.ask != nil {
			if said := CardAnswer(w.ask.q, int(id-idAnswer)); said != wire.ChoiceNone {
				theBar.Answer(w.ask, said)
			}
		}
	case id == idPeople:
		w.people()
	case id == idStop:
		go func() {
			if reply, ok := chatAsk(helper.AskChatStopAllowing, struct{}{}); ok {
				w.took(reply)
			}
		}()
	case id == idQuit:
		w.answerConsent(false)
	case id == idConsent:
		w.answerConsent(true)
	}
}

// people is the list of who is connected, as a menu under its button.
func (w *chatWindow) people() {
	_, people, _, _ := w.chat.now()
	if len(people) == 0 {
		return
	}
	menu, _, _ := procCreatePopupMenu.Call()
	defer procDestroyMenu.Call(menu)
	for _, p := range people {
		procAppendMenu.Call(menu, 0, 0, uintptr(unsafe.Pointer(utf16(presentName(p)))))
	}
	button := w.controls[idPeople]
	var r platform.Rect
	procGetClientRect.Call(button, uintptr(unsafe.Pointer(&r)))
	corner := struct{ x, y int32 }{r.Right, r.Bottom}
	procClientToScreen.Call(button, uintptr(unsafe.Pointer(&corner)))
	// TPM_RIGHTALIGN | TPM_RETURNCMD: under the button, its right edge on the
	// button's; the names are to read, so nothing is done with a choice.
	procTrackPopupMenu.Call(menu, 0x0008|0x0100, uintptr(corner.x), uintptr(corner.y), 0, w.hwnd, 0)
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
// session's one window ends the session, once that is confirmed, and goes
// with it. Any other window goes, and the conversation with it, until the next
// line or question brings it back; a question up is answered Deny.
func (w *chatWindow) closeBox() {
	switch {
	case w.consenting:
		w.answerConsent(false)
	case temporarySession():
		if !confirm(w.hwnd, endSessionAsk) {
			return
		}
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

// focus gives the keyboard to Allow while consent is asked, to Deny while a
// question is up, and to the message box otherwise.
func (w *chatWindow) focus() {
	switch {
	case w.consenting:
		procSetFocus.Call(w.controls[idConsent])
	case w.ask != nil:
		procSetFocus.Call(w.controls[idAnswer])
	default:
		procSetFocus.Call(w.controls[idSay])
	}
}

func (w *chatWindow) send() {
	say := w.controls[idSay]
	if say == 0 || !w.chat.anybody() {
		return
	}
	said := strings.TrimSpace(windowText(say, chat.MaxText))
	if said == "" {
		return
	}
	procSetWindowText.Call(say, uintptr(unsafe.Pointer(utf16(""))))
	// Off the window thread: the service is at the other end of a socket, and a
	// message loop that waits on one stops drawing.
	go func() {
		if reply, ok := chatAsk(helper.AskChatSay, helper.ChatSayAsk{Text: said}); ok {
			w.took(reply)
		}
	}()
}

func windowText(hwnd uintptr, most int) string {
	buf := make([]uint16, most+1)
	length, _, _ := procGetWindowText.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:length])
}

// refresh puts the state in the title, who is connected on its button, and
// the conversation in its box when it changed, scrolled to the newest line.
func (w *chatWindow) refresh() {
	lines, people, _, version := w.chat.now()
	title := windowTitle(connectedNow())
	if title != w.shownTitle {
		w.shownTitle = title
		procSetWindowText.Call(w.hwnd, uintptr(unsafe.Pointer(utf16(title))))
	}
	label := peopleLabel(people)
	if label != w.shownPeopleButton {
		w.shownPeopleButton = label
		procSetWindowText.Call(w.controls[idPeople], uintptr(unsafe.Pointer(utf16(label))))
	}
	procEnableWindow.Call(w.controls[idPeople], boolArg(len(people) > 0))
	procEnableWindow.Call(w.controls[idSend], boolArg(len(people) > 0))
	if version != w.shownVersion {
		w.shownVersion = version
		list := w.controls[idList]
		procSendMessage.Call(list, wmSetText, 0, uintptr(unsafe.Pointer(utf16(conversationText(lines, "\r\n")))))
		procSendMessage.Call(list, emSetSel, ^uintptr(0), ^uintptr(0))
		procSendMessage.Call(list, emScrollCaret, 0, 0)
	}
	w.layout()
}

func boolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// ---- the question ----

// drawCard shows the question first in line, or takes the group box down when
// there is none. While one is up the window stays in front of every other, so
// a question asked while somebody works in something else is seen, and Deny
// has the keyboard.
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
		procSetWindowText.Call(w.controls[idGroup], uintptr(unsafe.Pointer(utf16(cardTitle(a.q)))))
		labels := CardButtons(a.q)
		for i := uintptr(0); i < 3; i++ {
			if int(i) < len(labels) {
				procSetWindowText.Call(w.controls[idAnswer+i], uintptr(unsafe.Pointer(utf16(labels[i]))))
			}
		}
		if a.q.Kind == wire.KindCommands {
			// An edit box breaks lines only where it is given CR LF.
			text := strings.ReplaceAll(strings.ReplaceAll(a.q.Command, "\r\n", "\n"), "\n", "\r\n")
			procSendMessage.Call(w.controls[idCommand], wmSetText, 0, uintptr(unsafe.Pointer(utf16(text))))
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
	w.tick()
	if arrived {
		w.flash()
	}
	if front, _, _ := procGetForegroundWindow.Call(); front == w.hwnd || a == nil {
		w.focus()
	}
}

// asking is the line under the question's title: who asks for what, and how
// many more wait behind it.
func (w *chatWindow) asking() string {
	line := cardAsker(w.ask.q) + cardWants(w.ask.q)
	if w.behind > 0 {
		line += " " + waitingBehind(w.behind) + "."
	}
	return line
}

// tick moves the countdown: the bar drains, the time left counts down, and
// the bar turns red for the last ten seconds.
func (w *chatWindow) tick() {
	if w.ask == nil {
		return
	}
	bar := w.controls[idBar]
	procSendMessage.Call(bar, pbmSetPos, uintptr(left(w.ask, w.deadline)*1000), 0)
	state := uintptr(1) // PBST_NORMAL
	if time.Until(w.deadline) <= barLow {
		state = 2 // PBST_ERROR
	}
	procSendMessage.Call(bar, pbmSetState, state, 0)
	procSetWindowText.Call(w.controls[idLeft], uintptr(unsafe.Pointer(utf16(Remaining(w.deadline)))))
}

// ---- layout ----

// layout puts every control where it goes for the window's size and what it
// shows, and hides the rest.
func (w *chatWindow) layout() {
	if w.hwnd == 0 || w.dpi == 0 {
		return
	}
	width, height := w.client()
	place := map[uintptr]box{}
	pad, gap, row := w.px(10), w.px(6), w.px(25)
	inner := width - 2*pad

	if w.consenting {
		w.layoutConsent(width, height, place)
		w.arrange(place)
		return
	}
	_, _, allowed, _ := w.chat.now()

	y := pad
	pw := w.textWidth(w.shownPeopleButton, w.font) + w.px(24)
	place[idPeople] = box{width - pad - pw, y, pw, row}
	y += row + gap

	if w.ask != nil {
		y = w.layoutQuestion(y, inner, place) + gap
	}

	bottom := height - pad - row
	sendW := w.px(75)
	place[idSay] = box{pad, bottom, inner - sendW - gap, row}
	place[idSend] = box{width - pad - sendW, bottom, sendW, row}
	if allowed {
		bottom -= row + gap
		stopW := w.textWidth(stopAllowing, w.font) + w.px(24)
		place[idAllowed] = box{pad, bottom + w.px(4), inner - stopW - gap, row}
		place[idStop] = box{width - pad - stopW, bottom, stopW, row}
	}
	place[idList] = box{pad, y, inner, max(bottom-gap-y, 0)}
	w.arrange(place)
}

// layoutQuestion lays the group box out from y and answers where it ends:
// who asks, the command when it is one, the countdown, and the answers at the
// right.
func (w *chatWindow) layoutQuestion(y, inner int, place map[uintptr]box) int {
	pad, gap, row := w.px(10), w.px(6), w.px(25)
	x := 2 * pad
	textW := inner - 2*pad
	at := y + w.px(20)
	line := w.asking()
	procSetWindowText.Call(w.controls[idAsking], uintptr(unsafe.Pointer(utf16(line))))
	lineH := w.textHeight(line, w.font, textW)
	place[idAsking] = box{x, at, textW, lineH}
	at += lineH + gap
	if w.ask.q.Kind == wire.KindCommands {
		lines := min(max(strings.Count(w.ask.q.Command, "\n")+1, 1), 5)
		h := lines*w.textHeight("Ag", w.mono, textW) + w.px(8)
		place[idCommand] = box{x, at, textW, h}
		at += h + gap
	}
	leftW := w.px(36)
	place[idBar] = box{x, at + w.px(3), textW - leftW - gap, w.px(12)}
	place[idLeft] = box{x + textW - leftW, at, leftW, w.px(18)}
	at += w.px(18) + gap
	right := x + textW
	labels := CardButtons(w.ask.q)
	for i := len(labels) - 1; i >= 0 && i < 3; i-- {
		bw := max(w.px(75), w.textWidth(labels[i], w.font)+w.px(24))
		right -= bw
		place[idAnswer+uintptr(i)] = box{right, at, bw, row}
		right -= gap
	}
	at += row + pad
	place[idGroup] = box{pad, y, inner, at - y}
	return at
}

// layoutConsent is the consent question, what it allows and what ends it, and
// Quit and Allow at the right under them.
func (w *chatWindow) layoutConsent(width, height int, place map[uintptr]box) {
	pad, gap, row := w.px(16), w.px(8), w.px(25)
	inner := width - 2*pad
	y := pad
	for _, part := range []struct {
		id   uintptr
		text string
		font uintptr
	}{{idTitle, consentTitle, w.title}, {idBody, consentBody(), w.font}, {idFine, consentFine, w.font}} {
		h := w.textHeight(part.text, part.font, inner)
		place[part.id] = box{pad, y, inner, h}
		y += h + gap
	}
	bw := w.px(75)
	bottom := height - pad - row
	place[idConsent] = box{width - pad - bw, bottom, bw, row}
	place[idQuit] = box{width - pad - 2*bw - gap, bottom, bw, row}
}

// arrange moves every control to where layout put it, and hides the rest.
func (w *chatWindow) arrange(place map[uintptr]box) {
	for id, hwnd := range w.controls {
		b, shown := place[id]
		if !shown {
			procShowWindow.Call(hwnd, 0) // SW_HIDE
			continue
		}
		procMoveWindow.Call(hwnd, uintptr(b.x), uintptr(b.y), uintptr(b.w), uintptr(b.h), 1)
		procShowWindow.Call(hwnd, 8) // SW_SHOWNA
	}
}

// textWidth is one line of text's width in font.
func (w *chatWindow) textWidth(text string, font uintptr) int {
	dc, _, _ := platform.GetDC.Call(w.hwnd)
	defer platform.ReleaseDC.Call(w.hwnd, dc)
	old, _, _ := procSelectObject.Call(dc, font)
	defer procSelectObject.Call(dc, old)
	runes := windows.StringToUTF16(strings.ReplaceAll(text, "\x00", ""))
	size := struct{ cx, cy int32 }{}
	procGetTextExtent.Call(dc, uintptr(unsafe.Pointer(&runes[0])), uintptr(len(runes)-1), uintptr(unsafe.Pointer(&size)))
	return int(size.cx)
}

// textHeight is how tall text is in font, wrapped to width.
func (w *chatWindow) textHeight(text string, font uintptr, width int) int {
	dc, _, _ := platform.GetDC.Call(w.hwnd)
	defer platform.ReleaseDC.Call(w.hwnd, dc)
	old, _, _ := procSelectObject.Call(dc, font)
	defer procSelectObject.Call(dc, old)
	r := platform.Rect{Right: int32(width)}
	// DT_CALCRECT | DT_WORDBREAK | DT_NOPREFIX | DT_EDITCONTROL
	procDrawText.Call(dc, uintptr(unsafe.Pointer(utf16(text))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), 0x400|0x10|0x800|0x2000)
	return int(r.Bottom - r.Top)
}

// ---- the icon ----

// loadIcon takes the largest image up to max pixels out of the .ico and hands
// its bytes straight to Windows.
func loadIcon(max int) uintptr {
	if len(iconFile) < 6 {
		return 0
	}
	count := int(binary.LittleEndian.Uint16(iconFile[4:]))
	best, bestWidth := -1, 0
	for i := 0; i < count; i++ {
		at := 6 + i*16
		if at+16 > len(iconFile) {
			break
		}
		width := int(iconFile[at])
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
	size := binary.LittleEndian.Uint32(iconFile[best+8:])
	offset := binary.LittleEndian.Uint32(iconFile[best+12:])
	if int(offset+size) > len(iconFile) {
		return 0
	}
	icon, _, _ := procCreateIconFromRes.Call(uintptr(unsafe.Pointer(&iconFile[offset])),
		uintptr(size), 1, 0x00030000, 0, 0, 0)
	return icon
}

// dpiOf is the scale a window is drawn at, 96 at 100%.
func dpiOf(hwnd uintptr) int {
	if procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi != 0 {
			return int(dpi)
		}
	}
	return 96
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
