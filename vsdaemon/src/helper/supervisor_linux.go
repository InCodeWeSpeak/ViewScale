package helper

import (
	"net"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/role"
	"golang.org/x/sys/unix"
)

// ---- the copy in the seat's session ---- The computer's Device runs as root
// with no session of its own, so its window is drawn by a copy of this program
// started as whoever is signed in on the seat, in their session, as Windows'
// service starts one in the session being drawn. The copy links back over a
// socket made for that one start, which only it and root can open
// (socket_linux.go). It offers its window where GTK loads and the display
// opens, and on a Wayland session its screen and keys as well, because a
// Wayland compositor hands those to nothing outside the session: an Xorg
// session's the service reaches itself (xsession_linux.go).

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

// copies is the copy for whoever is signed in on the seat, and its connection.
type copies struct {
	mu sync.Mutex
	// The socket the copy links back on, made as it is started.
	listener net.Listener
	// The seat's session the copy is for, and the account it runs as.
	session, account string
	cmd              *exec.Cmd
	conn             *Conn
	// screen is that the copy offers its screen and keys, on a Wayland
	// session; otherwise the service reaches the seat itself.
	screen  bool
	started time.Time
	// How many copies were started for this session without one linking. At
	// seatTries none is started.
	tries int
	// chat is the daemon the window's chat reaches.
	chat Chat
}

// Desktop is the session being drawn as a process in role r reaches it: the
// seat from outside, for the computer's service and a temporary session run
// as root, and its own session otherwise.
func (s *Supervisor) Desktop(r role.Role) desktop.Desktop {
	if r.Outside() {
		return s.Remote()
	}
	return desktop.Local{}
}

// Start follows the seat, the window's chat answered by chat. A service run by
// hand draws nothing in anybody's session: it asks at its terminal.
func (s *Supervisor) Start(chat Chat) {
	if _, err := unix.IoctlGetTermios(0, unix.TCGETS); err == nil {
		return
	}
	s.StartSeat(chat)
}

// StartSeat follows the seat whoever started this, for a temporary session
// run as root at a terminal: it reaches a Wayland seat's screen and keys
// through the copy as the service does, and asks at its own terminal.
func (s *Supervisor) StartSeat(chat Chat) {
	s.mu.Lock()
	s.chat = chat
	s.mu.Unlock()
	go s.run()
}

func (s *Supervisor) run() {
	every := time.NewTicker(seatEvery)
	defer every.Stop()
	for {
		s.follow()
		select {
		case <-s.ctx.Done():
			s.mu.Lock()
			s.closeListenerLocked()
			s.mu.Unlock()
			return
		case <-every.C:
		}
	}
}

// follow keeps one copy running for the person signed in on the seat. A new
// session on it -- somebody signing in, a switch of user, a sign-out to the
// greeter -- ends the copy for the last one and starts one for the next.
func (s *Supervisor) follow() {
	session := host.LoginctlValue("show-seat", "seat0", "ActiveSession")
	s.mu.Lock()
	if session != s.session {
		s.dropLocked()
		s.session, s.account, s.tries, s.started = session, "", 0, time.Time{}
	}
	idle := session == "" || s.cmd != nil || s.tries >= seatTries || time.Since(s.started) < seatAgain
	s.mu.Unlock()
	if idle {
		return
	}

	uid := host.LoginctlValue("show-session", session, "User")
	account := host.LoginctlValue("show-session", session, "Name")
	if !host.SeatPerson(session, uid) {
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
	id, err := strconv.Atoi(uid)
	if err != nil {
		return
	}
	listener, err := listenFor(id)
	if err != nil {
		audit.System("Error: Chat window not started.")
		return
	}
	cmd := exec.Command("runuser", host.RunAs(account, env, self, "agent", "--link", listener.Addr().String())...)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session != session {
		listener.Close()
		return
	}
	s.started = time.Now()
	s.tries++
	if cmd.Start() != nil {
		listener.Close()
		return
	}
	s.cmd, s.account, s.listener = cmd, account, listener
	go s.accept(listener, id)
	go s.wait(cmd)
}

// wait lets go of a copy that ended, and of its connection.
func (s *Supervisor) wait(cmd *exec.Cmd) {
	cmd.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cmd == cmd {
		s.cmd = nil
		s.unlinkLocked()
	}
}

// dropLocked ends the copy and its connection. runuser hands the signal on to
// the copy, which goes when its connection does in any case.
func (s *Supervisor) dropLocked() {
	s.unlinkLocked()
	s.closeListenerLocked()
	if s.cmd != nil {
		s.cmd.Process.Signal(syscall.SIGTERM)
		s.cmd = nil
	}
}

func (s *Supervisor) unlinkLocked() {
	if s.conn == nil {
		return
	}
	s.conn.Close()
	s.conn = nil
	if s.screen {
		s.screen = false
		s.moved.say()
	}
}

func (s *Supervisor) closeListenerLocked() {
	if s.listener != nil {
		s.listener.Close()
		s.listener = nil
	}
}

// Unlink closes the copy's connection, as its session ending does.
func (s *Supervisor) Unlink() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unlinkLocked()
}

// accept takes the connection of the copy that runs as uid, and nothing from
// any other account.
func (s *Supervisor) accept(listener net.Listener, uid int) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		if !fromUID(conn, uid) {
			conn.Close()
			continue
		}
		go s.Greet(conn)
	}
}

// Greet takes the copy's connection: its window, and on Wayland its screen and
// keys, which the service asks for.
func (s *Supervisor) Greet(conn net.Conn) {
	reader, offered, ok := greet(conn)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unlinkLocked()
	c := serviceEnd(conn, reader, offered, s.chat, s.account, true)
	s.conn, s.screen, s.tries = c, offers(offered, OfferScreen), 0
	if s.screen {
		s.moved.say()
	}
	go s.gone(c)
}

// gone lets go of a connection once it closes; the copy ends with it, and the
// next look at the seat starts another.
func (s *Supervisor) gone(c *Conn) {
	<-c.Done()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == c {
		s.unlinkLocked()
	}
}

// screenConn is the copy's connection while it offers its screen and keys: on
// a Wayland session, to the computer's Device.
func (s *Supervisor) screenConn() *Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.screen {
		return nil
	}
	return s.conn
}

// seatConn is the copy's connection on the active seat regardless of whether
// it offers screen capture (both Xorg and Wayland).
func (s *Supervisor) seatConn() *Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn
}

// soundConn is none: the service records the seat's sound itself.
func (s *Supervisor) soundConn() *Conn { return nil }

// opened has nothing to do on Linux: Windows replaces a helper that cannot
// open its screen time after time.
func (s *Supervisor) opened(error) {}

// Chatting is whether the copy's window has asked for the chat, so a line
// said goes there rather than to a notification.
func (s *Supervisor) Chatting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil && s.conn.end.chatting.Load()
}

// Changed, Pin and Unpin have nothing to do: the seat is looked at every two
// seconds, and an elevated session is Windows'.
func (s *Supervisor) Changed()          {}
func (s *Supervisor) Pin(uint32, int64) {}
func (s *Supervisor) Unpin()            {}

// Stop stops following the seat. The copy ends when its connection closes
// with this process.
func (s *Supervisor) Stop() { s.end() }
