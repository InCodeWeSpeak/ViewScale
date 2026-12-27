// Package viewing is the Screen on a channel. It owns the one capture of this
// computer's screen and the one of its sound, which everybody watching
// shares, and each channel's seat at them: whether it watches and listens,
// whether it drives, and the pointer and keyboard made for it to drive with.
// The Screen of a Web or RDP Jump Device is its page or remote desktop, which
// a seat for one shows and drives instead. A person's page, an agent's look
// and a Jump Device's page take the same one path to start the screen, to
// drive it, and to use the clipboard.
package viewing

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/gate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/screen"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/sound"
)

// Viewing is the screen and the sound of this computer, as every channel
// reaches them. The Policy is read in the gate, for what is held to it as it
// is used.
type Viewing struct {
	desktop desktop.Desktop
	gate    *gate.Gate
	screens *screen.Screens
	sound   *sound.Sound
}

func New(d desktop.Desktop, g *gate.Gate) *Viewing {
	return &Viewing{desktop: d, gate: g, screens: screen.NewScreens(d), sound: sound.New(d.Sound)}
}

// Page is what a Web Jump Device's page or an RDP Jump Device's desktop does
// for the Screen beyond showing.
type Page interface {
	Pointer() input.Injector
	Selected() (string, error)
	Paste(text string)
	Elements() (wire.ScreenReadResult, error)
}

// OnPage is a channel's place on a Web Jump Device's page or an RDP Jump
// Device's desktop: opened as the Screen starts, left as it stops, and the
// page itself while the channel is on it and its Jump Device allows it, nil
// otherwise.
type OnPage interface {
	Open(p wire.ScreenStartParams, done func(error))
	Leave()
	Page() Page
}

// Seat is one channel at the Screen.
type Seat struct {
	client   wire.Client
	audience wire.Audience
	// sealed is a channel with somebody at the far end to hear the sound.
	sealed bool
	// page is the Jump Device's page this seat is for, nil for this computer.
	page     OnPage
	view     *screen.Viewer
	listener *sound.Listener

	mu sync.Mutex
	// Whether it drives the screen, the pointer and keyboard made for it, and
	// whether the channel has closed, after which none is kept.
	input    bool
	injector input.Injector
	closed   bool
	// Whether it has ever watched and listened: the log says so the first
	// time, not at every pause and resume.
	viewed, listened bool
}

// first is whether this is the first time, and marks it so.
func (s *Seat) first(done *bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	was := *done
	*done = true
	return !was
}

// Seat is a channel's seat, watching nothing yet: at this computer's screen,
// or, given a page, at a Jump Device's page.
func (v *Viewing) Seat(client wire.Client, audience wire.Audience, sealed bool, page OnPage) *Seat {
	return &Seat{client: client, audience: audience, sealed: sealed, page: page,
		view: screen.NewViewer(client), listener: sound.NewListener(client)}
}

// Taken when a request is outside the clamped ranges: 1-20 frames a second,
// quality 20-90.
const (
	defaultFPS     = 10
	defaultQuality = 60
)

func within(value, low, high, fallback int) int {
	if value < low || value > high {
		return fallback
	}
	return value
}

// ---- starting the screen ----

// Start is a channel asking for the screen, or asking for it again with other
// settings, once Screen View lets it. On this computer it drives the screen
// from the start only where Screen Control stands allowed already; otherwise
// Control is asked for when it is turned on (Control). On a Web or RDP Jump
// Device the channel joins its one page or desktop, opened at the size asked
// for (wire.PageSize), and Control comes with it: the Jump Device's own level is all
// there is. The reply goes ahead of the first picture.
func (v *Viewing) Start(s *Seat, p wire.ScreenStartParams, reply wire.Reply) {
	if s.page != nil {
		s.page.Open(p, func(err error) {
			if err != nil {
				reply(nil, err)
				return
			}
			w, h := wire.PageSize(p.Width, p.Height)
			reply(wire.ScreenStartedParams{Width: w, Height: h, Input: true}, nil)
		})
		return
	}
	if v.desktop.None() {
		reply(nil, wire.RefusedBy(screen.ErrNoDesktop))
		return
	}
	fps := within(p.FPS, 1, 20, defaultFPS)
	if !s.driving() && v.gate.Standing(s.audience, wire.KindScreenControl) == wire.LevelAllow {
		v.giveControl(s)
	}
	// The reply goes from inside the capture's lock, so it is ahead of the first
	// picture, and the note after it lands on a screen the page has opened.
	err := v.watch(s, within(p.Quality, 20, 90, defaultQuality), fps, func(width, height int, drawn bool) {
		reply(wire.ScreenStartedParams{Width: width, Height: height, FPS: fps, Input: s.driving()}, nil)
		if !drawn {
			s.client.SayNow("channel.status", wire.ChannelStatusParams{Note: wire.ErrNotDrawn.Error()})
		}
	})
	if err != nil {
		reply(nil, wire.UnavailableBy(err))
	}
}

