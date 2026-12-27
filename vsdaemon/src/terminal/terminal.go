// Package terminal is the shared sessions on this Device and each channel's
// place on one. A channel on this Device opens its Terminal: the one shell
// this Device keeps, shared by everybody on it, people and agents, as the
// screen is. A channel for a Jump Device opens the Jump Device: its one SSH
// login, its one page, or its one remote desktop. Whoever opens one joins
// what runs, sees what it shows now and from then on, and types into it. Each
// goes on with nobody on it, as it was left, until Clear session or the far end ends
// it, as a computer left unlocked does: a shell and an SSH login signed in, a
// page where it was, with its sign-ins, and a remote desktop connected.
package terminal

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"os"
	"sync"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/gate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/jumpdevice"
)

// Terminal is every shared session on this Device, by key: this Device's own
// shell, and each Jump Device's by its id.
type Terminal struct {
	// jumpDevices keeps each page's profile, and chat is the log a line typed by an agent is noted in.
	jumpDevices JumpDevices
	chat        *chat.Log

	mu   sync.Mutex
	hubs map[string]*Hub
}

// JumpDevices is what a Jump Device's session keeps between openings, in the
// Jump Device's own folder (package jumpdevice).
type JumpDevices interface {
	// Browser is where a Web Jump Device's browser keeps what it signs in with.
	Browser(id string) string
	// Pin is where an SSH or RDP Jump Device's trusted host key is kept.
	Pin(id string) string
}

func New(jumpDevices JumpDevices, chat *chat.Log) *Terminal {
	return &Terminal{jumpDevices: jumpDevices, chat: chat, hubs: map[string]*Hub{}}
}

// shellHub is the key of this Device's own shell among the hubs.
const shellHub = ""

// hub is the shared session for key: this Device's shell, or a Jump Device's.
// Every session is kept with nobody on it, as a computer left signed in is:
// the shell, an SSH login, a Web page and an RDP desktop stay as they were
// left, shared by whoever comes next, until Clear session or the far end ends
// them. A Web page's browser alone ends sooner, its profile kept.
func (t *Terminal) hub(key string, protocol string) *Hub {
	t.mu.Lock()
	defer t.mu.Unlock()
	h := t.hubs[key]
	if h == nil {
		h = &Hub{Pictures: wire.OnScreen(protocol)}
		// A Web page's browser is hundreds of megabytes, so it ends after
		// wire.AloneEnds with nobody on its page, keeping its profile: the
		// next to open it starts a browser on the same sign-ins.
		if wire.OnPage(protocol) {
			h.Alone = wire.AloneEnds
		}
		t.hubs[key] = h
	}
	return h
}

// Forget ends a Jump Device's session for good: it is gone from this Device,
// or moved to another, so what its page signed in with goes too.
func (t *Terminal) Forget(id string) {
	t.mu.Lock()
	h := t.hubs[id]
	delete(t.hubs, id)
	t.mu.Unlock()
	if h != nil {
		h.Close(wire.ErrDisconnected)
	}
	os.RemoveAll(t.jumpDevices.Browser(id))
}

// EndBrowsers ends every Web Jump Device's browser and deletes its profile,
// as vsdaemon stops, so no sign-in is left on disk while it is not running.
// Only a page opened since it started can have one: the rest were deleted as
// it started. A profile a browser still holds as it dies is deleted as
// vsdaemon next starts.
func (t *Terminal) EndBrowsers() {
	t.mu.Lock()
	var pages []string
	for key, h := range t.hubs {
		if h.Alone != 0 {
			pages = append(pages, key)
		}
	}
	t.mu.Unlock()
	for _, id := range pages {
		t.hub(id, "").Close(wire.ErrDisconnected)
		os.RemoveAll(t.jumpDevices.Browser(id))
	}
}

// clearBrowser deletes a Web Jump Device's profile once its browser, just
// ended, has let go of it: the browser is killed, not waited for, so what it
// still writes as it dies is deleted again.
func (t *Terminal) clearBrowser(id string) {
	dir := t.jumpDevices.Browser(id)
	jumpdevice.EndLeftovers(dir)
	os.RemoveAll(dir)
}

// Line is one channel's place on a session: the session it is on, and
// whether one is being opened for it.
type Line struct {
	t          *Terminal
	client     wire.Client
	jumpDevice *wire.JumpDevice
	audience   wire.Audience
	sealed     bool

	mu      sync.Mutex
	session *Hub
	opening bool
	closed  bool
}

