// Package helper is the computer's service and the copies of this program it
// runs in people's sessions. The service has no desktop of its own -- SYSTEM
// in session 0 on Windows, root with no session on Linux -- so a copy it
// starts in somebody's session draws what somebody there sees, and, where the
// service cannot reach the session itself, captures its screen, types into it
// and records its sound. Starting and following the copies (supervisor), the
// one connection each holds back to the service (this file), every ask that
// crosses it with both its ends (asks.go), the service's view of the session
// through a copy (remote.go) and the questions put to every window (desk.go)
// are here and nowhere else.
package helper

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// ---- the connection ---- A copy links back over a Unix socket or a named
// pipe only it can open (socket_linux.go, pipe_windows.go). The link opens with
// a line naming what the copy offers; after that, asks and answers cross it
// both ways as frames. Each ask waits its turn in its own lane only, so a
// keystroke never waits behind a grab, and asks in one lane are answered in
// the order they were asked.

// What a copy offers, in the line its link opens with.
const (
	// OfferScreen is the session's screen and keys, which the service cannot
	// reach itself: Windows' helper always, and the Linux copy on Wayland.
	OfferScreen = "screen"
	// OfferSound is the session's sound: Windows' helper.
	OfferSound = "sound"
	// OfferWindow is a window to put questions in and chat from.
	OfferWindow = "window"
)

// A frame is [kind:1][id:4][length:4][body]. An ask carries an id, and its
// answer the same one with the kind answerOK or answerError; a word said
// unasked carries none and is not answered.
const (
	answerOK    byte = 0x80
	answerError byte = 0x81
)

const frameCap = 64 << 20

// Limit is the most one ask may take, beyond any wait the ask itself carries.
// A copy that has stopped answering would otherwise hold whatever asked --
// the screen lock among them -- for as long as it stays stopped; past it the
// connection closes, and the copy with it, and the next is started.
const Limit = 5 * time.Second

// Conn is one copy's connection, at either end.
type Conn struct {
	conn    net.Conn
	reader  *bufio.Reader
	end     *end
	writing sync.Mutex
	mu      sync.Mutex
	next    uint32
	waiting map[uint32]chan answer
	lanes   map[lane]chan frame
	done    chan struct{}
	once    sync.Once
}

type frame struct {
	kind byte
	id   uint32
	body []byte
}

type answer struct {
	body []byte
	err  error
}

// errClosed is an ask whose connection closed before it was answered.
var errClosed = errors.New("helper link closed")

// errLate is an ask not answered within its limit.
var errLate = errors.New("helper did not answer in time")

// errNotOffered is an ask this end does not answer.
var errNotOffered = errors.New("not offered on this link")

func newConn(conn net.Conn, reader *bufio.Reader, e *end) *Conn {
	c := &Conn{conn: conn, reader: reader, end: e, waiting: map[uint32]chan answer{},
		lanes: map[lane]chan frame{}, done: make(chan struct{})}
	go c.read()
	return c
}

// read takes every frame off the connection until it closes: an answer goes
// to the ask waiting on it, and an ask to its lane.
func (c *Conn) read() {
	defer c.Close()
	for {
		f, err := readFrame(c.reader)
		if err != nil {
			return
		}
		if f.kind != answerOK && f.kind != answerError {
			c.dispatch(f)
			continue
		}
		c.mu.Lock()
		w := c.waiting[f.id]
		delete(c.waiting, f.id)
		c.mu.Unlock()
		if w == nil {
			// An answer to no ask: whatever follows can no longer be trusted
			// to be the answer it says it is.
			return
		}
		if f.kind == answerError {
			w <- answer{err: linkError(string(f.body))}
		} else {
			w <- answer{body: f.body}
		}
	}
}

func (c *Conn) dispatch(f frame) {
	a, known := asks[f.kind]
	if !known {
		if f.id != 0 {
			go c.answer(f.id, nil, errNotOffered)
		}
		return
	}
	c.mu.Lock()
	in := c.lanes[a.lane]
	if in == nil {
		in = make(chan frame, 64)
		c.lanes[a.lane] = in
		go c.runLane(a.lane, in)
	}
	c.mu.Unlock()
	select {
	case in <- f:
	case <-c.done:
	}
}

