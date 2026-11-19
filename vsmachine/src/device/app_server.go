package device

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/elevate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/talk"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/viewing"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/gate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/install"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lifecycle"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/policy"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/routes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
)

// errRemoved is a close with 4410 on the socket already held: the Device was
// archived while connected, and removes itself at once.
var errRemoved = errors.New("this Device has been archived")

// errGone is a 410 on the upgrade: the app server has no such Device, archived or
// deleted alike. It is counted rather than obeyed, since a database restored
// to an older snapshot says the same: only goneBeforeRemoving of nothing but
// 410s removes the Device.
var errGone = errors.New("the app server has no such Device")

const goneBeforeRemoving = 10 * time.Minute

type Daemon struct {
	version   string
	appServer string
	deviceID  string
	ident     *host.Identity
	seed      []byte
	policy    *policy.Store
	// The Appliances this Device carries, each with the Policy it holds for
	// it, the host key its SSH login showed and its page's profile.
	routes   *routes.Routes
	chatLog  *chat.Log
	talk     *talk.Talk
	terminal *terminal.Terminal
	elevate  *elevate.Elevate
	Ui       window.UI
	// uninstalling is an uninstall waiting to be connected before it can say so.
	uninstalling bool
	// The socket to the app server, and the run it belongs to.
	up uplink
	// life is how the Device ends.
	life *lifecycle.Lifecycle
	// children are the copies the service runs in people's sessions.
	children Children
	// What the computer's service manager is asked.
	services install.Services
	// role is what this process is.
	role role.Role
	// store and installed are what this Device keeps on the computer.
	store     host.Store
	installed bool
	// An elevated session, as opposed to a deliberate install: End elevation
	// removes it, and a client that arrives is told so.
	elevatedSession atomic.Bool
	// Install from the Connect page in progress: Windows' question can wait as
	// long as an elevation's.
	installing atomic.Bool
	// Whether this Device ended for nobody being connected to a temporary
	// session.
	endedAlone atomic.Bool
	// An update is being fetched, so a connect while it runs starts no other.
	updating atomic.Bool
	// serverPublicKey is the key of the app server this Device joined, which an
	// update's manifest must be signed with: given at joining, kept with the
	// key, and learned on connecting only by a Device that holds none.
	serverPublicKey atomic.Pointer[string]
	// Get Policy has been asked of the app server on this connection; asked again
	// on the next if no Policy came back first.
	policyAsked atomic.Bool
	// told is the Policy state the app server was last told on this
	// connection, as it was said.
	told struct {
		mu    sync.Mutex
		state string
	}
	// The channels open, and those waiting to be let in.
	reg registry
	// The Policy, what the person at the computer allowed for the session and
	// the one turn at asking them (approvals.go).
	gate *gate.Gate
	// The Screen: this computer's screen and sound, and each channel's seat.
	screen *viewing.Viewing
}

// runContext is what everything the daemon starts ends with: the run's
// context, or, for a daemon a test built without running it, one that never
// ends.
func (d *Daemon) runContext() context.Context {
	d.up.mu.Lock()
	defer d.up.mu.Unlock()
	if d.up.run == nil {
		return context.Background()
	}
	return d.up.run
}

// uplink is the socket to the app server as it stands, under its own lock:
// the link while one is open, the run it belongs to and what ends that run,
// and what the app server was last told the Device ends for, which the
// socket closes with.
type uplink struct {
	mu     sync.Mutex
	link   *socket
	run    context.Context
	end    context.CancelFunc
	ending string
}

// ---- what an ending asks of the Device (lifecycle) ----

// SayEnding tells the app server the Device is ending, and why, giving the
// word a moment to go before the socket does.
func (d *Daemon) SayEnding(reason string) bool {
	if d.linkNow() == nil {
		return false
	}
	d.up.mu.Lock()
	d.up.ending = reason
	d.up.mu.Unlock()
	d.send(wire.Notify("device.ending", wire.EndingParams{Reason: reason}))
	time.Sleep(200 * time.Millisecond)
	return true
}

