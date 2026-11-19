package bridge

import (
	"context"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"golang.org/x/sys/windows"
)

// The session being drawn is always reached the same way -- a SYSTEM helper in
// the console session, following whichever desktop has the input.
const (
	drawNone = iota
	drawUser
	drawConsoleSecure
)

// Helper is the copy of this program a service launches into the session
// being drawn, since it lives in a session no person is in, and the links that
// copy holds. The children supervisor owns the one there is.
type Helper struct {
	mu       sync.Mutex
	listener *pipeListener
	session  uint32
	regime   int
	process  windows.Handle
	frames   *Link
	input    *Link
	sound    *Link
	// chat is the daemon each window's chat link reaches.
	chat Chat
	// How many times running the helper could not open the screen.
	unreadable int
	// pinned is the session an elevated session stays in: the Windows session
	// it was elevated from, an RDP one included, for as long as somebody is
	// signed in to it in this boot. Zero follows the console.
	pinned atomic.Uint32
	moved  moves
}

func NewHelper() *Helper { return &Helper{} }

// Start listens for the copies' links until ctx ends, starts the helper, and
// answers every window's chat link with chat.
func (a *Helper) Start(ctx context.Context, chat Chat) {
	a.mu.Lock()
	a.chat = chat
	a.mu.Unlock()
	a.start(ctx)
}

// Follow is a session signed in, out, locked or switched to.
func (a *Helper) Follow() { a.follow() }
func (a *Helper) Stop()   { a.drop() }

// Chatting is a Linux concern: a Windows window always shows what is said.
func (a *Helper) Chatting() bool { return false }

// Changed is closed the next time the links to the session being drawn
// change: a copy linked, or gone.
func (a *Helper) Changed() <-chan struct{} { return a.moved.next() }

func (a *Helper) start(ctx context.Context) {
	listener, err := listenPipe()
	if err != nil {
		audit.System("Error: Session helper did not start.")
		return
	}
	a.mu.Lock()
	a.listener = listener
	a.mu.Unlock()
	go a.accept(listener)
	go func() {
		<-ctx.Done()
		listener.Close()
	}()
	a.follow()
}

// Each connection says which link it is: a keystroke never waits behind a
// grab in flight.
func (a *Helper) accept(listener *pipeListener) {
	for {
		conn, session, err := listener.accept()
		if err != nil {
			return
		}
		go a.greet(conn, session)
	}
}

// greet takes a link from a copy of this program in session: the screen, the
// keys and the sound only from the session being drawn, where the helper is,
// and the window's two from it or from a tray in any other.
func (a *Helper) greet(conn net.Conn, session uint32) {
	conn, role, ok := readHello(conn)
	if !ok {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if session != a.session && !windowRole(role) {
		conn.Close()
		return
	}
	switch role {
	case RoleFrames:
		a.frames = newLink(conn, a.broke)
		defer a.moved.say()
	case RoleInput:
		a.input = newLink(conn, a.broke)
		defer a.moved.say()
	case RoleSound:
		a.sound = newLink(conn, a.broke)
	case RoleApprove:
		// The console helper's window can be asked, like every other session's.
		who, signedIn := whoIsIn(session)
		Desk.Join(conn, who, signedIn)
	case RoleChat:
		// The only link the other end asks on, so it is answered rather than held:
		// nothing here ever starts a sentence.
		go serveChat(conn, a.chat)
	default:
		conn.Close()
	}
}

// follow tracks the physical console, never a remote session: installed as
// SYSTEM, this is meant to be a person standing at the device, not whoever
// happens to be signed in over RDP. An elevated session is the exception: it
// stays in the session it was elevated from (pinned).
func (a *Helper) follow() {
	session, regime := a.drawnSession()
	a.mu.Lock()
	same := regime != drawNone && session == a.session && regime == a.regime && a.process != 0
	link := ""
	if a.listener != nil {
		link = a.listener.name
	}
	a.mu.Unlock()
	if same || link == "" {
		return
	}
	a.drop()
	if regime == drawNone {
		return
	}

	a.mu.Lock()
	a.session, a.regime = session, regime
	a.mu.Unlock()
	// Always SYSTEM, signed in or not.
	desktop := `winsta0\default`
	if regime == drawConsoleSecure {
		desktop = `winsta0\Winlogon`
	}
	a.launchSecure(session, link, desktop)
}

var procGetTickCount64 = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount64")

// Pin pins an elevated session's service to the session it came from,
// unless the computer has restarted since: that session is gone, and whatever
// holds its number now is somebody else's.
func (a *Helper) Pin(id uint32, at int64) {
	up, _, _ := procGetTickCount64.Call()
	booted := time.Now().Add(-time.Duration(up) * time.Millisecond).Unix()
	if id == 0 || at < booted {
		return
	}
	a.pinned.Store(id)
}

// Unpin lets an elevated session go of the session it came from: from now on
// it is the console's.
func (a *Helper) Unpin() {
	a.pinned.Store(0)
	a.follow()
}

// drawnSession is the pinned session while it lasts, and otherwise the
// console: whoever is signed in at the physical device, or its secure desktop
// (sign-in or lock screen) when nobody is.
func (a *Helper) drawnSession() (uint32, int) {
	if s := a.pinned.Load(); s != 0 {
		var token windows.Token
		if windows.WTSQueryUserToken(s, &token) == nil {
			token.Close()
			return s, drawUser
		}
		// Signed out: that session is over, and the console is followed from
		// now on, as after a restart.
		a.pinned.CompareAndSwap(s, 0)
	}
	console := windows.WTSGetActiveConsoleSessionId()
	if console == 0 || console == 0xFFFFFFFF {
		return 0, drawNone
	}
	var token windows.Token
	if windows.WTSQueryUserToken(console, &token) == nil {
		token.Close()
		return console, drawUser
	}
	return console, drawConsoleSecure
}

// TrayLink is where a tray dials.
func (a *Helper) TrayLink() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listener == nil {
		return ""
	}
	return a.listener.name
}

