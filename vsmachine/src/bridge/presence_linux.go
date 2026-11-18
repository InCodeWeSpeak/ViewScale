//go:build linux

package bridge

import (
	"context"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
)

// ---- the copy in the seat's session ---- The computer's Device runs as root
// with no session of its own, so its window is drawn by a copy of this program
// started as whoever is signed in on the seat, in their session, as Windows'
// service starts one in the session being drawn (presence_windows.go). The
// copy links back over loopback with a secret made for that one start, handed
// to it on its standard input: a command line is any account's to read here.
// It holds the window's two links, chat and approve, where GTK loads and the
// display opens. On a Wayland session it holds the screen's and the keys' as
// well, frames and input, because a Wayland compositor hands those to nothing
// outside the session: an Xorg session's the service reaches itself
// (xsession_linux.go).

const (
	// How often the seat is looked at.
	seatEvery = 2 * time.Second
	// How soon a copy that ended is started again for the same session.
	seatAgain = 10 * time.Second
	// A copy started this many times for one session without once linking back
	// has nothing to do there -- no GTK or a display it cannot open, on a
	// session the service reaches itself -- and is not started again until the
	// seat changes. zenity asks meanwhile.
	seatTries = 3
)

// Helper is the copy for whoever is signed in on the seat, and the links it
// holds. The children supervisor owns the one there is.
type Helper struct {
	mu       sync.Mutex
	listener net.Listener
	// The seat's session the copy is for, the account it runs as, and the
	// secret it was started with.
	session, account, secret string
	cmd                      *exec.Cmd
	links                    []net.Conn
	// The copy's screen and keys, which it offers on a Wayland session. The
	// service asks on them; nil is the service reaching the seat itself.
	frames, input *Link
	started       time.Time
	// How many copies were started for this session without one linking. At
	// seatTries none is started.
	tries int
	// chats is how many chat links are open: while there is one, a line said
	// goes to the window rather than a notification.
	chats atomic.Int32
	// chat is the daemon each window's chat link reaches.
	chat  Chat
	moved moves
}

func NewHelper() *Helper { return &Helper{} }

// HasDisplay is a desktop this process can draw on.
func HasDisplay() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

// Start follows the seat until ctx ends, answering each window's chat link
// with chat.
func (s *Helper) Start(ctx context.Context, chat Chat) { go s.run(ctx, chat) }

func (s *Helper) run(ctx context.Context, chat Chat) {
	s.mu.Lock()
	s.chat = chat
	s.mu.Unlock()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		audit.System("Error: Chat window not started.")
		return
	}
	s.mu.Lock()
	s.listener = listener
	s.mu.Unlock()
	go s.accept(listener)
	go func() {
		<-ctx.Done()
		listener.Close()
	}()
	every := time.NewTicker(seatEvery)
	defer every.Stop()
	for {
		s.follow()
		select {
		case <-ctx.Done():
			return
		case <-every.C:
		}
	}
}

// follow keeps one copy running for the person signed in on the seat. A new
// session on it -- somebody signing in, a switch of user, a sign-out to the
// greeter -- ends the copy for the last one and starts one for the next.
func (s *Helper) follow() {
	session := host.LoginctlValue("show-seat", "seat0", "ActiveSession")
	s.mu.Lock()
	if session != s.session {
		s.dropLocked()
		s.session, s.account, s.tries, s.started = session, "", 0, time.Time{}
	}
	idle := session == "" || s.cmd != nil || s.tries >= seatTries || time.Since(s.started) < seatAgain
	port := 0
	if s.listener != nil {
		port = s.listener.Addr().(*net.TCPAddr).Port
	}
	s.mu.Unlock()
	if idle || port == 0 {
		return
	}

	uid := host.LoginctlValue("show-session", session, "User")
	account := host.LoginctlValue("show-session", session, "Name")
	if !host.SeatPerson(uid, account) {
		// The greeter's own session: nobody's desktop to draw on there.
		s.mu.Lock()
		if s.session == session {
			s.tries = seatTries
		}
		s.mu.Unlock()
		return
	}
	// A desktop is told by its display, not by the session's type: a compositor
	// started from the console somebody signed in on -- Hyprland on Omarchy,
	// logged in automatically on tty1 -- is a tty session to logind.
	env := host.SeatEnvironment(uid, host.SeatBus|host.SeatDisplay)
	if !slices.ContainsFunc(env, func(v string) bool {
		return strings.HasPrefix(v, "DISPLAY=") || strings.HasPrefix(v, "WAYLAND_DISPLAY=")
	}) {
		// No display yet, or a text console with none; the next look starts it
		// once there is one.
		return
	}
	self, err := host.SelfPath()
	if err != nil {
		return
	}
	secret, err := newSecret()
	if err != nil {
		return
	}
	cmd := exec.Command("runuser", host.RunAs(account, env, self, "agent", "--link", "127.0.0.1:"+strconv.Itoa(port))...)
	cmd.Stdin = strings.NewReader(secret + "\n")

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session != session {
		return
	}
	s.started = time.Now()
	s.tries++
	if cmd.Start() != nil {
		return
	}
	s.cmd, s.account, s.secret = cmd, account, secret
	go s.wait(cmd)
}