// watch puts the seat on the one capture, however many are watching it,
// which every start of this computer's screen comes to: a person's, and an
// agent's look.
func (v *Viewing) watch(s *Seat, quality, fps int, started func(width, height int, drawn bool)) error {
	if err := v.screens.Watch(s.view, quality, fps, started); err != nil {
		return err
	}
	if s.first(&s.viewed) {
		audit.Line(s.client.Who(), "Started viewing the screen.")
	}
	return nil
}

// Stop is the screen stopped by the channel: this computer's left to whoever
// else watches it, or the Jump Device's page left.
func (v *Viewing) Stop(s *Seat) {
	if s.page != nil {
		s.page.Leave()
		return
	}
	v.screens.End(s.view, nil, false)
}

// Ask is more pictures asked for, and Full the whole screen: the next picture
// is all of it, and goes even with no ask open. A page sends every picture it
// has, so neither asks for anything there.
func (v *Viewing) Ask(s *Seat, n int) {
	if s.page == nil {
		s.view.Ask(n)
	}
}

func (v *Viewing) Full(s *Seat) {
	if s.page == nil {
		s.view.Full()
	}
}

// ---- driving it ----

// driving is whether the seat drives the screen.
func (s *Seat) driving() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.input
}

// Hold has the seat keep this pointer and keyboard, to drive with while it
// has Control. A seat closed already, or holding one already, lets this one
// go and answers false.
func (s *Seat) Hold(injector input.Injector) bool {
	s.mu.Lock()
	held := !s.closed && s.injector == nil
	if held {
		s.injector, injector = injector, nil
	}
	s.mu.Unlock()
	if injector != nil {
		injector.Close()
	}
	return held
}

// giveControl lets the seat drive the screen: input taken, and a pointer and
// keyboard made for it. One that cannot be made leaves it without.
func (v *Viewing) giveControl(s *Seat) bool {
	s.mu.Lock()
	s.input = true
	needsInjector := s.injector == nil
	s.mu.Unlock()
	if !needsInjector {
		return true
	}
	injector, err := v.desktop.Injector()
	if err != nil {
		s.mu.Lock()
		s.input = false
		s.mu.Unlock()
		return false
	}
	// One made while another was, or as the channel closed, is let go.
	s.Hold(injector)
	return s.driving()
}

// Control is Control turned on by a client watching without it, once Screen
// Control lets it: the person at the computer has been asked where the Policy
// says to ask.
func (v *Viewing) Control(s *Seat) (any, error) {
	if !s.view.On() {
		return nil, wire.RefusedBy(wire.InState("screen_off", "Screen", "not started"))
	}
	if !v.giveControl(s) {
		return nil, wire.UnavailableBy(wire.FeatureUnavailable("input_unavailable", "Control", "no virtual pointer or keyboard"))
	}
	return wire.ScreenControlParams{Input: true}, nil
}

// Withdraw leaves the picture and takes the driving away, and tells the
// client "Control off." once, whichever notices first: this end's next check,
// or input arriving after the switch.
func (v *Viewing) Withdraw(s *Seat) {
	s.mu.Lock()
	had, injector := s.input, s.injector
	s.input, s.injector = false, nil
	s.mu.Unlock()
	// What it held down is let go of, and its devices with it.
	if injector != nil {
		injector.Close()
	}
	if had {
		s.client.Say("channel.status", wire.ChannelStatusParams{Note: "Control off."})
	}
}

// Events is input as every caller sends it, read and capped.
func Events(raw json.RawMessage) ([]wire.InputEvent, error) {
	read, err := input.ReadInput(raw)
	if err != nil {
		return nil, err
	}
	return input.CapInput(read)
}

// Input is events from a channel done to the screen its seat is on. On this
// computer that holds to what the Policy allows now, not what it allowed when
// Control was given: input is taken only from a seat given Control, and only
// while the Policy still has it. On a page it is taken while the Jump Device
// allows it. What is refused is said on the channel.
func (v *Viewing) Input(s *Seat, raw json.RawMessage) {
	refused := func(why error) {
		s.client.Say("channel.input.refused", wire.InputRefusedParams{Why: wire.WhyOf(why)})
	}
	var to input.Injector
	if s.page != nil {
		page := s.page.Page()
		if page == nil {
			refused(errNoPage)
			return
		}
		to = page.Pointer()
	} else {
		if v.gate.Level(s.audience, wire.KindScreenControl) == wire.LevelOff {
			v.Withdraw(s)
			refused(wire.Forbidden(s.audience, wire.KindScreenControl, wire.LevelOff))
			return
		}
		s.mu.Lock()
		if s.input {
			to = s.injector
		}
		s.mu.Unlock()
		if to == nil || !s.view.On() {
			refused(errNoControl)
			return
		}
	}
	events, err := Events(raw)
	if err != nil {
		refused(err)
		return
	}
	if err := to.Inject(events); err != nil && !errors.Is(err, wire.ErrInputBlocked) {
		s.client.Say("channel.status", wire.ChannelStatusParams{Note: err.Error()})
	}
}

