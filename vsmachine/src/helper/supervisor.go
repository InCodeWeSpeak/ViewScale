package helper

import (
	"bufio"
	"context"
	"net"
	"sync"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/desktop"
)

// ---- the supervisor ---- The copies of this program the computer's service
// runs in people's sessions: on Windows the helper in the session being drawn
// and a chat copy in every other, on Linux the copy for whoever is signed in on the
// seat. Starting, following and stopping them is here and nowhere else; the
// daemon, the service manager and the ending call it.

// Supervisor is the service's copies, and the context every goroutine
// following them runs on, which Stop ends.
type Supervisor struct {
	copies
	ctx   context.Context
	end   context.CancelFunc
	moved moves
}

func NewSupervisor() *Supervisor {
	ctx, end := context.WithCancel(context.Background())
	return &Supervisor{ctx: ctx, end: end}
}

// Remote is the session being drawn, reached through the copies.
func (s *Supervisor) Remote() desktop.Desktop { return Remote{s} }

// serviceEnd is the service's end of a copy's connection: the window's chat
// answered by chat, and its answers taken by the desk as who's when it offers
// a window.
func serviceEnd(conn net.Conn, reader *bufio.Reader, offered []string, chat Chat, who string, signedIn bool) *Conn {
	e := &end{chat: chat}
	var approver *Approver
	if offers(offered, OfferWindow) {
		approver = &Approver{who: who, signedIn: signedIn}
		e.approver = approver
	}
	c := newConn(conn, reader, e)
	if approver != nil {
		approver.conn = c
		Desk.join(approver)
	}
	return c
}

// ---- the session being drawn, as it changes ----
//
// A sign-out, a switch of user or a seat moving to another session replaces
// the copy the service reaches the session through. Whatever reached the old
// copy must not keep using it: each use looks the copy up again, and
// SessionChanged tells whoever holds something opened on the old one that it
// is stale.

// moves is the copy offering the screen changing, for everybody waiting on it.
type moves struct {
	mu      sync.Mutex
	changed chan struct{}
}

// next is closed the next time the copy changes.
func (m *moves) next() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.changed == nil {
		m.changed = make(chan struct{})
	}
	return m.changed
}

// say says the copy changed.
func (m *moves) say() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.changed != nil {
		close(m.changed)
	}
	m.changed = make(chan struct{})
}

// ---- the copy's end ----

// Copy is what a copy offers the service, and answers it with.
type Copy struct {
	// Desktop is the session's own, offered where the service cannot reach the
	// screen and the keys itself; nil offers neither.
	Desktop desktop.Desktop
	// Sound offers the session's sound, from Desktop.
	Sound bool
	// Window is the window the service's questions go in; nil for none.
	Window Window
	// Secure is Windows' helper following the input desktop.
	Secure bool
}

// Link links a copy back to the service at link, and answers it with what the
// copy offers until the connection closes.
func Link(link string, copy Copy) (*Conn, error) {
	conn, err := dialLink(link)
	if err != nil {
		return nil, err
	}
	var said []byte
	if copy.Desktop != nil {
		said = append(said, OfferScreen+" "...)
	}
	if copy.Sound && copy.Desktop != nil {
		said = append(said, OfferSound+" "...)
	}
	if copy.Window != nil {
		said = append(said, OfferWindow+" "...)
	}
	if _, err := conn.Write(append(said, '\n')); err != nil {
		conn.Close()
		return nil, err
	}
	e := &end{desktop: copy.Desktop, window: copy.Window, sound: copy.Sound && copy.Desktop != nil}
	e.setSecure(copy.Secure)
	return newConn(conn, bufio.NewReader(conn), e), nil
}
