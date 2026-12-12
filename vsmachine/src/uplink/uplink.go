// Package uplink is the one socket to the app server: dialling it, and
// dialling again with backoff; its one writer, which keeps interactive frames
// ahead of bulk; and reading it, each message handed to the Device. It knows
// nothing of channels.
package uplink

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/seal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
)

// Device is what the socket serves.
type Device interface {
	// Status is the socket's state: "connecting" or "connected".
	Status(state string)
	// Opened is the socket open and sealed; ctx ends with the socket. True
	// ends the run: an uninstall that has said so.
	Opened(ctx context.Context) (end bool)
	// Message is a request or notification, and Frame a channel's frame.
	Message(msg wire.Envelope)
	Frame(payload []byte)
	// Dropped is the socket gone: every channel closes with it.
	Dropped()
	// Removed is the Device deleted: it removes itself.
	Removed()
	// Watch is looked at every two seconds while the socket is up.
	Watch()
}

// errRemoved is a close with 4410 on the socket already held: the Device was
// deleted while connected, and removes itself at once.
var errRemoved = errors.New("this Device has been deleted")

// errGone is a 410 on the upgrade: the app server has no such Device, deleted
// or deleted alike. It is counted rather than obeyed, since a database
// restored to an older snapshot says the same: only goneBeforeRemoving of
// nothing but 410s removes the Device.
var errGone = errors.New("the app server has no such Device")

const goneBeforeRemoving = 10 * time.Minute

// errEnded is a connection that ended the process: an uninstall that has
// said so.
var errEnded = errors.New("ended")

// ErrNoLink is a frame with no socket to go on.
var ErrNoLink = errors.New("not connected")

// dialError is a connect that never opened the socket, as opposed to one that
// opened and later dropped, which says so itself.
type dialError struct{ err error }

func (e *dialError) Error() string { return e.err.Error() }
func (e *dialError) Unwrap() error { return e.err }

// Handshake seals the socket: Start is the upgrade's headers, and Finish,
// given the headers the app server answered with, the socket's keys and the
// first message the Device says on it, which proves it.
type Handshake interface {
	Start(ctx context.Context) (http.Header, error)
	Finish(header http.Header) (*seal.Socket, []byte, error)
}

// Uplink is the socket as it stands, under its own lock: the link while one
// is open, and what the app server was last told the Device ends for, which
// the socket closes with.
type Uplink struct {
	appServer string
	url       string
	handshake Handshake
	device    Device

	mu     sync.Mutex
	link   *socket
	ending string
}

// New is the socket to appServer, dialled at path and sealed by handshake at
// each dial.
func New(appServer, path string, handshake Handshake, device Device) *Uplink {
	return &Uplink{appServer: appServer, url: appServer + path, handshake: handshake, device: device}
}

// ---- writing ----

// socket is the one socket to the app server and its one writer. Every
// channel of every client rides it, so the writer keeps the order they need:
// text and interactive frames first, and a bulk frame -- part of a file --
// only when nothing interactive is waiting. There is no line in front of it:
// each channel hands the writer a frame at a time and waits in its own
// queues, held to its own allowance, so channels with bulk to send are served
// in the order they offered and take turns; the socket's own send buffer is
// kept small, so what is interactive waits behind little of it.
type socket struct {
	conn   *ws.Conn
	keys   *seal.Socket
	urgent chan outgoing
	bulk   chan outgoing
	done   chan struct{}
}

type outgoing struct {
	opcode  int
	payload []byte
	// written is closed once the payload has been written, for a sender that
	// waits for it.
	written chan struct{}
}

// What the kernel may hold for the socket.
const linkSendBuffer = 256 << 10

func newSocket(conn *ws.Conn, keys *seal.Socket, hello []byte) *socket {
	conn.LimitSendBuffer(linkSendBuffer)
	l := &socket{conn: conn, keys: keys, urgent: make(chan outgoing), bulk: make(chan outgoing), done: make(chan struct{})}
	go l.run(hello)
	return l
}

// run writes hello first, before anything else can be, then the rest.
func (l *socket) run(hello []byte) {
	l.write(outgoing{opcode: ws.OpText, payload: hello})
	for {
		select {
		case m := <-l.urgent:
			l.write(m)
			continue
		case <-l.done:
			return
		default:
		}
		select {
		case m := <-l.urgent:
			l.write(m)
		case m := <-l.bulk:
			l.write(m)
		case <-l.done:
			return
		}
	}
}

func (l *socket) write(m outgoing) {
	l.conn.WriteMessage(m.opcode, l.keys.Seal(byte(m.opcode), m.payload))
	if m.written != nil {
		close(m.written)
	}
}

func (u *Uplink) linkNow() *socket {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.link
}

// Linked is whether the socket is up.
func (u *Uplink) Linked() bool { return u.linkNow() != nil }

// SendRaw hands the writer one message, ahead of any bulk.
func (u *Uplink) SendRaw(opcode int, payload []byte) {
	l := u.linkNow()
	if l == nil {
		return
	}
	select {
	case l.urgent <- outgoing{opcode: opcode, payload: payload}:
	case <-l.done:
	}
}

// SendWritten is SendRaw for text that must have left before what follows
// it, the socket closing among them: it waits until it is written.
func (u *Uplink) SendWritten(payload []byte, err error) {
	l := u.linkNow()
	if l == nil || err != nil {
		return
	}
	m := outgoing{opcode: ws.OpText, payload: payload, written: make(chan struct{})}
	select {
	case l.urgent <- m:
	case <-l.done:
		return
	}
	select {
	case <-m.written:
	case <-l.done:
	}
}