// Drop closes the socket, with the reason said last, and stops everything
// serve started.
func (d *Daemon) Drop() {
	d.up.mu.Lock()
	end, reason := d.up.end, d.up.ending
	d.up.mu.Unlock()
	if l := d.linkNow(); l != nil {
		l.conn.Close(1000, reason)
	}
	if end != nil {
		end()
	}
}

// ---- writing ----

// socket is the one socket to the app server and its one writer. Every channel of
// every client rides it, so the writer keeps the order they need: text and
// interactive frames first, and a bulk frame -- part of a file -- only when nothing interactive is waiting. There is no line in front
// of it: each channel hands the writer a frame at a time and waits in its own
// queues, held to its own allowance, so channels with bulk to send are served
// in the order they offered and take turns; the socket's own send buffer is
// kept small, so what is interactive waits behind little of it.
type socket struct {
	conn   *ws.Conn
	urgent chan outgoing
	bulk   chan outgoing
	done   chan struct{}
}

type outgoing struct {
	opcode  int
	payload []byte
}

// What the kernel may hold for the socket.
const linkSendBuffer = 256 << 10

func newLink(conn *ws.Conn) *socket {
	conn.LimitSendBuffer(linkSendBuffer)
	l := &socket{conn: conn, urgent: make(chan outgoing), bulk: make(chan outgoing), done: make(chan struct{})}
	go l.run()
	return l
}

func (l *socket) run() {
	for {
		select {
		case m := <-l.urgent:
			l.conn.WriteMessage(m.opcode, m.payload)
			continue
		case <-l.done:
			return
		default:
		}
		select {
		case m := <-l.urgent:
			l.conn.WriteMessage(m.opcode, m.payload)
		case m := <-l.bulk:
			l.conn.WriteMessage(m.opcode, m.payload)
		case <-l.done:
			return
		}
	}
}

func (d *Daemon) linkNow() *socket {
	d.up.mu.Lock()
	defer d.up.mu.Unlock()
	return d.up.link
}

func (d *Daemon) sendRaw(opcode int, payload []byte) {
	l := d.linkNow()
	if l == nil {
		return
	}
	select {
	case l.urgent <- outgoing{opcode, payload}:
	case <-l.done:
	}
}

// appServerFrame is one channel frame for the app server. It waits until the writer
// takes it, which holds its sender back as far as the link is: what waits
// meanwhile waits in that channel's own queues.
func (d *Daemon) appServerFrame(payload []byte, bulk bool) error {
	l := d.linkNow()
	if l == nil {
		return errNoLink
	}
	queue := l.urgent
	if bulk {
		queue = l.bulk
	}
	select {
	case queue <- outgoing{ws.OpBinary, payload}:
		return nil
	case <-l.done:
		return errNoLink
	}
}

var errNoLink = errors.New("not connected")

// errEnded is a connection that ended the process: an uninstall that has
// said so.
var errEnded = errors.New("ended")

// dialError is a connect that never opened the socket, as opposed to one that
// opened and later dropped, which says so itself.
type dialError struct{ err error }

func (e *dialError) Error() string { return e.err.Error() }
func (e *dialError) Unwrap() error { return e.err }

// send takes what notify returns.
func (d *Daemon) send(payload []byte, err error) {
	if err == nil {
		d.sendRaw(ws.OpText, payload)
	}
}

// ---- the loop ----

