package bridge

import (
	"context"
	"bufio"
	"net"
	"os"
	"strconv"
	"strings"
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
	listener net.Listener
	secret   string
	session  uint32
	regime   int
	process  windows.Handle
	frames   *Link
	input    *Link
	sound    *Link
	// What a tray says to be let on.
	traySecret string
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
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return
	}
	secret, err := newSecret()
	if err != nil {
		listener.Close()
		return
	}
	a.mu.Lock()
	a.listener, a.traySecret = listener, secret
	a.mu.Unlock()
	go a.accept(listener)
	go func() {
		<-ctx.Done()
		listener.Close()
	}()
	a.follow()
}

// Each connection says the secret it was launched with and which of the two it
// is: a keystroke never waits behind a grab in flight.
func (a *Helper) accept(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go a.greet(conn)
	}
}

func (a *Helper) greet(conn net.Conn) {
	conn, h, ok := readHello(conn)
	if !ok {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// A tray says which session it is in, because a tray is the only thing here
	// the service did not put in one place on purpose.
	session := a.session
	if n, err := strconv.Atoi(h.session); err == nil {
		session = uint32(n)
	}
	// A tray's secret opens the window's two links, and refuses the screen and
	// the keyboard.
	fromTray := h.secret == a.traySecret && windowRole(h.role)
	if h.secret != a.secret && !fromTray {
		conn.Close()
		return
	}
	switch h.role {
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
	port := 0
	if a.listener != nil {
		port = a.listener.Addr().(*net.TCPAddr).Port
	}
	a.mu.Unlock()
	if same || port == 0 {
		return
	}
	a.drop()
	if regime == drawNone {
		return
	}

	secret, err := newSecret()
	if err != nil {
		return
	}
	a.mu.Lock()
	a.secret, a.session, a.regime = secret, session, regime
	a.mu.Unlock()
	// Always SYSTEM, signed in or not.
	desktop := `winsta0\default`
	if regime == drawConsoleSecure {
		desktop = `winsta0\Winlogon`
	}
	a.launchSecure(session, port, secret, desktop)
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

// TrayLink is where a tray dials and what it says.
func (a *Helper) TrayLink() (string, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listener == nil || a.traySecret == "" {
		return "", ""
	}
	return "127.0.0.1:" + strconv.Itoa(a.listener.Addr().(*net.TCPAddr).Port), a.traySecret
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
	if !errors.Is(err, ErrScreenUnreadable) {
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
	a.process, a.frames, a.input, a.sound, a.session, a.regime, a.secret = 0, nil, nil, nil, 0, drawNone, ""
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

// LaunchSecret is the first line of standard input, which is where the service
// writes the secret it launched this copy with.
func LaunchSecret() string {
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(line)
}

// launchSecure starts that helper.
func (a *Helper) launchSecure(consoleSession uint32, port int, secret, desktop string) {
	self, err := host.SelfPath()
	if err != nil {
		return
	}
	line := `"` + self + `" agent --link 127.0.0.1:` + strconv.Itoa(port) + " --secure"
	process, err := host.LaunchAsSystemIn(consoleSession, desktop, line, secret)
	if err != nil {
		audit.System("Error: Session helper did not start.")
		return
	}
	a.mu.Lock()
	a.process = process
	a.mu.Unlock()
	go a.watch(process)
}
