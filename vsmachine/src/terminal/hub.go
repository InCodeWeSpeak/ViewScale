package terminal

// ---- one session, shared ---- A Hub is one session shared by every channel
// on it: a Device's shell, an SSH Jump Device's login, a Web Jump Device's page
// or an RDP Jump Device's desktop.
// Whoever connects joins the one that runs, sees what it shows now and
// everything after, and types into it; nobody has a session of their own.

import (
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/hinshun/vt10x"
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

// Sized is a terminal Session that knows its size, so the screen kept for
// it is drawn at the size the far end draws at.
type Sized interface {
	Size() (cols, rows int)
}

// The size a screen is kept at for a session that does not say its own.
const (
	screenCols = 80
	screenRows = 24
)

// replayMost is how much of a terminal a viewer joining is sent, so it sees
// the screen as it stands rather than a blank one.
const replayMost = 64 << 10

// Hub is one shared session and who is on it.
type Hub struct {
	// Pictures is a page: what it shows is whole pictures, and a viewer joining
	// needs only the last one. Otherwise it is a terminal's bytes.
	Pictures bool
	// Alone is how long the session runs with nobody on it before it ends
	// itself, zero for never.
	Alone time.Duration

	starting sync.Mutex
	mu       sync.Mutex
	session  Session
	viewers  map[string]viewer
	replay   []byte
	// screen is a terminal's output drawn as a terminal draws it: what is on
	// it now, as a person sees it, without what scrolled off or was cleared.
	// partial is the start of a character the output has not finished yet.
	screen  vt10x.Terminal
	partial []byte
	// alone is the wait for somebody to join, while the session runs with
	// nobody on it; aloneTurn tells a wait stopped since from the live one.
	alone     *time.Timer
	aloneTurn uint64
	// taps are handed the output as it comes, without being on the session:
	// a command run for an agent waiting for its end.
	taps    map[uint64]func([]byte)
	lastTap uint64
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
	h.notAlone()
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
	h.mu.Lock()
	h.replay, h.screen, h.partial = nil, nil, nil
	if !h.Pictures {
		h.screen = vt10x.New(vt10x.WithSize(screenCols, screenRows))
	}
	h.mu.Unlock()
	var made Session
	session, err := start(h.shown(&made), h.gone(&made))
	if err != nil {
		return err
	}
	h.mu.Lock()
	made, h.session = session, session
	h.fit()
	if len(h.viewers) == 0 {
		h.aloneSince()
	}
	h.mu.Unlock()
	return nil
}

// aloneSince starts the wait for somebody to join, with h.mu held: run out,
// the session ends, as if the far end had ended it, and the next to join
// starts another.
func (h *Hub) aloneSince() {
	h.notAlone()
	if h.Alone <= 0 || h.session == nil {
		return
	}
	turn, session := h.aloneTurn, h.session
	h.alone = time.AfterFunc(h.Alone, func() {
		h.mu.Lock()
		if turn != h.aloneTurn || h.session != session || len(h.viewers) > 0 {
			h.mu.Unlock()
			return
		}
		h.mu.Unlock()
		h.Close(wire.ErrDisconnected)
	})
}

// notAlone stops the wait, with h.mu held.
func (h *Hub) notAlone() {
	h.aloneTurn++
	if h.alone != nil {
		h.alone.Stop()
		h.alone = nil
	}
}

// fit sizes the screen to the session's, with h.mu held.
func (h *Hub) fit() {
	if sized, ok := h.session.(Sized); ok && h.screen != nil {
		if cols, rows := sized.Size(); cols > 0 && rows > 0 {
			h.screen.Resize(cols, rows)
		}
	}
}

// draw puts b on the screen, holding back a character b ends partway
// through until the rest of it comes, with h.mu held.
func (h *Hub) draw(b []byte) {
	if h.screen == nil {
		return
	}
	b = append(h.partial, b...)
	h.partial = nil
	// A character is at most 4 bytes: look back that far for one not finished.
	for back := 1; back <= 3 && back <= len(b); back++ {
		at := len(b) - back
		if utf8.RuneStart(b[at]) {
			if !utf8.FullRune(b[at:]) {
				h.partial = append([]byte(nil), b[at:]...)
				b = b[:at]
			}
			break
		}
	}
	h.screen.Write(b)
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
			h.draw(b)
			h.replay = append(h.replay, b...)
			if over := len(h.replay) - replayMost; over > 0 {
				h.replay = append(h.replay[:0], h.replay[over:]...)
			}
		}
		for _, tap := range h.taps {
			tap(b)
		}
		var dropped []viewer
		for id, v := range h.viewers {
			if v.send(append([]byte(nil), b...)) != nil {
				delete(h.viewers, id)
				dropped = append(dropped, v)
			}
		}
		if len(dropped) > 0 && len(h.viewers) == 0 {
			h.aloneSince()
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
		h.session, h.replay, h.screen, h.partial = nil, nil, nil, nil
		h.notAlone()
		viewers := h.viewers
		h.viewers = nil
		h.mu.Unlock()
		for _, v := range viewers {
			v.ended(why)
		}
	}
}

// Leave takes id off the session, which goes on with nobody on it: a shell,
// a login, a page or a desktop stays as it was left, signed in, until Clear
// session or the far end ends it, as a computer left unlocked does; a session
// with Alone set ends after that long with nobody on it.
func (h *Hub) Leave(id string) {
	h.mu.Lock()
	delete(h.viewers, id)
	if len(h.viewers) == 0 {
		h.aloneSince()
	}
	h.mu.Unlock()
}

// Close ends the session for everybody on it, saying why.
func (h *Hub) Close(why error) {
	h.mu.Lock()
	closing, viewers := h.session, h.viewers
	h.session, h.replay, h.viewers, h.screen, h.partial = nil, nil, nil, nil, nil
	h.notAlone()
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

// Resize is the size the last one to say so has, the screen kept with it.
func (h *Hub) Resize(cols, rows int) {
	h.mu.Lock()
	s := h.session
	h.mu.Unlock()
	if s == nil {
		return
	}
	s.Resize(cols, rows)
	h.mu.Lock()
	if h.session == s {
		h.fit()
	}
	h.mu.Unlock()
}

// Tap hands tap the output from now on, until untap. tap is called with the
// Hub's lock held, so it only keeps what it is given.
func (h *Hub) Tap(tap func([]byte)) (untap func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.taps == nil {
		h.taps = map[uint64]func([]byte){}
	}
	h.lastTap++
	id := h.lastTap
	h.taps[id] = tap
	return func() {
		h.mu.Lock()
		delete(h.taps, id)
		h.mu.Unlock()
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

// Text is what is on the terminal's screen now, as text: what an agent reads,
// as a person reads the screen, and nothing that scrolled off it or was
// cleared. Each row loses the blanks it ends in, the screen the empty rows
// it ends in. A page's or a desktop's is nothing.
func (h *Hub) Text() string {
	h.mu.Lock()
	screen := h.screen
	h.mu.Unlock()
	if screen == nil {
		return ""
	}
	rows := strings.Split(screen.String(), "\n")
	for i, row := range rows {
		rows[i] = strings.TrimRight(row, " \x00")
	}
	for len(rows) > 0 && rows[len(rows)-1] == "" {
		rows = rows[:len(rows)-1]
	}
	return strings.Join(rows, "\n")
}

// Plain is a terminal's bytes with what it acts on taken out, carriage returns
// and backspaces applied: a rough reading of output as it streams, not the
// screen (Text).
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
