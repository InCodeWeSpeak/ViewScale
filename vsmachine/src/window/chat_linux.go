//go:build linux

package window

import (
	"context"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"fmt"
	"html"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
)

// ---- the window ---- The window chat_windows.go draws on Windows, drawn here
// with GTK 3 to the same design: who is connected across the top, a question
// as a card under it, the conversation, the allowed-for-the-session bar, and the box
// to type in with Send. GTK is loaded when the window is first made, not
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
	gtkSend    = 1
	gtkDeny    = 2
	gtkAllow   = 3
	gtkSession = 4
	gtkPeople  = 5
	gtkStop    = 6
	gtkKeep    = 7
	gtkEnd     = 8
	gtkSay     = 9
	gtkClosed  = 100
	gtkIdle    = 101
	gtkTick    = 102
	gtkTheme   = 103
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
	// Only the window's thread touches the rest: the question the card shows,
	// what was last drawn, and what is open over the window.
	ask     *BarAsk
	seen    int
	drawn   string
	cardFor string
	popUp   bool
	sheetUp bool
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
		gtkBuild("ViewScale", windowStyle())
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
func (w *chatWindow) took(reply bridge.ChatReply) {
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
	case gtkTheme:
		w.cardFor, w.drawn = "", ""
		w.draw()
	case gtkSend:
		w.send()
	case gtkDeny:
		theBar.Answer(w.ask, wire.ChoiceDeny)
	case gtkAllow, gtkSession:
		// The card's second and third buttons give the answers the question
		// shown offers there.
		if w.ask != nil {
			if said := CardAnswer(w.ask.q, map[int]int{gtkAllow: 1, gtkSession: 2}[what]); said != wire.ChoiceNone {
				theBar.Answer(w.ask, said)
			}
		}
	case gtkPeople:
		w.popUp = !w.popUp
		w.drawn = ""
		w.draw()
	case gtkStop:
		go func() {
			if reply, ok := chatAsk(bridge.AskChatStopAllowing, struct{}{}); ok {
				w.took(reply)
			}
		}()
	case gtkKeep:
		w.sheetUp = false
		gtkSheet(false)
		w.focus()
	case gtkEnd:
		theBar.Closed(w.ask)
		w.sheetUp = false
		gtkSheet(false)
		go theUI.ctl.End()
	case gtkClosed:
		w.close()
	}
}

