//go:build linux

package window

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/helper"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// ---- the window ---- The window chat_windows.go draws on Windows, drawn here
// with GTK 3 to the same design: the state in the title, who is connected on a
// button at the top right, a question in a frame, the conversation, the
// allowed-for-the-session row, and the message box with Send. GTK is loaded when the window is first made, not
// linked (gtk_linux.c), so a computer without it, or a session with no
// display, has no window, and the terminal, zenity and a desktop notification
// stand in for it as they did before there was one. Consent is the terminal's,
// where a session on Linux is started, and there is no Install: a Linux
// Device is installed with sudo vsmachine install.
//
// GTK is used from one thread, which runs its main loop for as long as the
// program does. Everything else asks that thread to look again (post), and it
// draws what it finds.

// What happens in the window, by the numbers gtk_linux.c knows it by.
const (
	gtkSend       = 1
	gtkAnswer     = 2 // and the two after it, one for each answer offered
	gtkPeopleMenu = 5
	gtkStop       = 6
	gtkSay        = 7
	gtkClosed     = 100
	gtkIdle       = 101
	gtkTick       = 102
)

// How the window comes forward at the next look: in front without the
// keyboard, for a line said, or in front with it, for a question.
const (
	frontNone int32 = iota
	frontQuiet
	frontKeyboard
)

type chatWindow struct {
	chat conversation
	// up is the window made: GTK loaded, and a display to draw it on.
	up atomic.Bool
	// session is a temporary session's window: up from the start, and closing
	// it asks whether to end the session.
	session bool
	// posted is a look asked of the window's thread and not taken yet; front
	// how far forward the window comes at it; beep the chime asked of GTK's
	// bell.
	posted atomic.Bool
	front  atomic.Int32
	urgent atomic.Bool
	beep   atomic.Bool
	// Only the window's thread touches the rest: the question shown, and what
	// was last drawn.
	ask     *BarAsk
	seen    int
	cardFor string
}

var TheChatWindow = &chatWindow{}

// Open makes the window on a thread of its own, and answers whether it could.
func (w *chatWindow) Open(session bool) bool {
	w.session = session
	made := make(chan bool, 1)
	go func() {
		runtime.LockOSThread()
		if !gtkOpen() {
			made <- false
			return
		}
		gtkBuild("ViewScale", windowStyle(), messageHint, allowedBarLine, stopAllowing)
		gtkIcon(markPNG())
		go dockEntry()
		w.up.Store(true)
		made <- true
		// A temporary session's one window, so it is up from the start.
		if session {
			w.raise(frontKeyboard)
		}
		w.draw()
		gtkRun()
	}()
	return <-made
}

// post asks the window's thread to look again, once however often it is
// asked before it does.
func (w *chatWindow) post() {
	if w.up.Load() && w.posted.CompareAndSwap(false, true) {
		gtkPost()
	}
}

// raise is the window to come forward at the next look, as far forward as
// anything asked.
func (w *chatWindow) raise(how int32) {
	for {
		was := w.front.Load()
		if was >= how || w.front.CompareAndSwap(was, how) {
			return
		}
	}
}

// took is one answer from the service. A line somebody said brings the window
// up in front without taking the keyboard, which may be busy elsewhere;
// ViewScale's own lines, and who is connected changing, go in without that.
func (w *chatWindow) took(reply helper.ChatReply) {
	n := w.chat.take(reply)
	if n.chime && w.up.Load() {
		chime()
	}
	if !n.changed {
		return
	}
	if n.spoken {
		w.raise(frontQuiet)
	}
	w.post()
}

// questioned is the question line changing. A question coming to the front
// brings the window up in front, asks for the keyboard and marks the window
// for attention.
func (w *chatWindow) questioned(arrived bool) {
	if arrived {
		w.raise(frontKeyboard)
		w.urgent.Store(true)
	}
	w.post()
}

// event is what happened in the window, on its thread.
func (w *chatWindow) event(what int) {
	switch what {
	case gtkIdle:
		w.draw()
	case gtkTick:
		theBar.Expire()
		w.countdown()
	case gtkSend:
		w.send()
	case gtkAnswer, gtkAnswer + 1, gtkAnswer + 2:
		if w.ask != nil {
			if said := CardAnswer(w.ask.q, what-gtkAnswer); said != wire.ChoiceNone {
				theBar.Answer(w.ask, said)
			}
		}
	case gtkPeopleMenu:
		_, people, _, _ := w.chat.now()
		names := make([]string, len(people))
		for i, p := range people {
			names[i] = presentName(p)
		}
		gtkMenu(names)
	case gtkStop:
		go func() {
			if reply, ok := chatAsk(helper.AskChatStopAllowing, struct{}{}); ok {
				w.took(reply)
			}
		}()
	case gtkClosed:
		w.close()
	}
}