// Line is a channel's place, on nothing yet: for this Device, or for the
// Jump Device it is for, nil for none. Only a sealed channel opens a session.
func (t *Terminal) Line(client wire.Client, jumpDevice *wire.JumpDevice, audience wire.Audience, sealed bool) *Line {
	return &Line{t: t, client: client, jumpDevice: jumpDevice, audience: audience, sealed: sealed}
}

// Open joins the channel to its terminal: this Device's Terminal, or an SSH
// Jump Device's login. A Web Jump Device's page and an RDP Jump Device's
// desktop are watched on the Screen instead (OpenPage).
func (l *Line) Open(p wire.SessionOpenParams, reply wire.Reply) {
	if r := l.jumpDevice; r != nil && wire.OnScreen(r.Protocol) {
		reply(nil, wire.RefusedBy(wire.FeatureUnavailable("not_terminal", "Shell", "Jump Device protocol is "+r.Protocol)))
		return
	}
	l.join(p, wire.FrameSession, func(err error) { reply(nil, err) })
}

// OpenPage is the Screen started on a Web or RDP Jump Device: the channel
// joins its one page or desktop as the Screen joins a computer's, opened at
// the size asked for (wire.PageSize). An RDP desktop not open yet signs in as user.
func (l *Line) OpenPage(p wire.ScreenStartParams, done func(error)) {
	if l.jumpDevice == nil || !wire.OnScreen(l.jumpDevice.Protocol) {
		done(wire.RefusedBy(wire.FeatureUnavailable("not_page", "Screen", "not a Web or RDP Jump Device")))
		return
	}
	l.join(wire.SessionOpenParams{User: p.User, Password: p.Password, HostKey: p.HostKey, Cols: p.Width, Rows: p.Height}, wire.FramePicture, done)
}

// join joins the channel to its session, starting it when none runs, and
// sends what it shows as frames of kind. On this Device it is the Terminal,
// held to Commands before it arrives here. On a Jump Device it is the
// Jump Device's own level; an SSH login or an RDP desktop that is not running
// yet needs a user to sign in as.
func (l *Line) join(p wire.SessionOpenParams, kind byte, done func(error)) {
	refuse := func(why error) { done(wire.RefusedBy(why)) }
	// A channel without a seal would carry a password past the app server.
	if !l.sealed {
		refuse(wire.ErrNotEncrypted)
		return
	}
	l.mu.Lock()
	taken := l.session != nil || l.opening
	// Only the open that set the flag clears it (opened): a second refused
	// while the first still dials leaves the first counted.
	if !taken {
		l.opening = true
	}
	l.mu.Unlock()
	if taken {
		refuse(wire.InState("already_connected", "Channel", "already connected"))
		return
	}
	var h *Hub
	var start Start
	what := "Shell"
	if r := l.jumpDevice; r != nil {
		if k := gate.JumpDeviceKind(r.Protocol); gate.JumpDevice(r, l.audience, k) != wire.LevelAllow {
			l.opened(nil)
			refuse(wire.Forbidden(l.audience, k, r.Policy.Level(l.audience, k)))
			return
		}
		h, what = l.t.hub(r.ID, r.Protocol), r.Name
		if (r.Protocol == "ssh" || r.Protocol == "rdp") && !h.Live() && p.User == "" {
			l.opened(nil)
			refuse(wire.Required(wire.CodeSignIn, "user"))
			return
		}
		target := jumpdevice.Target{Protocol: r.Protocol, Address: r.Address, Port: r.Port, Path: r.Path,
			User: p.User, Password: p.Password, Key: p.Key, Cols: p.Cols, Rows: p.Rows, Browser: l.t.jumpDevices.Browser(r.ID),
			Pin: l.t.jumpDevices.Pin(r.ID), HostKey: p.HostKey}
		start = func(out func([]byte), gone func(error)) (Session, error) {
			return jumpdevice.Open(target, out, gone)
		}
	} else {
		h, start = l.t.hub(shellHub, ""), Shell()
	}
	id, who := l.client.ID(), l.client.Who()
	// The dial is aside, so a port slow to answer holds up nothing on the channel.
	go func() {
		err := h.Join(id, func(b []byte) error { return l.client.Bulk(wire.Framed(kind, b)) },
			func(why error) { l.ended(h, why) }, start)
		open := true
		if err == nil {
			open = l.opened(h)
		} else {
			l.opened(nil)
		}
		switch {
		case err != nil:
			audit.System(what + " not opened: " + who + " (" + err.Error() + ")")
			refuse(err)
		case !open:
			h.Leave(id)
			refuse(wire.ErrDisconnected)
		default:
			if p.Cols > 0 && p.Rows > 0 {
				h.Resize(p.Cols, p.Rows)
			}
			audit.Line(who, "Connected to "+what+".")
			done(nil)
		}
	}()
}