// draw puts in the window what there is to show now.
func (w *chatWindow) draw() {
	w.posted.Store(false)
	lines, people, allowed, version := w.chat.now()
	gtkTitle("ViewScale")
	w.drawStrip(people)
	if version != w.seen {
		w.seen = version
		gtkListClear()
		for _, l := range lines {
			switch l.kind {
			case lineTheirs:
				gtkListLine(gtkTheirs, l.who, l.agent, l.text, clock(l.at), false, "")
			case lineMine:
				gtkListLine(gtkMine, "", false, l.text, clock(l.at), false, "")
			case lineOutcome:
				gtkListLine(gtkOutcome, "", false, l.text, clock(l.at), l.ok, audit.OneLine(l.command, 300))
			case lineDay:
				gtkListLine(gtkDay, "", false, l.text, "", false, "")
			default:
				gtkListLine(gtkSystem, "", false, l.text+"  "+clock(l.at), "", false, "")
			}
		}
		gtkListDone(len(lines) == 0)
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

// drawStrip is who is connected: faces, the line beside them, Show or Hide
// past one, a temporary session's badge, and the list of everybody when it is
// open.
func (w *chatWindow) drawStrip(people []wire.PresentOn) {
	connecting := w.session && !theUI.connected.Load()
	key := fmt.Sprint(people, connecting, w.popUp, w.session)
	if key == w.drawn {
		return
	}
	w.drawn = key
	gtkFacesClear()
	var name, under, more, badge string
	connected := false
	switch {
	case connecting:
		gtkFace(facesStrip, 0, 0, 32, false, "—", "ghost")
		name = "Connecting…"
	case len(people) == 0:
		gtkFace(facesStrip, 0, 0, 32, false, "—", "ghost")
		name, under = stripName(people), html.EscapeString(nobodyLine(w.session))
	default:
		placeFaces(facesStrip, people)
		name, under, connected = stripName(people), connectedMarkup, true
	}
	if len(people) > 1 {
		more = "Show"
		if w.popUp {
			more = "Hide"
		}
	} else {
		w.popUp = false
	}
	if w.session {
		badge = temporaryBadge
	}
	gtkStrip(name, under, connected, more, badge)

	gtkPeopleClear()
	if w.popUp {
		for i, person := range people {
			gtkPeopleRow(presentName(person), connectedMarkup)
			switch {
			case person.Person && person.Agent:
				gtkFace(facesList, 0, 3, 28, false, agentFace, "agent")
				gtkFace(facesList, 13, 0, 34, true, initials(person.Name), faceClass(i))
			case person.Agent:
				gtkFace(facesList, 0, 1, 32, false, agentFace, "agent")
			default:
				gtkFace(facesList, 0, 1, 32, false, initials(person.Name), faceClass(i))
			}
		}
	}
	gtkPeopleShown(w.popUp)
}

// connectedMarkup is "Connected." with its dot.
var connectedMarkup = `<span size="smaller">●</span> ` + connectedLine

// placeFaces draws everybody's faces in the strip: one alone at 32, several
// stacked at 34 with a ring between them, at most four. A person with their
// agent is one entry, the agent's face tucked behind theirs on the left,
// closer than the stack.
func placeFaces(target int, people []wire.PresentOn) {
	if len(people) == 1 && !(people[0].Person && people[0].Agent) {
		letters, class := initials(people[0].Name), faceClass(0)
		if !people[0].Person {
			letters, class = agentFace, "agent"
		}
		gtkFace(target, 0, 1, 32, false, letters, class)
		return
	}
	x := 0
	for i, person := range people {
		if i == 4 {
			break
		}
		end := x + 34
		switch {
		case person.Person && person.Agent:
			gtkFace(target, x, 3, 28, false, agentFace, "agent")
			gtkFace(target, x+13, 0, 34, true, initials(person.Name), faceClass(i))
			end = x + 47
		case person.Agent:
			gtkFace(target, x, 0, 34, true, agentFace, "agent")
		default:
			gtkFace(target, x, 0, 34, true, initials(person.Name), faceClass(i))
		}
		x = end - 10
	}
}

func faceClass(i int) string { return fmt.Sprintf("f%d", i%4) }

// drawCard shows the question first in line, with Deny holding the keyboard,
// or takes the card down when there is none.
func (w *chatWindow) drawCard() {
	a, deadline, behind := theBar.First()
	if a == nil {
		if w.ask != nil {
			w.ask, w.cardFor = nil, ""
			gtkCard(false, false, "", "", "", "", "", "", "")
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
		ink := lightPalette.ink
		if gtkDark() {
			ink = darkPalette.ink
		}
		who := fmt.Sprintf(`<span foreground="#%06X" weight="600">%s</span>%s`, uint32(ink), html.EscapeString(cardAsker(q)), html.EscapeString(cardWants(q)))
		icon, chip := "●", ""
		if q.Kind == wire.KindCommands {
			icon = ">_"
		}
		if behind > 0 {
			chip = waitingBehind(behind)
		}
		// The second and third buttons are the answers offered past Deny; a card
		// offering two leaves the third out.
		labels := append(CardButtons(q), "", "")
		gtkCard(true, q.Kind == wire.KindCommands, icon, cardTitle(q), who, q.Command, chip, labels[1], labels[2])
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

// focus gives the keyboard to Keep open while the sheet is up, to Deny while
// a question is, and to the box somebody types in otherwise.
func (w *chatWindow) focus() {
	switch {
	case w.sheetUp:
		gtkFocus(gtkKeep)
	case w.ask != nil:
		gtkFocus(gtkDeny)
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
		if reply, ok := chatAsk(bridge.AskChatSay, bridge.ChatSayAsk{Text: said}); ok {
			w.took(reply)
		}
	}()
}

// close is the close box. A temporary session's one window ends the session,
// there and then, and goes with it. Any other goes, and the conversation with
// it, until the next line or question brings it back; a question up is
// answered Deny.
func (w *chatWindow) close() {
	if w.session {
		theBar.Closed(w.ask)
		gtkHide()
		go theUI.ctl.End()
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
	case theUI.session && bridge.HasDisplay():
		if TheChatWindow.up.Load() || TheChatWindow.Open(true) {
			go WatchChat(ctx)
		}
	}
}