// runLane answers one lane's asks in turn until the connection closes, and
// then lets go of what the lane held.
func (c *Conn) runLane(l lane, in chan frame) {
	c.end.enter(l)
	defer c.end.leave(l)
	for {
		select {
		case f := <-in:
			body, err := asks[f.kind].serve(c.end, c, f.body)
			if f.id != 0 {
				c.answer(f.id, body, err)
			}
		case <-c.done:
			return
		}
	}
}

func (c *Conn) answer(id uint32, body []byte, err error) {
	kind := answerOK
	if err != nil {
		kind, body = answerError, errorBody(err)
	}
	if c.write(kind, id, body) != nil {
		c.Close()
	}
}

// ask asks the far end and waits for its answer, Limit and wait at most. One
// not answered in time closes the connection.
func (c *Conn) ask(kind byte, body []byte, wait time.Duration) ([]byte, error) {
	if c == nil {
		return nil, wire.ErrNobodySignedIn
	}
	w := make(chan answer, 1)
	c.mu.Lock()
	c.next++
	if c.next == 0 {
		c.next++
	}
	id := c.next
	c.waiting[id] = w
	c.mu.Unlock()
	if err := c.write(kind, id, body); err != nil {
		c.Close()
		return nil, err
	}
	timer := time.NewTimer(Limit + wait)
	defer timer.Stop()
	select {
	case a := <-w:
		return a.body, a.err
	case <-c.done:
		return nil, errClosed
	case <-timer.C:
		c.Close()
		return nil, errLate
	}
}

// tell says something unasked.
func (c *Conn) tell(kind byte, body []byte) error { return c.write(kind, 0, body) }

// write writes one frame, Limit at most: a far end that stopped reading holds
// it no longer, nor anything queued behind it.
func (c *Conn) write(kind byte, id uint32, body []byte) error {
	frame := make([]byte, 9, 9+len(body))
	frame[0] = kind
	binary.BigEndian.PutUint32(frame[1:], id)
	binary.BigEndian.PutUint32(frame[5:], uint32(len(body)))
	frame = append(frame, body...)
	c.writing.Lock()
	defer c.writing.Unlock()
	c.conn.SetWriteDeadline(time.Now().Add(Limit))
	defer c.conn.SetWriteDeadline(time.Time{})
	_, err := c.conn.Write(frame)
	return err
}

// Close closes the connection; every ask waiting on it fails.
func (c *Conn) Close() {
	c.once.Do(func() {
		close(c.done)
		c.conn.Close()
	})
}

// Done is closed once the connection has.
func (c *Conn) Done() <-chan struct{} { return c.done }

func readFrame(reader io.Reader) (frame, error) {
	header := make([]byte, 9)
	if _, err := io.ReadFull(reader, header); err != nil {
		return frame{}, err
	}
	length := binary.BigEndian.Uint32(header[5:])
	if length > frameCap {
		return frame{}, errors.New("that is too much to be a frame")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(reader, body); err != nil {
		return frame{}, err
	}
	return frame{kind: header[0], id: binary.BigEndian.Uint32(header[1:]), body: body}, nil
}

// errorBody is how an error crosses: its code, a zero byte and its words, or
// its words alone when it has no code.
func errorBody(err error) []byte {
	if code := wire.CodeOf(err); code != "" {
		return []byte(string(code) + "\x00" + err.Error())
	}
	return []byte(err.Error())
}

// linkError is an error read off a link: coded again where it came with a
// code, which errors.Is then matches against its sentinel.
func linkError(body string) error {
	if code, words, coded := strings.Cut(body, "\x00"); coded {
		return wire.Coded(wire.Code(code), words)
	}
	return errors.New(body)
}

// ---- the greeting ----

// greet reads the line a link opens with: what the copy offers.
func greet(conn net.Conn) (*bufio.Reader, []string, bool) {
	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, nil, false
	}
	return reader, strings.Fields(line), true
}

func offers(said []string, offer string) bool {
	for _, s := range said {
		if s == offer {
			return true
		}
	}
	return false
}