// serve dials, and keeps dialling.
func (d *Daemon) serve(ctx context.Context) {
	wait := time.Second
	var goneSince time.Time
	// Why the last dial failed, written once until the reason changes: a Device
	// that never comes online otherwise leaves nothing to say why.
	var failed string
	for ctx.Err() == nil {
		d.Ui.Status("connecting")
		since := time.Now()
		err := d.connect(ctx)
		var dial *dialError
		switch {
		case errors.As(err, &dial) && ctx.Err() == nil:
			if why := strings.TrimSuffix(dial.err.Error(), "."); why != failed {
				failed = why
				audit.System("Could not connect to " + d.appServer + ": " + why + ".")
			}
		case err == nil || !errors.Is(err, errGone):
			failed = ""
		}
		if errors.Is(err, errRemoved) {
			d.removeSelf()
			return
		}
		if errors.Is(err, errGone) {
			if goneSince.IsZero() {
				goneSince = since
			}
			if time.Since(goneSince) >= goneBeforeRemoving {
				d.removeSelf()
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
		d.Ui.Status("connecting")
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

func (d *Daemon) connect(ctx context.Context) (ended error) {
	conn, response, err := ws.Dial(ctx, d.appServer+"/api/daemon/"+d.deviceID+"/connect", d.signedConnect())
	if err != nil {
		if response != nil && response.StatusCode == http.StatusGone {
			return errGone
		}
		return &dialError{err}
	}
	d.learnServerPublicKey(response.Header.Get("X-ViewScale-Server-Public-Key"))
	d.updateTo(response.Header.Get("X-ViewScale-Version"))
	// The app server answers the ping sent every minute, so three minutes with
	// nothing heard is a link that died without saying so, and redialling is
	// what brings the Device back.
	conn.ReadWithin(3 * time.Minute)
	l := newLink(conn)
	d.up.mu.Lock()
	d.up.link = l
	d.up.mu.Unlock()

	linked, stop := context.WithCancel(ctx)
	defer func() {
		stop()
		conn.Close(1000, "")
		d.CloseChannels(nil)
		d.up.mu.Lock()
		d.up.link = nil
		d.up.mu.Unlock()
		close(l.done)
	}()
	go d.keepUp(linked)
	go d.closeIdle(linked)
	if d.connected() {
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
		if opcode == ws.OpBinary {
			d.onBinary(payload)
			continue
		}
		var msg wire.Envelope
		if json.Unmarshal(payload, &msg) != nil {
			continue
		}
		go d.Safely(d.askedOn(msg), func() { d.dispatch(msg) })
	}
}

// keepUp is what runs for as long as the link does. A ping every minute
// keeps both ends' read deadlines fed; whether the link is there is all it
// says. The Policy is a file the tray and the command line both write
// without telling the daemon anything, so it is looked at every two seconds:
// Get Policy pressed is asked of the app server, and a state that changed is
// told to it. The app server says whatever changes on its side as it
// changes.
func (d *Daemon) keepUp(ctx context.Context) {
	ping := time.NewTicker(60 * time.Second)
	defer ping.Stop()
	watch := time.NewTicker(2 * time.Second)
	defer watch.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-watch.C:
			d.askForPolicy()
			d.reportPolicy()
		case <-ping.C:
			d.sendRaw(ws.OpText, []byte("ping"))
		}
	}
}

func (d *Daemon) onBinary(payload []byte) {
	id, body, ok := wire.FrameDecode(payload)
	if !ok {
		return
	}
	c := d.Channel(id)
	if c == nil {
		return
	}
	d.Safely(c, func() { d.Heard(c, body) })
}

// askedOn is the channel an agent's ask was asked on, if it names one that is
// open: a fault answering it ends that channel.
func (d *Daemon) askedOn(msg wire.Envelope) *Channel {
	if msg.Method != "agent.ask" {
		return nil
	}
	var p struct {
		ChannelID string `json:"channel_id"`
	}
	json.Unmarshal(msg.Params, &p)
	return d.Channel(p.ChannelID)
}

// ---- dispatch ----

func (d *Daemon) dispatch(msg wire.Envelope) {
	if len(msg.ID) > 0 {
		// An agent's ask is held to its channel's incoming allowance like
		// anything a channel says, from when it arrives until its answer has
		// gone to the writer.
		if msg.Method == "agent.ask" {
			release, err := d.askArrived(msg.Params)
			if err != nil {
				if raw, marshalled := wire.Answer(msg.ID, nil, err); marshalled == nil {
					d.sendRaw(ws.OpText, raw)
				}
				return
			}
			defer release()
		}
		result, err := d.request(msg.Method, msg.Params)
		if raw, marshalled := wire.Answer(msg.ID, result, err); marshalled == nil {
			d.sendRaw(ws.OpText, raw)
		}
		return
	}
	d.notification(msg.Method, msg.Params)
}

// askArrived counts an agent's ask against its channel's incoming allowance,
// and answers how to give it back. An ask on no channel is counted nowhere:
// it is refused when it is read.
func (d *Daemon) askArrived(params json.RawMessage) (func(), error) {
	var p struct {
		ChannelID string `json:"channel_id"`
	}
	json.Unmarshal(params, &p)
	c := d.Channel(p.ChannelID)
	if c == nil {
		return func() {}, nil
	}
	if !c.Allow.TakeIn(len(params)) {
		return nil, wire.RefusedBy(lanes.ErrTooMuch)
	}
	return func() { c.Allow.GiveIn(len(params)) }, nil
}

func (d *Daemon) request(method string, params json.RawMessage) (any, error) {
	switch method {
	case "policy.set":
		var p wire.PolicySetParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return d.setPolicy(p), nil
	case "agent.ask":
		var p wire.AgentAskParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return d.AgentAsk(p)
	case "channel.open":
		var p wire.ChannelOpenParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return d.OpenChannel(p)
	case "device.install":
		return d.installAsked()
	}
	return nil, wire.Refused("unknown_method", wire.TextNoMethod)
}

// connectDomain is what a connect's signature is for, and nothing else: it is
// signed in front of the Device's id and the time, so no other signature this
// key makes can be taken for one. Written twice, here and in
// its daemon route.
const connectDomain = "viewscale-connect-1"

// signedConnect is what the upgrade carries: the Device's id and the time,
// signed with the key it enrolled, so the app server knows it before it opens
// anything; and what this computer is, which the app server records.
func (d *Daemon) signedConnect() http.Header {
	at := strconv.FormatInt(time.Now().Unix(), 10)
	signed := ed25519.Sign(d.ident.Sign, []byte(connectDomain+"\n"+d.deviceID+"\n"+at))
	facts, _ := json.Marshal(d.hello())
	h := http.Header{}
	h.Set("X-Device-Time", at)
	h.Set("X-Device-Signature", wire.B64.EncodeToString(signed))
	h.Set("X-Device-Facts", wire.B64.EncodeToString(facts))
	return h
}

// connected is the socket open, and so signed in: the app server is told
// what Policy this Device holds, once, and an uninstall that was waiting says
// so, and answers that the process ends.
func (d *Daemon) connected() bool {
	d.Ui.Status("connected")
	d.policyAsked.Store(false)
	d.told.mu.Lock()
	d.told.state = ""
	d.told.mu.Unlock()
	d.reportPolicy()
	if !d.uninstalling {
		return false
	}
	d.life.End(lifecycle.Uninstalled)
	return true
}

func (d *Daemon) notification(method string, params json.RawMessage) {
	switch method {
	case "routed.set":
		d.routedSet(params)
	case "channel.close":
		var p wire.ChannelCloseParams
		if json.Unmarshal(params, &p) == nil {
			d.CloseChannel(p.ChannelID, p.Why.Err())
		}
	}
}

// ---- what each request comes to ----

// hello is what this computer is, said with every connect.
func (d *Daemon) hello() wire.HelloParams {
	facts := host.Gather(d.role)
	return wire.HelloParams{
		Version: d.version,
		// An elevated session is a session to the app server and the page, whatever it
		// keeps on disk while it lasts.
		Installed:  d.installed && !d.isSession(),
		RunAs:      facts.RunAs,
		PolicyHash: d.policy.Get().HeldHash(),
		OS:         facts.OS,
		OSVersion:  facts.OSVersion,
		Arch:       facts.Arch,
		Hostname:   facts.Hostname,
		LocalIPs:   host.LocalIPs(),
	}
}

// askForPolicy is Get Policy reaching the app server: asked once a connection, and
// answered by an offer that setPolicy takes whether updates are on or not.
func (d *Daemon) askForPolicy() {
	if d.policy.Get().GetPolicy && !d.policyAsked.Swap(true) {
		d.send(wire.Notify("policy.get", struct{}{}))
	}
}

// setPolicy takes the offer when updates are accepted or Get Policy asked for
// it, and remembers what was offered either way, which is what holding the
// right Policy is measured against.
func (d *Daemon) setPolicy(p wire.PolicySetParams) wire.PolicyStateParams {
	held := d.policy.Get()
	if !held.AcceptsUpdates && !held.GetPolicy {
		d.policy.Change(func(f *policy.File) { f.Offered = p.Hash })
		return d.policyState()
	}
	taken := p.Policy
	// Held under the hash it was offered with, which the app server works out over
	// the rules; that hash is what this Device reports holding, and the app
	// server compares it with the Policy's own.
	d.policy.Change(func(f *policy.File) {
		f.Policy, f.Hash, f.Offered = &taken, p.Hash, p.Hash
		f.GetPolicy = false
	})
	d.policyAsked.Store(false)
	// A narrower Policy reaches what is already open, not only what opens next.
	d.enforceCaps()
	return d.policyState()
}

// policyState is the Policy this Device holds, as the app server is told
// it: in answer to an offer, or by reportPolicy.
func (d *Daemon) policyState() wire.PolicyStateParams {
	state, _ := d.tell()
	return state
}

// tell is the Policy state this Device holds, its Appliances' with it,
// counted as told to the app server, and whether it differs from what it was
// last told on this connection.
func (d *Daemon) tell() (wire.PolicyStateParams, bool) {
	held := d.policy.Get()
	state := wire.PolicyStateParams{Hash: held.HeldHash(), AcceptsUpdates: held.AcceptsUpdates, Compliant: held.Compliant(),
		Appliances: d.routes.Hashes()}
	said, _ := json.Marshal(state)
	d.told.mu.Lock()
	defer d.told.mu.Unlock()
	changed := d.told.state != string(said)
	d.told.state = string(said)
	return state, changed
}

// reportPolicy tells the app server the Policy state this Device holds,
// when it is not what it was last told on this connection.
func (d *Daemon) reportPolicy() {
	if state, changed := d.tell(); changed {
		d.send(wire.Notify("policy.state", state))
	}
}

// ---- ending ----

// removeSelf: an installed Device uninstalls its service, a session discards
// its key, and both stop (lifecycle.Archived). Its folder and log stay, as
// every Device's do.
func (d *Daemon) removeSelf() { d.life.End(lifecycle.Archived) }

// isSession is this Device being an elevated session: a temporary session
// running as SYSTEM.
func (d *Daemon) isSession() bool { return d.elevatedSession.Load() }

// endElevatedSession ends an elevated session the way a temporary session
// ends -- the app server is told, and archives it -- and takes what it put on this
// computer with it: the service, its copy, its key and its Policy. Its folder
// and log stay, so the person at the computer can read what happened in it.
func (d *Daemon) endElevatedSession() {
	if !d.isSession() {
		return
	}
	d.life.End(lifecycle.SessionEnded)
}

// installForComputer is Install for an elevated session: the service it
// already runs as becomes an install for this computer, kept like any other,
// following the console rather than the session it came from.
func (d *Daemon) installForComputer() error {
	if !d.isSession() {
		return nil
	}
	if err := d.store.Save(d.held(), d.seed); err != nil {
		return err
	}
	if err := d.services.KeepService(); err != nil {
		return err
	}
	d.elevatedSession.Store(false)
	// An install is never ended for being alone.
	d.reg.mu.Lock()
	d.notAlone()
	d.reg.mu.Unlock()
	host.ElevatedInstall.Store(false)
	if d.children != nil {
		d.children.Unpin()
	}
	audit.System("Installed.")
	// The app server learns it is an install from the hello that opens the next
	// link, so this one is let go.
	if l := d.linkNow(); l != nil {
		l.conn.Close(1000, "")
	}
	return nil
}

// updateTo is the release the app server said it runs as it took the
// connect: an installed Device on another version fetches it, beside the
// link, and ends to run it once it is in place. Nothing is asked of the app
// server while the versions agree.
func (d *Daemon) updateTo(version string) {
	// An elevated session is a session, and a session runs the build it
	// started with. An uninstall holds the socket only long enough to be told
	// the app server heard it.
	if !d.installed || d.isSession() || d.uninstalling || version == "" || version == d.version {
		return
	}
	if !d.updating.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer d.updating.Store(false)
		if d.services.UpdateTo(d.appServer, version, d.ServerPublicKey()) {
			d.life.End(lifecycle.Updating)
		}
	}()
}

// ServerPublicKey is the key this Device takes updates signed with, empty when it
// holds none yet.
func (d *Daemon) ServerPublicKey() string {
	if k := d.serverPublicKey.Load(); k != nil {
		return *k
	}
	return ""
}

// learnServerPublicKey is the key the app server said as it took the connect,
// taken only by a Device that holds none: one that joined before keys were
// given at joining. A Device that holds one keeps it, whatever is said, so an
// app server it did not join cannot sign its updates. An install writes it
// beside its key.
func (d *Daemon) learnServerPublicKey(key string) {
	if key == "" || d.ServerPublicKey() != "" {
		return
	}
	d.serverPublicKey.Store(&key)
	if d.installed && !d.isSession() {
		if err := d.store.Save(d.held(), d.seed); err != nil {
			audit.System("Error: Could not keep the server public key: " + audit.OneLine(err.Error(), 200) + ".")
		}
	}
}

// ---- what the window and the tray reach ----

// End is the window closing, or the tray's Exit: the Device stops, as it
// stops for the service manager, aside from whatever drew it.
func (d *Daemon) End() { go d.life.End(lifecycle.Stopped) }

// Viewing is the Screen, as every channel reaches it.
func (d *Daemon) Viewing() *viewing.Viewing { return d.screen }

// Policy is the Policy this Device holds, as written beside its key.
func (d *Daemon) Policy() *policy.Store { return d.policy }

// Routes is the Appliances this Device carries.
func (d *Daemon) Routes() *routes.Routes { return d.routes }

func (d *Daemon) Switches() policy.File { return d.policy.Get() }

func (d *Daemon) SetSwitch(change func(*policy.File)) {
	d.policy.Change(change)
	d.reportPolicy()
	d.askForPolicy()
}

func (d *Daemon) AppServer() string { return d.appServer }

// held is what this Device keeps on disk once installed.
func (d *Daemon) held() host.Config {
	return host.Config{DeviceID: d.deviceID, AppServer: d.appServer, ServerPublicKey: d.ServerPublicKey()}
}

// installAsked is Install, pressed on this session's Connect page once the
// app server has checked who may and where to. ViewScale asks nothing: a plain
// session hands the Device to the computer's service, behind Windows' own
// question for an administrator; an elevated session is that service already,
// and is kept. The app server learns it is installed from the service's own
// connection, so what is answered here matters only as a refusal.
func (d *Daemon) installAsked() (any, error) {
	if d.installed && !d.isSession() {
		return nil, wire.RefusedBy(wire.InState("installed", "Device", "already installed"))
	}
	if !d.installing.CompareAndSwap(false, true) {
		return nil, wire.RefusedBy(wire.InState(wire.CodeInstalling, "Device", "installing"))
	}
	defer d.installing.Store(false)
	var err error
	if d.isSession() {
		err = d.installForComputer()
	} else {
		err = d.elevate.InstallService()
	}
	if err != nil {
		said := err.Error()
		if wire.CodeOf(err) != wire.CodeNotInstalled {
			said = "Not installed: " + said
		}
		audit.System(said)
		return nil, wire.RefusedBy(err)
	}
	return struct{}{}, nil
}
