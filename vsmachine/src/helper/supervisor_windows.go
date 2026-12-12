package helper

import (
	"errors"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// The session being drawn is always reached the same way -- a SYSTEM helper in
// the console session, following whichever desktop has the input -- and a chat
// copy in every other session somebody is signed in to: the console's own
// helper draws that one.
const (
	drawNone = iota
	drawUser
	drawConsoleSecure
)

// copies is the helper the service launches into the session being drawn,
// since it lives in a session no person is in, its connection, and the chat copies.
type copies struct {
	mu       sync.Mutex
	listener *pipeListener
	session  uint32
	regime   int
	process  windows.Handle
	conn     *Conn
	// sound is that the helper offers the session's sound.
	sound bool
	// The chat copies, by session.
	chats map[uint32]windows.Handle
	// chat is the daemon each window's chat reaches.
	chat Chat
	// How many times running the helper could not open the screen.
	unreadable int
	// pinned is the session an elevated session stays in: the Windows session
	// it was elevated from, an RDP one included, for as long as somebody is
	// signed in to it in this boot. Zero follows the console.
	pinned atomic.Uint32
}

// Desktop is the session being drawn as a process in role r reaches it:
// through the helper for the computer's service, and its own otherwise.
func (s *Supervisor) Desktop(r role.Role) desktop.Desktop {
	if r.Service() {
		return s.Remote()
	}
	return desktop.Local{}
}

// Start listens for the copies, starts the helper, then a chat copy in every other
// session somebody is signed in to, each window's chat answered by chat. A
// service run by hand draws nothing in anybody's session.
func (s *Supervisor) Start(chat Chat) {
	if managed, err := svc.IsWindowsService(); err != nil || !managed {
		return
	}
	s.StartSeat(chat)
}

// StartSeat starts the helper and the chat copies whoever started this.
func (s *Supervisor) StartSeat(chat Chat) {
	listener, err := listenPipe()
	if err != nil {
		audit.System("Error: Session helper did not start.")
		return
	}
	s.mu.Lock()
	s.listener, s.chat, s.chats = listener, chat, map[uint32]windows.Handle{}
	s.mu.Unlock()
	go s.accept(listener)
	go func() {
		<-s.ctx.Done()
		listener.Close()
	}()
	s.Changed()
}

// Changed is a session signed in, out, locked or switched to.
func (s *Supervisor) Changed() {
	s.follow()
	s.followChats()
}

func (s *Supervisor) accept(listener *pipeListener) {
	for {
		conn, session, err := listener.accept()
		if err != nil {
			return
		}
		go s.greet(conn, session)
	}
}

// greet takes a copy's connection from session: the screen, the keys and the
// sound only from the session being drawn, where the helper is, and the
// window from it or from a chat copy in any other.
func (s *Supervisor) greet(conn net.Conn, session uint32) {
	reader, offered, ok := greet(conn)
	if !ok {
		return
	}
	who, signedIn := whoIsIn(session)
	s.mu.Lock()
	defer s.mu.Unlock()
	c := serviceEnd(conn, reader, offered, s.chat, who, signedIn)
	if session != s.session || !offers(offered, OfferScreen) {
		return
	}
	if s.conn != nil {
		s.conn.Close()
	}
	s.conn, s.sound = c, offers(offered, OfferSound)
	s.moved.say()
	go s.broke(c)
}

// broke is the helper's connection closing: an ask that did not cross it, or
// the helper gone. The helper goes with it, and a new one is started: one
// left running with nothing linked would have nothing to type with.
func (s *Supervisor) broke(c *Conn) {
	<-c.Done()
	s.mu.Lock()
	ours := s.conn == c
	s.mu.Unlock()
	if ours {
		s.drop()
		s.follow()
	}
}

// follow tracks the physical console, never a remote session: installed as
// SYSTEM, this is meant to be a person standing at the device, not whoever
// happens to be signed in over RDP. An elevated session is the exception: it
// stays in the session it was elevated from (pinned).
func (s *Supervisor) follow() {
	session, regime := s.drawnSession()
	s.mu.Lock()
	same := regime != drawNone && session == s.session && regime == s.regime && s.process != 0
	link := ""
	if s.listener != nil {
		link = s.listener.name
	}
	s.mu.Unlock()
	if same || link == "" {
		return
	}
	s.drop()
	if regime == drawNone {
		return
	}
	s.mu.Lock()
	s.session, s.regime = session, regime
	s.mu.Unlock()
	// Always SYSTEM, signed in or not.
	desk := `winsta0\default`
	if regime == drawConsoleSecure {
		desk = `winsta0\Winlogon`
	}
	self, err := host.SelfPath()
	if err != nil {
		return
	}
	process, err := launchAsSystemIn(session, desk, `"`+self+`" agent --link `+link+" --secure")
	if err != nil {
		audit.System("Error: Session helper did not start.")
		return
	}
	s.mu.Lock()
	s.process = process
	s.mu.Unlock()
	go s.watch(process)
}

var procGetTickCount64 = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount64")

// Pin pins an elevated session's service to the session it came from,
// unless the computer has restarted since: that session is gone, and whatever
// holds its number now is somebody else's.
func (s *Supervisor) Pin(id uint32, at int64) {
	up, _, _ := procGetTickCount64.Call()
	booted := time.Now().Add(-time.Duration(up) * time.Millisecond).Unix()
	if id == 0 || at < booted {
		return
	}
	s.pinned.Store(id)
}

// Unpin is an elevated session installed for good: from now on it is the
// console's, with a chat copy in every other session, like any install.
func (s *Supervisor) Unpin() {
	s.pinned.Store(0)
	s.Changed()
}

// drawnSession is the pinned session while it lasts, and otherwise the
// console: whoever is signed in at the physical device, or its secure desktop
// (sign-in or lock screen) when nobody is.
func (s *Supervisor) drawnSession() (uint32, int) {
	if id := s.pinned.Load(); id != 0 {
		if signedIn(id) {
			return id, drawUser
		}
		// Signed out: that session is over, and the console is followed from
		// now on, as after a restart.
		s.pinned.CompareAndSwap(id, 0)
	}
	console := windows.WTSGetActiveConsoleSessionId()
	if console == 0 || console == 0xFFFFFFFF {
		return 0, drawNone
	}
	if signedIn(console) {
		return console, drawUser
	}
	return console, drawConsoleSecure
}

// signedIn is somebody signed in to a session, rather than its sign-in screen
// being up: the token is what says the difference.
func signedIn(session uint32) bool {
	var token windows.Token
	if windows.WTSQueryUserToken(session, &token) != nil {
		return false
	}
	token.Close()
	return true
}

// watch notices the helper ending with its session and looks for the next one.
func (s *Supervisor) watch(process windows.Handle) {
	windows.WaitForSingleObject(process, windows.INFINITE)
	s.mu.Lock()
	gone := s.process == process
	if gone {
		s.process = 0
	}
	s.mu.Unlock()
	if gone {
		s.follow()
	}
}

// A helper that cannot open the screen time after time is replaced. One left
// at the sign-in screen for hours has been seen to stop being able to make the
// drawing surfaces a grab needs, answering "Screen unreadable." to every open
// until it was started again -- and nothing else starts it again while the
// session it is in stays the same.
const unreadableLimit = 3

// opened is what the helper answered when asked to open the screen.
func (s *Supervisor) opened(err error) {
	s.mu.Lock()
	if !errors.Is(err, wire.ErrScreenUnreadable) {
		s.unreadable = 0
		s.mu.Unlock()
		return
	}
	s.unreadable++
	replace := s.unreadable >= unreadableLimit
	if replace {
		s.unreadable = 0
	}
	s.mu.Unlock()
	if replace {
		s.drop()
		s.follow()
	}
}

func (s *Supervisor) drop() {
	s.mu.Lock()
	process, conn := s.process, s.conn
	s.process, s.conn, s.sound, s.session, s.regime = 0, nil, false, 0, drawNone
	s.mu.Unlock()
	if conn != nil {
		s.moved.say()
		conn.Close()
	}
	if process != 0 {
		windows.TerminateProcess(process, 0)
		windows.CloseHandle(process)
	}
}

// screenConn is the helper in the session being drawn now, and soundConn the
// same while it offers the sound.
func (s *Supervisor) screenConn() *Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn
}

