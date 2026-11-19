package window

import (
	"bufio"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/helper"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"golang.org/x/sys/unix"
)

// The terminal is the window where there is no other: consent is a question
// on stdin, and so is approval for a Device with nobody's desktop to draw on.
// A window there is (chat_linux.go) asks in its bar instead.
type terminalUI struct {
	windowed
	reader *bufio.Reader
	// lines is what is typed at the terminal, read by one goroutine for every
	// question, so a question that timed out leaves no reader behind to take
	// the next one's answer.
	lines     chan string
	readsOnce sync.Once
	mu        sync.Mutex
	ctl       Controls
	// session is a temporary session, whose window ends it when closed.
	session bool
	// connected is whether the session has reached the app server.
	connected atomic.Bool
	// role is what this process is, said once by main.
	role role.Role
}

var theUI = &terminalUI{reader: bufio.NewReader(os.Stdin)}

func NewUI(ctl Controls) UI {
	drawFor(ctl.WindowChat())
	theUI.mu.Lock()
	theUI.ctl, theUI.session = ctl, theUI.role.Kind == role.Session
	theUI.mu.Unlock()
	return theUI
}

// endSession ends the session its window belongs to, or, closed before there
// is a Device, the process, which main ends.
func endSession() {
	theUI.mu.Lock()
	ctl := theUI.ctl
	theUI.mu.Unlock()
	if ctl == nil {
		select {
		case endedEarly <- "Ended before it started.":
		default:
		}
		return
	}
	ctl.End()
}

// Interactive is a person at this process's terminal.
func Interactive() bool { return interactive() }

// Start is what this process is, said once by main before anything is drawn.
func Start(r role.Role) { theUI.role = r }

// interactive separates a person at a keyboard from a service: a terminal
// answers for its settings, and a service's /dev/null -- a character device
// too, which is what this used to look for -- does not.
func interactive() bool {
	_, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS)
	return err == nil
}

// Consent is asked before there is a Device to own it.
func Consent() bool {
	if !interactive() {
		return false
	}
	// Asked where the person can answer, and every later question with it.
	t := host.Terminal()
	if t == nil {
		return false
	}
	theUI.reader = bufio.NewReader(t)
	fmt.Print("Allow remote access to this computer? [y/N] ")
	line, err := theUI.reader.ReadString('\n')
	return err == nil && strings.EqualFold(strings.TrimSpace(line), "y")
}

// ask reads a line, in lower case, and whether anything was answered before the
// wait ran out or the question was put away. A line typed before the question
// is not its answer.
func (u *terminalUI) ask(wait time.Duration, gone <-chan struct{}) (said string, answered bool) {
	u.readsOnce.Do(func() {
		u.lines = make(chan string, 1)
		go func() {
			for {
				line, err := u.reader.ReadString('\n')
				if err != nil {
					close(u.lines)
					return
				}
				u.lines <- strings.ToLower(strings.TrimSpace(line))
			}
		}()
	})
	select {
	case <-u.lines:
	default:
	}
	select {
	case said := <-u.lines:
		// A terminal that has gone answers nothing, which denies.
		return said, true
	case <-time.After(wait):
	case <-gone:
	}
	return "", false
}

// Ask is a question in the window where there is one, and on the terminal
// otherwise: one key for each answer the question offers past Deny -- y
// Allow, a Always Allow, v View, c View and Control -- and anything else
// denies.
func (u *terminalUI) Ask(q wire.Question, wait time.Duration, gone <-chan struct{}) (wire.Choice, string) {
	switch {
	case TheChatWindow.up.Load():
		// A temporary session drawing its own window asks in it, and whoever
		// answers is the account it runs as.
		said := askHere(q, wait, gone)
		if said == wire.ChoiceNone {
			return wire.ChoiceNone, ""
		}
		return said, os.Getenv("USER")
	case !interactive():
		// A Device with nobody at its terminal -- a service -- asks the window it
		// started for whoever is signed in on the seat, and them on a zenity
		// question where it has none.
		if said, by, asked := helper.Desk.Ask(q, wait, gone); asked {
			return said, by
		}
		return askDesktop(q, wait, gone)
	}
	// One key an answer offered past Deny, and anything else denies.
	var keys []string
	for _, offer := range q.Offers[min(1, len(q.Offers)):] {
		keys = append(keys, terminalKey[offer]+" "+offer.Label())
	}
	fmt.Printf("\n%s, %s to answer\n", Asking(q), wait.Round(time.Second))
	if q.Command != "" {
		fmt.Printf("  %s\n", q.Command)
	}
	fmt.Printf("%s, anything else Deny: ", strings.Join(keys, ", "))
	said, answered := u.ask(wait, gone)
	if !answered {
		return wire.ChoiceNone, ""
	}
	for _, offer := range q.Offers {
		if offer != wire.ChoiceDeny && said == terminalKey[offer] {
			return offer, os.Getenv("USER")
		}
	}
	return wire.ChoiceDeny, os.Getenv("USER")
}

// terminalKey is the key each answer is typed as on the terminal.
var terminalKey = map[wire.Choice]string{wire.ChoiceAllow: "y", wire.ChoiceAlways: "a", wire.ChoiceView: "v", wire.ChoiceControl: "c"}

func (u *terminalUI) Status(state string) {
	fmt.Println("[" + state + "]")
	u.connected.Store(state == "connected")
	TheChatWindow.post()
}

func (u *terminalUI) Log(line string) { fmt.Println(line) }

// ShowError needs nothing more on Linux: a session there is started from a
// terminal, which stop prints to. Nor does ShowNote, whose callers print it.
func ShowError(string) {}
func ShowNote(string)  {}

// NotifyDesktop shows a chat line as a desktop notification to whoever is
// signed in on the seat, where no window shows it: none was linked or drawn,
// GTK being missing or the display out of reach. The computer's Device has
// no session of its own, so it calls the session's notification service as
// the active user on their bus, through gdbus, which ships with GNOME
// (notify-send often does not). Best-effort: no session, no gdbus, or the line
// is left to the web chat, which always has it. One is raised at a time, and a
// line that arrives while one is being raised is dropped, so a logind or a bus
// that stops answering holds one notification rather than one per line.
func NotifyDesktop(title, text string, linked bool) {
	if linked || TheChatWindow.up.Load() {
		return
	}
	if !host.Notifying.CompareAndSwap(false, true) {
		return
	}
	defer host.Notifying.Store(false)
	uid, account := host.ActiveSeatUser()
	if uid == "" {
		return
	}
	cmd, cancel := host.Limited("runuser", host.SeatLine(uid, account, host.SeatBus, "gdbus", "call", "--session",
		"--timeout", "5",
		"--dest", "org.freedesktop.Notifications",
		"--object-path", "/org/freedesktop/Notifications",
		"--method", "org.freedesktop.Notifications.Notify",
		"ViewScale", "0", "", title, text, "[]", "{}", "5000")...)
	defer cancel()
	cmd.Run()
}
