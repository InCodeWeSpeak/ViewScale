package helper

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/screen"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/sound"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
)

// ---- the session, through the copy ---- Remote is the session being drawn
// as the computer's service reaches it: through the copy it started there. It
// looks the copy up again at every use, so a sign-out or a switch of user,
// which replaces the copy, never leaves a handle on the one that went.
type Remote struct{ s *Supervisor }

// SessionChanged is closed the next time a copy offering the screen links, or
// goes.
func (r Remote) SessionChanged() <-chan struct{} { return r.s.moved.next() }

func (Remote) Secure() bool { return false }

// LinkedCapturer is the screen, asked of the copy it was opened on. Once
// another copy has replaced that one the capture is closed, Screen closed.,
// and the next one opens on the new copy rather than ask the one that went.
type LinkedCapturer struct {
	s      *Supervisor
	opened *Conn
	// drawn is an open answered: until then nothing has been drawn on the
	// copy, and one replaced under the open is followed to the next.
	drawn bool
}

func (r Remote) linkCapturer() (screen.Capturer, error) {
	c := r.s.screenConn()
	if c == nil {
		return nil, wire.NobodySignedIn("Screen")
	}
	return &LinkedCapturer{s: r.s, opened: c}, nil
}

// conn is the copy's connection, while it is still the one this was opened
// on.
func (c *LinkedCapturer) conn() (*Conn, error) {
	if now := c.s.screenConn(); now != c.opened || now == nil {
		return nil, wire.ErrAccessLost
	}
	return c.opened, nil
}

// switchWait is the most an open waits for the next copy: well inside the
// open's own limit, twice screen.GrabLimit, so the open there still fits.
const switchWait = 3 * time.Second

// Open opens the screen on the copy. A copy replaced before anything was
// drawn on it -- a switch of user or a sign-out under the first open -- is no
// capture closing: the open waits for the next copy, up to switchWait, and
// opens there, or says nobody is signed in yet.
func (c *LinkedCapturer) Open(quality int) (int, int, error) {
	deadline := time.Now().Add(switchWait)
	for {
		width, height, err := c.open(quality)
		if c.drawn || !errors.Is(err, wire.ErrAccessLost) {
			return width, height, err
		}
		failed := c.opened
		for {
			moved := c.s.moved.next()
			if next := c.s.screenConn(); next != nil && next != failed {
				c.opened = next
				break
			}
			select {
			case <-moved:
				continue
			case <-time.After(time.Until(deadline)):
			}
			// No copy took its place in time: the session is still ending,
			// and the screen is asked for again once one has.
			return 0, 0, wire.NobodySignedIn("Screen")
		}
	}
}

func (c *LinkedCapturer) open(quality int) (int, int, error) {
	raw, err := json.Marshal(OpenAsk{Quality: quality, Screen: screen.ChosenScreen()})
	if err != nil {
		return 0, 0, err
	}
	conn, err := c.conn()
	if err != nil {
		return 0, 0, err
	}
	// An open grabs the whole screen besides, and is given as long again.
	answer, err := conn.ask(askOpen, raw, screen.GrabLimit)
	c.s.opened(err)
	if err != nil {
		return 0, 0, lost(err)
	}
	var reply OpenReply
	if err := json.Unmarshal(answer, &reply); err != nil {
		return 0, 0, err
	}
	c.drawn = true
	if reply.Asleep {
		return reply.Width, reply.Height, wire.ErrNotDrawn
	}
	return reply.Width, reply.Height, nil
}

func (c *LinkedCapturer) Next() ([]int, bool, error) {
	conn, err := c.conn()
	if err != nil {
		return nil, false, err
	}
	answer, err := conn.ask(askNext, nil, 0)
	if err != nil {
		return nil, false, lost(err)
	}
	changed, whole := ReadTileList(answer)
	return changed, whole, nil
}

func (c *LinkedCapturer) Picture(tiles []int, whole bool) ([]byte, error) {
	conn, err := c.conn()
	if err != nil {
		return nil, err
	}
	answer, err := conn.ask(askPicture, TileList(tiles, whole), 0)
	return answer, lost(err)
}

// lost is the copy's connection closing under an ask as the capture closing:
// its session ended, a sign-out or a switch of user, and the screen opens
// again on whatever the seat shows next.
func lost(err error) error {
	if errors.Is(err, errClosed) {
		return wire.ErrAccessLost
	}
	return err
}