// opened is an opening over: the channel is on h, unless it closed
// meanwhile, which it answers. nil is an opening that came to nothing.
func (l *Line) opened(h *Hub) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.opening = false
	if l.closed {
		return false
	}
	if h != nil {
		l.session = h
	}
	return true
}

// now is the session the channel is on, nil for none.
func (l *Line) now() *Hub {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.session
}

// ended is the session ending under the channel: the shell exited, the far
// end closed, or the channel could take no more.
func (l *Line) ended(h *Hub, why error) {
	l.mu.Lock()
	had := l.session == h
	if had {
		l.session = nil
	}
	l.mu.Unlock()
	if had {
		l.client.SayAfter(l.closedSaid(why))
	}
}

// closedSaid is how a channel is told its session ended under it: a page or a
// remote desktop on the Screen as a screen stopped, waiting for play; a
// terminal as session.closed.
func (l *Line) closedSaid(why error) (string, any) {
	if l.jumpDevice != nil && wire.OnScreen(l.jumpDevice.Protocol) {
		return "screen.stopped", wire.ScreenStoppedParams{Why: wire.WhyOf(why), Final: true}
	}
	return "session.closed", wire.SessionClosedParams{Why: wire.WhyOf(why)}
}

// Write is what was typed, in the order it was typed. Only a channel on the
// session types into it.
func (l *Line) Write(body []byte) {
	if h := l.now(); h != nil && h.Write(body) != nil {
		l.Leave(wire.ErrDisconnected)
	}
}

// Size is the size of the last one to say so: one terminal, or one page, for
// everybody on it.
func (l *Line) Size(p wire.SessionSizeParams) {
	if h := l.now(); h != nil {
		h.Resize(p.Cols, p.Rows)
	}
}

// Leave takes the channel off its session, which goes on for whoever else is
// on it, saying why where there is a why. Leaving never signs out.
func (l *Line) Leave(why error) {
	l.mu.Lock()
	h := l.session
	l.session = nil
	l.mu.Unlock()
	if h == nil {
		return
	}
	h.Leave(l.client.ID())
	if why != nil {
		l.client.Say(l.closedSaid(why))
	}
}

// Close is the channel closed: it leaves its session, and one still being
// opened for it is left as it opens.
func (l *Line) Close() {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	l.Leave(nil)
}

// ErrCleared is a session ended by Clear session.
var ErrCleared = wire.InState(wire.CodeCleared, "Session", "cleared")

// Clear is Clear session, a Jump Device's alone: the session ends for
// everybody on it, and what it kept goes with it. An SSH login signs out, a
// remote desktop's connection closes, and a page's browser ends and its
// profile is deleted, so the next to open it starts clean. It is cleared from
// any channel its Policy lets open it, so a page that will not draw can still
// be cleared. The Device's own Shell has nothing signed in to clear, and ends
// as any shell does, with exit.
func (l *Line) Clear() (any, error) {
	r := l.jumpDevice
	if r == nil {
		return nil, wire.RefusedBy(wire.FeatureUnavailable("not_jump_device", "Clear session", "channel is not to a Jump Device"))
	}
	h := l.now()
	if h == nil {
		if k := gate.JumpDeviceKind(r.Protocol); gate.JumpDevice(r, l.audience, k) != wire.LevelAllow {
			return nil, wire.RefusedBy(wire.Forbidden(l.audience, k, r.Policy.Level(l.audience, k)))
		}
		h = l.t.hub(r.ID, r.Protocol)
	}
	if !h.Live() {
		return nil, wire.RefusedBy(wire.InState("not_connected", "Session", "not open"))
	}
	h.Close(ErrCleared)
	if wire.OnPage(r.Protocol) {
		l.t.clearBrowser(r.ID)
	}
	audit.Line(l.client.Who(), onJumpDevice(r)+"Session cleared.")
	return nil, nil
}