func (s *Supervisor) soundConn() *Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sound {
		return nil
	}
	return s.conn
}

// Chatting is a Linux concern: a Windows window always shows what is said.
func (s *Supervisor) Chatting() bool { return false }

// Stop ends the helper and the chat copies: they hold a connection to this process,
// and outlive it otherwise -- a chat copy was left in an RDP session, dialling a
// service that no longer existed.
func (s *Supervisor) Stop() {
	s.end()
	s.drop()
	s.mu.Lock()
	chats := s.chats
	s.chats = map[uint32]windows.Handle{}
	s.mu.Unlock()
	for _, process := range chats {
		windows.TerminateProcess(process, 0)
		windows.CloseHandle(process)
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

// ---- a chat copy in every session somebody is signed in to ---- The console
// helper draws one, and for a long time that was the only one there was: the
// service follows the physical console and nothing else, because what an
// Operator watches is the device's own screen rather than whichever session
// happens to be active.

// followChats starts a chat copy in every session somebody is signed in to that
// has none. An elevated session is the one session's, not everybody's.
func (s *Supervisor) followChats() {
	if host.ElevatedInstall.Load() {
		return
	}
	self, err := host.SelfPath()
	if err != nil {
		return
	}
	s.mu.Lock()
	link := ""
	if s.listener != nil {
		link = s.listener.name
	}
	s.mu.Unlock()
	if link == "" {
		return
	}
	console := windows.WTSGetActiveConsoleSessionId()
	for _, session := range activeSessions() {
		if session == console {
			continue
		}
		s.mu.Lock()
		_, already := s.chats[session]
		s.mu.Unlock()
		if already {
			continue
		}
		process, err := launchAsSystemIn(session, `winsta0\default`, `"`+self+`" chat --link `+link)
		if err != nil {
			continue
		}
		s.mu.Lock()
		s.chats[session] = process
		s.mu.Unlock()
		go s.watchChat(session, process)
	}
}

// watchChat lets go of a chat copy that ended with its session.
func (s *Supervisor) watchChat(session uint32, process windows.Handle) {
	windows.WaitForSingleObject(process, windows.INFINITE)
	s.mu.Lock()
	if s.chats[session] == process {
		delete(s.chats, session)
	}
	s.mu.Unlock()
	windows.CloseHandle(process)
}

// activeSessions is every session with somebody signed in to it, the console
// included; the caller decides what to do about that one.
func activeSessions() []uint32 {
	var first *windows.WTS_SESSION_INFO
	var count uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &first, &count); err != nil {
		return nil
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(first)))
	found := make([]uint32, 0, count)
	for _, session := range unsafe.Slice(first, count) {
		if session.State == windows.WTSActive && signedIn(session.SessionID) {
			found = append(found, session.SessionID)
		}
	}
	return found
}