// Close asks the copy it was opened on to let its capture go, unless that copy
// has gone.
func (c *LinkedCapturer) Close() {
	if conn, err := c.conn(); err == nil {
		conn.ask(askClose, nil, 0)
	}
}

// linkedInjector holds no connection of its own: signing out ends the copy in
// that session and the next session's copy links on one of its own, so it is
// looked up on every use. The copy's pointer and keyboard are every channel's,
// so closing one of these closes nothing there: it lets go of what this one's
// input left held.
type linkedInjector struct {
	s      *Supervisor
	mu     sync.Mutex
	held   input.HeldInput
	closed bool
}

// Inject sends the events to the copy, but whatever this system raises in the
// service itself (RaiseSecureAttention).
func (i *linkedInjector) Inject(events []wire.InputEvent) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return input.ErrInputClosed
	}
	pass, raised := input.RaiseSecureAttention(events)
	i.held.Note(pass)
	if err := i.send(pass); err != nil {
		return err
	}
	return raised
}

func (i *linkedInjector) Close() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return
	}
	i.closed = true
	i.held.LetGo(i.send)
}

// send hands events to the copy's pointer and keyboard, given as long as their
// waits come to on top of the ask's own limit.
func (i *linkedInjector) send(events []wire.InputEvent) error {
	if len(events) == 0 {
		return nil
	}
	raw, err := json.Marshal(events)
	if err != nil {
		return err
	}
	_, err = i.s.screenConn().ask(askInject, raw, waitsIn(events))
	return err
}

// waitsIn is how long a list of events pauses, as drive pauses it.
func waitsIn(events []wire.InputEvent) time.Duration {
	ms := 0
	for _, e := range events {
		if e.Type == "wait" {
			ms += wire.Clamp(e.MS, 0, input.MaxInputWaitMS-ms)
		}
	}
	return time.Duration(ms) * time.Millisecond
}

// clipboardToSession puts text on the clipboard of the session the copy is
// in; typed is whether the copy typed it instead.
func clipboardToSession(c *Conn, text string) (typed bool, err error) {
	answer, err := c.ask(askSetClipboard, []byte(text), 0)
	return string(answer) == ClipboardTyped, err
}

// clipboardFromSession asks the copy for its session's clipboard: the
// service's own is another session's, or none.
func clipboardFromSession(c *Conn) (string, error) {
	answer, err := c.ask(askClipboard, nil, 0)
	if err != nil {
		return "", err
	}
	return string(answer), nil
}

// readScreenFromSession asks the copy for its session's accessibility tree.
func readScreenFromSession(c *Conn) (wire.ScreenReadResult, error) {
	if c == nil {
		return wire.ScreenReadResult{}, wire.NobodySignedIn("Screen read")
	}
	answer, err := c.ask(askReadScreen, nil, screen.ReadLimit)
	if err != nil {
		return wire.ScreenReadResult{}, err
	}
	var out wire.ScreenReadResult
	if err := json.Unmarshal(answer, &out); err != nil {
		return wire.ScreenReadResult{}, err
	}
	if out.Elements == nil {
		out.Elements = []wire.ScreenElement{}
	}
	return out, nil
}

// linkedSound is the session's sound, read from the copy a little at a time.
type linkedSound struct{ conn *Conn }

func soundFrom(c *Conn) (sound.Source, error) {
	if c == nil {
		return nil, wire.NobodySignedIn("Audio")
	}
	if _, err := c.ask(askSoundOpen, nil, 0); err != nil {
		return nil, err
	}
	return &linkedSound{conn: c}, nil
}

// Read waits for some sound: the copy waits a moment for it each ask.
func (s *linkedSound) Read(ctx context.Context) ([]int16, error) {
	for {
		answer, err := s.conn.ask(askSoundRead, nil, 0)
		if err != nil {
			return nil, err
		}
		if len(answer) >= 2 {
			out := make([]int16, len(answer)/2)
			for i := range out {
				out[i] = int16(binary.LittleEndian.Uint16(answer[i*2:]))
			}
			return out, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
}

func (s *linkedSound) Close() { s.conn.ask(askSoundClose, nil, 0) }