// Page is what a Web Jump Device's page or an RDP Jump Device's desktop does
// for the Screen beyond showing.
type Page interface {
	Pointer() input.Injector
	Selected() (string, error)
	Paste(text string)
	Elements() (wire.ScreenReadResult, error)
}

// Go sends the Web page this channel is on to an address, or back or forward.
func (l *Line) Go(to string) error {
	page, _ := l.Page().(interface{ Go(string) error })
	if page == nil {
		return wire.RefusedBy(wire.FeatureUnavailable("not_page", "Address", "not on a Web Jump Device's page"))
	}
	return page.Go(to)
}

// Page is the page this channel is on, while its Jump Device still allows it;
// nil for none.
func (l *Line) Page() Page {
	h := l.now()
	if h == nil || l.jumpDevice == nil || gate.JumpDevice(l.jumpDevice, l.audience, gate.JumpDeviceKind(l.jumpDevice.Protocol)) != wire.LevelAllow {
		return nil
	}
	p, _ := h.Session().(Page)
	return p
}

// ---- an agent at the Terminal ----

// typeMost is the most one type says; readMost the most of the Terminal one
// read answers, from its end.
const (
	typeMost = 8 << 10
	readMost = 32 << 10
)

// Type is an agent typing into a Terminal: this Device's, starting it if none
// runs, or an SSH Jump Device's login, r, which somebody has to have signed in
// to. Either is the same session everybody on it shares, held to the agent's
// Commands before it arrives here. Key is pressed after the text, and Enter
// presses Return after both. What it typed and pressed are lines in the log,
// and, on this Device's own Terminal, in the window on the computer. who is
// the agent as the log names it.
func (t *Terminal) Type(who string, r *wire.JumpDevice, p wire.SessionTypeParams) (any, error) {
	if p.Text == "" && p.Key == "" && !p.Enter {
		return nil, wire.BadParams
	}
	if len(p.Text) > typeMost {
		return nil, wire.RefusedBy(wire.Exceeds("too_long", "text", wire.Size(typeMost)))
	}
	var key string
	if p.Key != "" {
		var ok bool
		if key, ok = KeyBytes(p.Key); !ok {
			return nil, wire.RefusedBy(wire.MustBe("bad_key", "key", KeyRule))
		}
	}
	h, err := t.terminalOf(r)
	if err != nil {
		return nil, err
	}
	if r == nil {
		if err := h.Ensure(Shell()); err != nil {
			return nil, wire.RefusedBy(err)
		}
	}
	text := p.Text + key
	if p.Enter {
		text += "\r"
	}
	if err := h.Write([]byte(text)); err != nil {
		return nil, wire.RefusedBy(err)
	}
	// What is typed is a line in the log, never in the window on the computer.
	if p.Text != "" || p.Key == "" {
		audit.Line(who, onJumpDevice(r)+"Typed: "+audit.OneLine(p.Text, 300))
	}
	if p.Key != "" {
		audit.Line(who, onJumpDevice(r)+"Pressed: "+KeyName(p.Key))
	}
	return map[string]any{"typed": true}, nil
}

// onJumpDevice names the Jump Device a line in this Device's log is about.
func onJumpDevice(r *wire.JumpDevice) string {
	if r == nil {
		return ""
	}
	return r.Name + ": "
}

// Read is what a Terminal shows now, as text: what an agent reads as a person
// reads the screen. This Device's with nothing running reads as nothing; an
// SSH Jump Device's has to be signed in to.
func (t *Terminal) Read(r *wire.JumpDevice) (any, error) {
	h, err := t.terminalOf(r)
	if err != nil {
		return nil, err
	}
	text := h.Text()
	if over := len(text) - readMost; over > 0 {
		text = text[over:]
	}
	return wire.SessionReadResult{Text: text}, nil
}

// terminalOf is the terminal an agent's channel types into: this Device's, or
// the login of the SSH Jump Device r, once somebody signed in to it.
func (t *Terminal) terminalOf(r *wire.JumpDevice) (*Hub, error) {
	if r == nil {
		return t.hub(shellHub, ""), nil
	}
	if wire.OnScreen(r.Protocol) {
		return nil, wire.RefusedBy(wire.FeatureUnavailable("not_terminal", "Shell", "Jump Device protocol is "+r.Protocol))
	}
	h := t.hub(r.ID, r.Protocol)
	if !h.Live() {
		return nil, ErrSignInFirst
	}
	return h, nil
}

