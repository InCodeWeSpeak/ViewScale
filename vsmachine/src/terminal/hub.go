package terminal

// ---- one session, shared ---- A Hub is one session shared by every channel
// on it: a Device's shell, an SSH Jump Device's login, a Web Jump Device's page
// or an RDP Jump Device's desktop.
// Whoever connects joins the one that runs, sees what it shows now and
// everything after, and types into it; nobody has a session of their own.

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"regexp"
	"strings"
	"sync"
)

// Session is what a Hub shares.
type Session interface {
	// Write sends what was typed.
	Write(b []byte) error
	// Resize says the new size: a terminal's columns and rows, a page's pixels.
	Resize(cols, rows int)
	// Close ends it.
	Close()
}

// Start opens a Session. What it shows is handed to out; gone is called once,
// with why, when it ends by any means but Close.
type Start func(out func([]byte), gone func(why error)) (Session, error)

// replayMost is how much of a terminal a viewer joining is sent, so it sees
// the screen as it stands rather than a blank one.
const replayMost = 64 << 10

// Hub is one shared session and who is on it.
type Hub struct {
	// Pictures is a page: what it shows is whole pictures, and a viewer joining
	// needs only the last one. Otherwise it is a terminal's bytes.
	Pictures bool
	// Kept is a session that goes on with nobody on it: a shell or an SSH
	// login stays signed in until somebody signs out, as a computer left
	// unlocked does. A page that is not Kept is closed when the last viewer
	// leaves.
	Kept bool

	starting sync.Mutex
	mu       sync.Mutex
	session  Session
	viewers  map[string]viewer
	replay   []byte
}

type viewer struct {
	send  func([]byte) error
	ended func(why error)
}

// Live is whether a session runs.
func (h *Hub) Live() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.session != nil
}

// Join puts id on the session, starting it with start when none runs, and
// sends it what the session shows now. ended is called once if the session
// ends while id is on it.
func (h *Hub) Join(id string, send func([]byte) error, ended func(error), start Start) error {
	if err := h.ensure(start); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.session == nil {
		return wire.ErrDisconnected
	}
	if h.viewers == nil {
		h.viewers = map[string]viewer{}
	}
	h.viewers[id] = viewer{send: send, ended: ended}
	if len(h.replay) > 0 {
		send(append([]byte(nil), h.replay...))
	}
	return nil
}

// Ensure starts the session when none runs, with nobody on it.
func (h *Hub) Ensure(start Start) error { return h.ensure(start) }

func (h *Hub) ensure(start Start) error {
	h.starting.Lock()
	defer h.starting.Unlock()
	if h.Live() {
		return nil
	}
	var made Session
	session, err := start(h.shown(&made), h.gone(&made))
	if err != nil {
		return err
	}
	h.mu.Lock()
	made, h.session, h.replay = session, session, nil
	h.mu.Unlock()
	return nil
}

// shown is the session's output: kept for whoever joins next, and sent to
// everybody on it. A viewer that cannot take it is let go.
func (h *Hub) shown(made *Session) func([]byte) {
	return func(b []byte) {
		h.mu.Lock()
		if *made != nil && h.session != *made {
			h.mu.Unlock()
			return
		}
		if h.Pictures {
			h.replay = append(h.replay[:0], b...)
		} else {
			h.replay = append(h.replay, b...)
			if over := len(h.replay) - replayMost; over > 0 {
				h.replay = append(h.replay[:0], h.replay[over:]...)
			}
		}
		var dropped []viewer
		for id, v := range h.viewers {
			if v.send(append([]byte(nil), b...)) != nil {
				delete(h.viewers, id)
				dropped = append(dropped, v)
			}
		}
		h.mu.Unlock()
		for _, v := range dropped {
			v.ended(wire.ErrDisconnected)
		}
	}
}

// gone is the session ending by itself: everybody on it is told, and the next
// to join starts another.
func (h *Hub) gone(made *Session) func(error) {
	return func(why error) {
		h.mu.Lock()
		if *made != nil && h.session != *made {
			h.mu.Unlock()
			return
		}
		h.session, h.replay = nil, nil
		viewers := h.viewers
		h.viewers = nil
		h.mu.Unlock()
		for _, v := range viewers {
			v.ended(why)
		}
	}
}

// Leave takes id off the session. The last viewer leaving closes a session
// that is not Kept.
func (h *Hub) Leave(id string) {
	h.mu.Lock()
	delete(h.viewers, id)
	var closing Session
	if len(h.viewers) == 0 && !h.Kept {
		closing, h.session, h.replay = h.session, nil, nil
	}
	h.mu.Unlock()
	if closing != nil {
		closing.Close()
	}
}

// Close ends the session for everybody on it, saying why.
func (h *Hub) Close(why error) {
	h.mu.Lock()
	closing, viewers := h.session, h.viewers
	h.session, h.replay, h.viewers = nil, nil, nil
	h.mu.Unlock()
	if closing != nil {
		closing.Close()
	}
	for _, v := range viewers {
		v.ended(why)
	}
}

// Write is what somebody typed.
func (h *Hub) Write(b []byte) error {
	h.mu.Lock()
	s := h.session
	h.mu.Unlock()
	if s == nil {
		return wire.ErrDisconnected
	}
	return s.Write(b)
}

// Resize is the size the last one to say so has.
func (h *Hub) Resize(cols, rows int) {
	h.mu.Lock()
	s := h.session
	h.mu.Unlock()
	if s != nil {
		s.Resize(cols, rows)
	}
}

// Session is what runs, or nil: for what only one kind of session does.
func (h *Hub) Session() Session {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.session
}

// The sequences a terminal acts on rather than shows: a CSI, an OSC ended by
// BEL or ST, and the two-byte escapes.
var escapes = regexp.MustCompile("\x1b\\[[0-9;?<=>!]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(\x07|\x1b\\\\)|\x1b[@-Z\\\\-_]|\x1b[()][0-9A-Za-z]")

// Picture is a page's or a desktop's last picture, nil for none or for a
// terminal.
func (h *Hub) Picture() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.Pictures {
		return nil
	}
	return append([]byte(nil), h.replay...)
}

// Text is what the terminal holds, as text: what an agent reads, as a person
// reads the screen. A page's or a desktop's is nothing.
func (h *Hub) Text() string {
	h.mu.Lock()
	raw := string(h.replay)
	pictures := h.Pictures
	h.mu.Unlock()
	if pictures {
		return ""
	}
	return Plain(raw)
}

// Plain is a terminal's bytes with what it acts on taken out, carriage returns
// and backspaces applied.
func Plain(raw string) string {
	raw = escapes.ReplaceAllString(raw, "")
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for i, line := range lines {
		// A carriage return starts the line over; what came after it is the line.
		if at := strings.LastIndexByte(line, '\r'); at >= 0 {
			line = line[at+1:]
		}
		var b []rune
		for _, r := range line {
			switch {
			case r == '\b':
				if len(b) > 0 {
					b = b[:len(b)-1]
				}
			case r == '\t' || r >= ' ':
				b = append(b, r)
			}
		}
		lines[i] = string(b)
	}
	return strings.Join(lines, "\n")
}