// ---- an agent's look ----

// How long an agent's view of the screen waits for a picture.
const lookWait = 15 * time.Second

// Read is an agent's text read of this computer's screen: visible UI elements
// from the OS accessibility tree with normalized 0..1 center coordinates.
func (v *Viewing) Read() (wire.ScreenReadResult, error) {
	out, err := v.desktop.ReadScreen()
	if err != nil {
		return wire.ScreenReadResult{}, wire.RefusedBy(err)
	}
	return out, nil
}

// View is an agent's one picture of this computer's screen. The agent joins
// the one capture everybody watching shares, as one more viewer, and the first
// picture after joining is always the whole screen. The Policy has been asked
// already. A Jump Device's channel views its page or desktop instead (device).
func (v *Viewing) View(s *Seat) (any, error) {
	picture := make(chan []byte, 1)
	s.view.SendTo(picture)
	defer func() {
		v.screens.End(s.view, nil, false)
		s.view.SendTo(nil)
	}()
	if err := v.watch(s, defaultQuality, 1, func(int, int, bool) {}); err != nil {
		return nil, wire.RefusedBy(err)
	}
	select {
	case frame := <-picture:
		if len(frame) < 2 || frame[0] != 0xff || frame[1] != 0xd8 {
			return nil, wire.RefusedBy(wire.Failed("partial_picture", "Screenshot", "incomplete JPEG"))
		}
		return map[string]any{"image": base64.StdEncoding.EncodeToString(frame)}, nil
	case <-time.After(lookWait):
		return nil, wire.RefusedBy(wire.Failed("no_picture", "Screenshot", fmt.Sprintf("no frame in %d seconds", int(lookWait.Seconds()))))
	}
}

// Use injects pointer and keyboard events on this computer's screen, using the
// seat's own injector where it has one or one made for this call and released
// afterwards.
func (v *Viewing) Use(s *Seat, actions json.RawMessage) (any, error) {
	events, err := Events(actions)
	if err != nil {
		return nil, wire.RefusedBy(err)
	}
	if len(events) == 0 {
		return nil, wire.RefusedBy(wire.Required("nothing_to_do", "actions"))
	}
	s.mu.Lock()
	injector := s.injector
	s.mu.Unlock()
	if injector == nil {
		// One made for this call goes with it, letting go of whatever its
		// actions left held; one the seat already has stays the seat's.
		made, err := v.desktop.Injector()
		if err != nil {
			return nil, wire.RefusedBy(err)
		}
		defer made.Close()
		injector = made
	}
	if err := injector.Inject(events); err != nil {
		return nil, wire.RefusedBy(err)
	}
	return map[string]any{"ok": true}, nil
}

// ---- which screen ----

// Screens is the Screens button, both halves of it: what is attached and
// which is being captured, and, given one, capturing that one instead, empty
// for every screen. Choosing changes the picture for everybody watching, so
// it is driving the screen. Only this computer's: no Jump Device's channel asks.
func (v *Viewing) Screens(chosen *string) ([]wire.ScreenInfo, string, error) {
	if chosen != nil {
		if why := v.screens.Pick(*chosen); why != nil {
			return nil, "", wire.RefusedBy(why)
		}
	}
	return v.desktop.Screens(), screen.ChosenScreen(), nil
}

// ---- the clipboard ----

// Clipboard is the clipboard of the screen a seat is on, which every caller
// reaches: text put on it, or, with none, what is on it. This computer's
// answers whether the text went on or was typed instead, as on a lock
// screen. On a Web Jump Device text is pasted where the page has the keyboard,
// so it is typed, and what is asked for is what is selected on the page.
// Copying and pasting are driving the screen, which the Policy has been
// asked about already.
func (v *Viewing) Clipboard(s *Seat, text *string) (wire.ChannelClipboardParams, error) {
	if s.page == nil && text != nil {
		typed, err := v.desktop.WriteClipboard(*text)
		return wire.ChannelClipboardParams{Written: err == nil && !typed, Typed: typed}, err
	}
	if s.page == nil {
		got, err := v.desktop.ReadClipboard()
		return wire.ChannelClipboardParams{Text: got}, err
	}
	page := s.page.Page()
	if page == nil {
		return wire.ChannelClipboardParams{}, errNotConnected
	}
	if text != nil {
		page.Paste(*text)
		return wire.ChannelClipboardParams{Typed: true}, nil
	}
	selected, err := page.Selected()
	return wire.ChannelClipboardParams{Text: selected}, err
}