// ErrSignInFirst is an agent's call on a Jump Device nobody is signed in to:
// it names the tool that signs in.
var ErrSignInFirst = wire.RefusedBy(wire.Required(wire.CodeSignIn, "sign_in_create"))

// Desktop is what an agent's channel looks at and drives on its Jump Device,
// and the session whose last picture it is: an RDP desktop once somebody
// signed in to it, or a Web page, which needs no sign-in and is opened for
// the agent when nobody has. Either stays open once the agent is done, as it
// does for a person.
func (l *Line) Desktop() (*Hub, Page, error) {
	r := l.jumpDevice
	if r == nil || !wire.OnScreen(r.Protocol) {
		return nil, nil, wire.RefusedBy(wire.FeatureUnavailable("not_page", "Screen", "not a Web or RDP Jump Device"))
	}
	h := l.t.hub(r.ID, r.Protocol)
	if wire.OnPage(r.Protocol) && !h.Live() {
		target := jumpdevice.Target{Protocol: r.Protocol, Address: r.Address, Port: r.Port, Path: r.Path, Browser: l.t.jumpDevices.Browser(r.ID)}
		err := h.Ensure(func(out func([]byte), gone func(error)) (Session, error) {
			return jumpdevice.Open(target, out, gone)
		})
		if err != nil {
			audit.System(r.Name + " not opened: " + l.client.Who() + " (" + err.Error() + ")")
			return nil, nil, wire.RefusedBy(err)
		}
		audit.Line(l.client.Who(), "Opened "+r.Name+".")
	}
	page, _ := h.Session().(Page)
	if page == nil {
		return nil, nil, ErrSignInFirst
	}
	return h, page, nil
}

// SignIn is an agent signing in to the SSH or RDP Jump Device r, which nobody
// is signed in to, as a person does at the Connect page: the login it opens
// is the one everybody on it shares, kept with nobody on it until Clear session or
// the far end ends it. The password or key is handed to the connection and
// kept nowhere. The agent's channel is held to the Jump Device's own level.
func (t *Terminal) SignIn(who string, r *wire.JumpDevice, audience wire.Audience, p wire.JumpDeviceSignInParams) (any, error) {
	if r == nil {
		return nil, wire.RefusedBy(wire.FeatureUnavailable("not_jump_device", "Sign-in", "channel is not to a Jump Device"))
	}
	// A Web page signs in on the page itself, driven as a desktop is.
	if wire.OnPage(r.Protocol) {
		return nil, wire.RefusedBy(wire.FeatureUnavailable("no_sign_in", "Sign-in", "Jump Device protocol is "+r.Protocol))
	}
	if p.User == "" {
		return nil, wire.RefusedBy(wire.Required("no_user", "user"))
	}
	if p.Password == "" && p.Key == "" {
		return nil, wire.RefusedBy(wire.Required("no_secret", "password or key"))
	}
	if k := gate.JumpDeviceKind(r.Protocol); gate.JumpDevice(r, audience, k) != wire.LevelAllow {
		return nil, wire.RefusedBy(wire.Forbidden(audience, k, r.Policy.Level(audience, k)))
	}
	h := t.hub(r.ID, r.Protocol)
	if h.Live() {
		return nil, wire.RefusedBy(wire.InState("signed_in", "Jump Device", "signed in"))
	}
	target := jumpdevice.Target{Protocol: r.Protocol, Address: r.Address, Port: r.Port, Path: r.Path,
		User: p.User, Password: p.Password, Key: p.Key, Pin: t.jumpDevices.Pin(r.ID), HostKey: p.HostKey}
	err := h.Ensure(func(out func([]byte), gone func(error)) (Session, error) {
		return jumpdevice.Open(target, out, gone)
	})
	if err != nil {
		audit.System(r.Name + " not opened: " + who + " (" + err.Error() + ")")
		return nil, wire.RefusedBy(err)
	}
	audit.Line(who, "Signed in to "+r.Name+".")
	return map[string]any{"signed_in": true}, nil
}
