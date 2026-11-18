// Package desktop is whatever reaches the screen, the keys, the clipboard and
// the sound of the OS session being drawn: this process's own session, or,
// for the computer's service, the one a helper it started is in. Nothing
// outside it knows which. Every handle looks the helper up again at each use,
// so a sign-out or a switch of user, which replaces the helper, never leaves
// a handle on the one that went.
package desktop

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"encoding/binary"
	"encoding/json"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
)

// Helper is the copy a service reaches the session through, as its links are
// now: nil while nobody is there to answer.
type Helper interface {
	Frames() *bridge.Link
	Input() *bridge.Link
	Sound() *bridge.Link
	// Opened is told what the copy answered when asked to open the screen.
	Opened(err error)
	// Changed is closed the next time the links change.
	Changed() <-chan struct{}
}

// Desktop is the session being drawn, as this process reaches it. The zero
// value is this process's own session, reached directly.
type Desktop struct {
	role   role.Role
	helper Helper
}

// New is the desktop a process in role r reaches, through helper when it has
// one.
func New(r role.Role, helper Helper) Desktop { return Desktop{role: r, helper: helper} }

// none is the helper of a process that has none: nothing is ever linked.
type none struct{}

func (none) Frames() *bridge.Link     { return nil }
func (none) Input() *bridge.Link      { return nil }
func (none) Sound() *bridge.Link      { return nil }
func (none) Opened(error)             {}
func (none) Changed() <-chan struct{} { return nil }

func (d Desktop) links() Helper {
	if d.helper == nil {
		return none{}
	}
	return d.helper
}

// SessionChanged is closed the next time the session being drawn is reached
// another way: a helper linked, or gone. Anything opened before it is stale.
// Nil, which never closes, for a process with no helper.
func (d Desktop) SessionChanged() <-chan struct{} { return d.links().Changed() }

// ---- the screen, through a helper ----

// OpenAsk is the frames link's open, and OpenReply its answer.
type OpenAsk struct {
	Quality int `json:"quality"`
	// Which screen, said again every time the capture opens rather than held
	// by the helper between opens.
	Screen string `json:"screen,omitempty"`
}

type OpenReply struct {
	Width  int `json:"width"`
	Height int `json:"height"`
	// Asleep is a screen opened with nobody drawing it: the size still holds
	// and the service says "Screen asleep." instead of stopping.
	Asleep bool `json:"asleep,omitempty"`
}

// TileList is tiles by number as they cross the link, either way: a byte that
// is 1 for every tile, then each number in two bytes.
func TileList(tiles []int, whole bool) []byte {
	out := make([]byte, 1, 1+2*len(tiles))
	if whole {
		out[0] = 1
	}
	for _, t := range tiles {
		out = binary.BigEndian.AppendUint16(out, uint16(t))
	}
	return out
}

func ReadTileList(raw []byte) (tiles []int, whole bool) {
	if len(raw) == 0 {
		return nil, false
	}
	for at := 1; at+2 <= len(raw); at += 2 {
		tiles = append(tiles, int(binary.BigEndian.Uint16(raw[at:])))
	}
	return tiles, raw[0] == 1
}

// LinkedCapturer is the service's screen, asked of the helper in the session
// being drawn. It is opened on that helper's frames link and looks the link up
// again at every use: once another helper has replaced it -- a sign-out, a
// switch of user -- the capture is closed, Screen closed., and the next one
// opens on the new helper rather than ask the one that went.
type LinkedCapturer struct {
	helper Helper
	opened *bridge.Link
}

func linkCapturer(h Helper) (screen.Capturer, error) {
	link := h.Frames()
	if link == nil {
		return nil, wire.NobodySignedIn("Screen")
	}
	return &LinkedCapturer{helper: h, opened: link}, nil
}

// link is the frames link, while it is still the one this was opened on.
func (c *LinkedCapturer) link() (*bridge.Link, error) {
	if now := c.helper.Frames(); now != c.opened || now == nil {
		return nil, bridge.ErrAccessLost
	}
	return c.opened, nil
}

func (c *LinkedCapturer) Open(quality int) (int, int, error) {
	raw, err := json.Marshal(OpenAsk{Quality: quality, Screen: screen.ChosenScreen()})
	if err != nil {
		return 0, 0, err
	}
	link, err := c.link()
	if err != nil {
		return 0, 0, err
	}
	// An open grabs the whole screen besides, and is given as long again.
	answer, err := link.ExchangeWithin(bridge.AskOpen, raw, screen.GrabLimit)
	c.helper.Opened(err)
	if err != nil {
		return 0, 0, err
	}
	var reply OpenReply
	if err := json.Unmarshal(answer, &reply); err != nil {
		return 0, 0, err
	}
	if reply.Asleep {
		return reply.Width, reply.Height, bridge.ErrNotDrawn
	}
	return reply.Width, reply.Height, nil
}

func (c *LinkedCapturer) Next() ([]int, bool, error) {
	link, err := c.link()
	if err != nil {
		return nil, false, err
	}
	answer, err := link.Exchange(bridge.AskNext, nil)
	if err != nil {
		return nil, false, err
	}
	changed, whole := ReadTileList(answer)
	return changed, whole, nil
}

func (c *LinkedCapturer) Picture(tiles []int, whole bool) ([]byte, error) {
	link, err := c.link()
	if err != nil {
		return nil, err
	}
	return link.Exchange(bridge.AskPicture, TileList(tiles, whole))
}

// Close asks the helper it was opened on to let its capture go, unless that
// helper has gone.
func (c *LinkedCapturer) Close() {
	if link, err := c.link(); err == nil {
		link.Exchange(bridge.AskClose, nil)
	}
}

// ---- the keys and the clipboard, through a helper ----

// linkedInjector holds no link of its own. Signing out ends the copy in that
// session and the next session's copy links on one of its own, so the link is
// looked up on every use: one kept from when the screen first started sends
// every key after a sign-out into a closed connection. The copy's pointer and
// keyboard are every channel's, so closing one of these closes nothing there:
// it lets go of what this one's input left held.
type linkedInjector struct {
	helper Helper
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
// waits come to on top of the link's own limit.
func (i *linkedInjector) send(events []wire.InputEvent) error {
	if len(events) == 0 {
		return nil
	}
	raw, err := json.Marshal(events)
	if err != nil {
		return err
	}
	_, err = i.helper.Input().ExchangeWithin(bridge.AskInject, raw, waitsIn(events))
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

// ClipboardTyped is the copy's answer when it typed the text rather than put
// it on the clipboard.
const ClipboardTyped = "typed"

// clipboardToSession puts text on the clipboard of the session the copy is
// in, for the same reason reading one has to be asked for there; typed is
// whether the copy typed it instead.
func clipboardToSession(h Helper, text string) (typed bool, err error) {
	answer, err := h.Input().Exchange(bridge.AskSetClipboard, []byte(text))
	return string(answer) == ClipboardTyped, err
}

// clipboardFromSession asks the copy for its session's clipboard: the
// service's own is another session's, or none.
func clipboardFromSession(h Helper) (string, error) {
	answer, err := h.Input().Exchange(bridge.AskClipboard, nil)
	if err != nil {
		return "", err
	}
	return string(answer), nil
}