// Send takes what wire.Notify and wire.Answer return.
func (u *Uplink) Send(payload []byte, err error) {
	if err == nil {
		u.SendRaw(ws.OpText, payload)
	}
}

// Frame is one channel frame for the app server. It waits until the writer
// takes it, which holds its sender back as far as the link is: what waits
// meanwhile waits in that channel's own queues.
func (u *Uplink) Frame(payload []byte, bulk bool) error {
	l := u.linkNow()
	if l == nil {
		return ErrNoLink
	}
	queue := l.urgent
	if bulk {
		queue = l.bulk
	}
	select {
	case queue <- outgoing{opcode: ws.OpBinary, payload: payload}:
		return nil
	case <-l.done:
		return ErrNoLink
	}
}

// Ending is what the socket closes with, once it closes.
func (u *Uplink) Ending(reason string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.ending = reason
}

// Close closes the socket, with the reason said last.
func (u *Uplink) Close() {
	u.mu.Lock()
	l, reason := u.link, u.ending
	u.mu.Unlock()
	if l != nil {
		l.conn.Close(1000, reason)
	}
}

// ---- the loop ----

// Run dials, and keeps dialling, until ctx ends or the Device is removed.
func (u *Uplink) Run(ctx context.Context) {
	wait := time.Second
	var goneSince time.Time
	// Why the last dial failed, written once until the reason changes: a Device
	// that never comes online otherwise leaves nothing to say why.
	var failed string
	for ctx.Err() == nil {
		u.device.Status("connecting")
		since := time.Now()
		err := u.connect(ctx)
		var dial *dialError
		switch {
		case errors.As(err, &dial) && ctx.Err() == nil:
			if why := strings.TrimSuffix(dial.err.Error(), "."); why != failed {
				failed = why
				audit.System("Could not connect to " + u.appServer + ": " + why + ".")
			}
		case err == nil || !errors.Is(err, errGone):
			failed = ""
		}
		if errors.Is(err, errRemoved) {
			u.device.Removed()
			return
		}
		if errors.Is(err, errGone) {
			if goneSince.IsZero() {
				goneSince = since
			}
			if time.Since(goneSince) >= goneBeforeRemoving {
				u.device.Removed()
				return
			}
		} else {
			goneSince = time.Time{}
		}
		if ctx.Err() != nil {
			return
		}
		// A link that stood up for a while is not a failing link.
		if time.Since(since) > 30*time.Second {
			wait = time.Second
		}
		u.device.Status("connecting")
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait + rand.N(wait/2+1)):
		}
		if wait *= 2; wait > time.Minute {
			wait = time.Minute
		}
	}
}

func (u *Uplink) connect(ctx context.Context) error {
	header, err := u.handshake.Start(ctx)
	if err != nil {
		return &dialError{err}
	}
	conn, response, err := ws.Dial(ctx, u.url, header)
	if err != nil {
		if response != nil && response.StatusCode == http.StatusGone {
			return errGone
		}
		return &dialError{err}
	}
	keys, hello, err := u.handshake.Finish(response.Header)
	if err != nil {
		conn.Close(1000, "")
		return &dialError{err}
	}
	// The app server answers the ping sent every minute, so three minutes with
	// nothing heard is a link that died without saying so, and redialling is
	// what brings the Device back.
	conn.ReadWithin(3 * time.Minute)
	l := newSocket(conn, keys, hello)
	u.mu.Lock()
	u.link = l
	u.mu.Unlock()

	linked, stop := context.WithCancel(ctx)
	defer func() {
		stop()
		conn.Close(1000, "")
		u.device.Dropped()
		u.mu.Lock()
		u.link = nil
		u.mu.Unlock()
		close(l.done)
	}()
	go u.keepUp(linked)
	if u.device.Opened(linked) {
		return errEnded
	}

	for {
		opcode, payload, err := conn.ReadMessage()
		if err != nil {
			var closed *ws.CloseError
			if errors.As(err, &closed) && closed.Code == 4410 {
				return errRemoved
			}
			// Every channel closes with the socket, so why it ended is kept:
			// the app server closing it, a read that timed out, or the network.
			if ctx.Err() == nil {
				audit.System("Disconnected: " + strings.TrimSuffix(err.Error(), ".") + ".")
			}
			return err
		}
		// What does not open is not the app server's: the socket ends.
		if payload, err = keys.Open(byte(opcode), payload); err != nil {
			audit.System("Disconnected: message not sealed by the app server.")
			return err
		}
		if opcode == ws.OpBinary {
			u.device.Frame(payload)
			continue
		}
		var msg wire.Envelope
		if json.Unmarshal(payload, &msg) != nil {
			continue
		}
		u.device.Message(msg)
	}
}

// keepUp is what runs for as long as the link does. A ping every minute
// keeps both ends' read deadlines fed; whether the link is there is all it
// says.
func (u *Uplink) keepUp(ctx context.Context) {
	ping := time.NewTicker(60 * time.Second)
	defer ping.Stop()
	watch := time.NewTicker(2 * time.Second)
	defer watch.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-watch.C:
			u.device.Watch()
		case <-ping.C:
			u.SendRaw(ws.OpText, []byte("ping"))
		}
	}
}