// watch notices the copy ending with its session and looks for the next one.
func (a *Helper) watch(process windows.Handle) {
	windows.WaitForSingleObject(process, windows.INFINITE)
	a.mu.Lock()
	gone := a.process == process
	if gone {
		a.process = 0
	}
	a.mu.Unlock()
	if gone {
		a.follow()
	}
}

// A helper that cannot open the screen time after time is replaced. One left
// at the sign-in screen for hours has been seen to stop being able to make the
// drawing surfaces a grab needs, answering "Screen unreadable." to every open
// until it was started again -- and nothing else starts it again while the
// session it is in stays the same.
const unreadableLimit = 3

// Opened is what the helper answered when asked to open the screen.
func (a *Helper) Opened(err error) {
	a.mu.Lock()
	if !errors.Is(err, wire.ErrScreenUnreadable) {
		a.unreadable = 0
		a.mu.Unlock()
		return
	}
	a.unreadable++
	replace := a.unreadable >= unreadableLimit
	if replace {
		a.unreadable = 0
	}
	a.mu.Unlock()
	if replace {
		a.drop()
		a.follow()
	}
}

func (a *Helper) drop() {
	a.mu.Lock()
	process, frames, input, sound := a.process, a.frames, a.input, a.sound
	a.process, a.frames, a.input, a.sound, a.session, a.regime = 0, nil, nil, nil, 0, drawNone
	a.mu.Unlock()
	if frames != nil || input != nil {
		a.moved.say()
	}
	sound.close()
	frames.close()
	input.close()
	if process != 0 {
		windows.TerminateProcess(process, 0)
		windows.CloseHandle(process)
	}
}

// Frames and Input are the links of the helper in the session being drawn
// now, and Sound the one the service hears the session through.
func (a *Helper) Frames() *Link {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frames
}

func (a *Helper) Input() *Link {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.input
}

func (a *Helper) Sound() *Link {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sound
}

// broke is a link an exchange did not cross, already closed. One of the
// helper's takes the helper with it, and a new one is started: a helper whose
// input link alone closed would go on running with nothing to type with.
func (a *Helper) broke(link *Link) {
	a.mu.Lock()
	ours := link == a.frames || link == a.input || link == a.sound
	a.mu.Unlock()
	if ours {
		go func() {
			a.drop()
			a.follow()
		}()
	}
}

// whoIsIn names the account signed in to a session, so the log says who
// answered rather than only that somebody did, and whether anybody is: a
// session at its sign-in screen has nobody in it.
func whoIsIn(session uint32) (string, bool) {
	var token windows.Token
	if windows.WTSQueryUserToken(session, &token) != nil {
		return "session " + strconv.Itoa(int(session)), false
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "session " + strconv.Itoa(int(session)), true
	}
	account, domain, _, err := user.User.Sid.LookupAccount("")
	if err != nil {
		return "session " + strconv.Itoa(int(session)), true
	}
	if domain != "" {
		return domain + `\` + account, true
	}
	return account, true
}

// launchSecure starts that helper.
func (a *Helper) launchSecure(consoleSession uint32, link, desktop string) {
	self, err := host.SelfPath()
	if err != nil {
		return
	}
	line := `"` + self + `" agent --link ` + link + " --secure"
	process, err := host.LaunchAsSystemIn(consoleSession, desktop, line)
	if err != nil {
		audit.System("Error: Session helper did not start.")
		return
	}
	a.mu.Lock()
	a.process = process
	a.mu.Unlock()
	go a.watch(process)
}