// wait lets go of a copy that ended, and of its links.
func (s *Helper) wait(cmd *exec.Cmd) {
	cmd.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cmd == cmd {
		s.cmd = nil
		s.closeLinksLocked()
	}
}

// dropLocked ends the copy and its links. runuser hands the signal on to the
// copy, which goes when its links do in any case.
func (s *Helper) dropLocked() {
	s.closeLinksLocked()
	if s.cmd != nil {
		s.cmd.Process.Signal(syscall.SIGTERM)
		s.cmd = nil
	}
}

func (s *Helper) closeLinksLocked() {
	for _, link := range s.links {
		link.Close()
	}
	if s.frames != nil || s.input != nil {
		defer s.moved.say()
	}
	s.links, s.frames, s.input, s.secret = nil, nil, nil, ""
}

// Unlink closes the copy's links, as its session ending does.
func (s *Helper) Unlink() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeLinksLocked()
}

// ExpectSecret is the secret the next copy links with, which follow sets as it
// starts one.
func (s *Helper) ExpectSecret(secret string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secret = secret
}

func (s *Helper) accept(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go s.Greet(conn)
	}
}

// Greet takes the copy's links from the copy it started, and nothing else
// from anybody: the window's two, and the screen's and the keys', which the
// service asks on and holds.
func (s *Helper) Greet(conn net.Conn) {
	conn, h, ok := readHello(conn)
	if !ok {
		return
	}
	s.mu.Lock()
	ours := s.secret != "" && h.secret == s.secret &&
		(windowRole(h.role) || h.role == RoleFrames || h.role == RoleInput)
	account, chat := s.account, s.chat
	if ours {
		s.links = append(s.links, conn)
		s.tries = 0
		switch h.role {
		case RoleFrames:
			s.frames = newLink(conn, nil)
			defer s.moved.say()
		case RoleInput:
			s.input = newLink(conn, nil)
			defer s.moved.say()
		}
	}
	s.mu.Unlock()
	switch {
	case !ours:
		conn.Close()
	case h.role == RoleChat:
		s.chats.Add(1)
		go func() {
			defer s.chats.Add(-1)
			serveChat(conn, chat)
		}()
	case h.role == RoleApprove:
		Desk.Join(conn, account, true)
	}
}

// Frames and Input are the seat's copy's screen and keys while it offers them:
// on a Wayland session, to the computer's Device. A link an exchange did not
// cross is closed, the copy ends with it, and the next look at the seat starts
// another.
func (s *Helper) Frames() *Link {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.frames
}

func (s *Helper) Input() *Link {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.input
}

// Sound is none: the service records the seat's sound itself.
func (s *Helper) Sound() *Link { return nil }

// Opened has nothing to do on Linux: Windows replaces a helper that cannot
// open its screen time after time.
func (s *Helper) Opened(error) {}

// Changed is closed the next time the copy's screen or keys link or go.
func (s *Helper) Changed() <-chan struct{} { return s.moved.next() }

// Chatting is whether a window's chat link is open, so a line said goes there
// rather than to a notification.
func (s *Helper) Chatting() bool { return s.chats.Load() > 0 }

// Follow, Pin, Unpin and Stop have nothing to do: the seat is looked at every
// two seconds, an elevated session is Windows', and the copy ends when its
// links close with this process.
func (s *Helper) Follow()           {}
func (s *Helper) Pin(uint32, int64) {}
func (s *Helper) Unpin()            {}
func (s *Helper) Stop()             {}

// TrayLink is none: trays are Windows'.
func (s *Helper) TrayLink() (string, string) { return "", "" }