var errNotConnected = wire.RefusedBy(errNoPage)

// errNoPage is a Web Jump Device's page the channel is not on, or that the
// Jump Device's own Policy no longer lets it use.
var errNoPage = wire.InState("not_connected", "Session", "not open")

// errNoControl is input from a seat not given Control, or not watching.
var errNoControl = wire.InState(wire.CodeNotAllowed, "Control", "not enabled")

// ChannelClipboard is Clipboard asked on a channel: text with the ask means
// put this on the clipboard rather than tell me what is on it.
func (v *Viewing) ChannelClipboard(s *Seat, p wire.ChannelClipboardParams) (any, error) {
	var text *string
	if p.Text != "" {
		text = &p.Text
	}
	clip, err := v.Clipboard(s, text)
	switch {
	case err == errNotConnected:
		return nil, err
	case err != nil:
		return nil, wire.UnavailableBy(err)
	}
	return clip, nil
}

// AskClipboard is Clipboard asked by an agent, of this computer's: an
// Jump Device's channel has been refused already.
func (v *Viewing) AskClipboard(s *Seat, text *string) (any, error) {
	clip, err := v.Clipboard(s, text)
	switch {
	case err != nil:
		return nil, wire.RefusedBy(err)
	case clip.Typed:
		return map[string]any{"typed": true}, nil
	case text != nil:
		return map[string]any{"written": true}, nil
	}
	return map[string]any{"text": clip.Text}, nil
}

// ---- the sound ----

// SoundStart is a client asking to hear the computer. The sound follows
// Screen View, which the person at the computer has been asked about already
// where it asks. An agent's held channel has nobody at the far end to hear
// it.
func (v *Viewing) SoundStart(s *Seat) (any, error) {
	if !s.sealed {
		return nil, wire.RefusedBy(wire.FeatureUnavailable(wire.CodeNotAllowed, "Audio", "channel is not end-to-end encrypted"))
	}
	if level := v.gate.Standing(s.audience, wire.KindScreenView); level != wire.LevelAllow {
		return nil, wire.RefusedBy(wire.Forbidden(s.audience, wire.KindScreenView, level))
	}
	started, err := v.sound.Start(s.listener)
	if err == nil && s.first(&s.listened) {
		audit.Line(s.client.Who(), "Started listening to audio.")
	}
	return started, err
}

// SoundStop is the sound stopped by the channel, and SoundAsk more of it
// asked for.
func (v *Viewing) SoundStop(s *Seat) { v.sound.End(s.listener, nil, false) }

func (v *Viewing) SoundAsk(s *Seat, n int) { s.listener.Ask(n) }

// ---- the Policy changing, and the channel closing ----

// Enforce is what the seat is allowed now, asked again rather than
// remembered: a screen switched off stops, driving withdrawn leaves the
// picture, and sound switched off stops. Only off takes away what is open: a
// setting turned to prompt asks at the next use that needs it, and what was
// given before stays given.
func (v *Viewing) Enforce(s *Seat) {
	watching, listening := s.view.On(), s.listener.On()
	switch {
	case watching && v.gate.Level(s.audience, wire.KindScreenView) == wire.LevelOff:
		v.screens.End(s.view, wire.Forbidden(s.audience, wire.KindScreenView, wire.LevelOff), true)
	case s.driving() && v.gate.Level(s.audience, wire.KindScreenControl) == wire.LevelOff:
		v.Withdraw(s)
	}
	if listening && v.gate.Level(s.audience, wire.KindScreenView) == wire.LevelOff {
		v.sound.End(s.listener, wire.Forbidden(s.audience, wire.KindScreenView, wire.LevelOff), true)
	}
}

// Close is the channel closed. Its pointer and keyboard let go of whatever
// they held, and are let go of: aside, since a copy that has stopped
// answering takes its limit to say so, and a channel can close on the loop
// that reads every channel. A seat does not own the capture; it is one viewer
// on it, and the capture ends with the last of them. Its sound has nobody to
// hear it.
func (v *Viewing) Close(s *Seat) {
	s.mu.Lock()
	injector := s.injector
	s.injector, s.closed = nil, true
	s.mu.Unlock()
	if injector != nil {
		go injector.Close()
	}
	v.screens.End(s.view, nil, false)
	v.sound.End(s.listener, nil, false)
}