// draw puts in the window what there is to show now.
func (w *chatWindow) draw() {
	w.posted.Store(false)
	lines, people, allowed, version := w.chat.now()
	gtkTitle(windowTitle(!w.session || theUI.connected.Load()))
	gtkPeople(peopleLabel(people), len(people) > 0)
	if version != w.seen {
		w.seen = version
		gtkChat(conversationText(lines, "\n"))
	}
	gtkAllowed(allowed)
	gtkSendable(len(people) > 0)
	w.drawCard()
	if w.beep.Swap(false) {
		gtkBeep()
	}
	urgent := w.urgent.Swap(false)
	switch w.front.Swap(frontNone) {
	case frontQuiet:
		gtkShow(false, urgent)
	case frontKeyboard:
		gtkShow(true, urgent)
		w.focus()
	}
}

// drawCard shows the question first in line, with Deny holding the keyboard,
// or takes it down when there is none.
func (w *chatWindow) drawCard() {
	a, deadline, behind := theBar.First()
	if a == nil {
		if w.ask != nil {
			w.ask, w.cardFor = nil, ""
			gtkQuestion(false, "", "", "", [3]string{})
			w.focus()
		}
		return
	}
	q := a.q
	key := fmt.Sprint(a.id, behind, q)
	arrived := a != w.ask
	w.ask = a
	if key != w.cardFor {
		w.cardFor = key
		line := cardAsker(q) + cardWants(q)
		if behind > 0 {
			line += " " + waitingBehind(behind) + "."
		}
		command := ""
		if q.Kind == wire.KindCommands {
			command = q.Command
		}
		var answers [3]string
		copy(answers[:], CardButtons(q))
		gtkQuestion(true, cardTitle(q), line, command, answers)
	}
	w.countdownTo(a, deadline)
	if arrived {
		w.focus()
	}
}

func (w *chatWindow) countdown() {
	if a, deadline, _ := theBar.First(); a != nil && a == w.ask {
		w.countdownTo(a, deadline)
	}
}

func (w *chatWindow) countdownTo(a *BarAsk, deadline time.Time) {
	gtkTimer(left(a, deadline), time.Until(deadline) <= barLow, Remaining(deadline))
}

// focus gives the keyboard to Deny while a question is up, and to the box
// somebody types in otherwise.
func (w *chatWindow) focus() {
	switch {
	case w.ask != nil:
		gtkFocus(gtkAnswer)
	default:
		gtkFocus(gtkSay)
	}
}

func (w *chatWindow) send() {
	said := strings.TrimSpace(gtkEntry())
	if said == "" || !w.chat.anybody() {
		return
	}
	gtkClearEntry()
	gtkPin()
	// Off the window's thread: the service is at the other end of a socket.
	go func() {
		if reply, ok := chatAsk(helper.AskChatSay, helper.ChatSayAsk{Text: said}); ok {
			w.took(reply)
		}
	}()
}

// close is the close box. A temporary session's one window ends the session,
// once that is confirmed, and goes with it. Any other goes, and the
// conversation with it, until the next line or question brings it back; a
// question up is answered Deny.
func (w *chatWindow) close() {
	if w.session {
		if !gtkConfirm(endSessionAsk) {
			return
		}
		theBar.Closed(w.ask)
		gtkHide()
		go endSession()
		return
	}
	theBar.Closed(w.ask)
	w.chat.clear()
	gtkHide()
	w.draw()
}

// gtkText is text GTK takes: valid UTF-8, with no NUL to cut it short.
func gtkText(text string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "�")
}

// StartChatWindow puts the window up where this process has one: the
// computer's service starts the copy for whoever is signed in on the seat, and
// a temporary session started from a terminal on a desktop draws its own, up
// from the start -- already up, in the copy a terminal handed the session to
// (detach_linux.go). Anywhere else the terminal and zenity ask, as before
// there was a window.
func StartChatWindow(ctx context.Context) {
	switch {
	case theUI.role.Outside():
		// The seat's copy draws the window, started by the service's children.
	case theUI.session && host.HasDisplay():
		if TheChatWindow.up.Load() || TheChatWindow.Open(true) {
			go WatchChat(ctx)
		}
	}
}
