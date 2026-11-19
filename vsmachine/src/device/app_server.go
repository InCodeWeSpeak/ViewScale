package device

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/elevate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/uplink"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/viewing"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/appliance"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/gate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/install"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lifecycle"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/policy"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
)

type Daemon struct {
	version   string
	appServer string
	deviceID  string
	ident     *host.Identity
	seed      []byte
	policy    *policy.Store
	// The Appliances this Device carries, each with the Policy it holds for
	// it, the host key its SSH login showed and its page's profile.
	appliances *appliance.List
	chatLog    *chat.Log
	talk       *chat.Talk
	terminal   *terminal.Terminal
	elevate    *elevate.Elevate
	Ui         window.UI
	// uninstalling is an uninstall waiting to be connected before it can say so.
	uninstalling bool
	// The socket to the app server, and the run it belongs to and what ends
	// that run.
	up  *uplink.Uplink
	run struct {
		mu  sync.Mutex
		ctx context.Context
		end context.CancelFunc
	}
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
	d.run.mu.Lock()
	defer d.run.mu.Unlock()
	if d.run.ctx == nil {
		return context.Background()
	}
	return d.run.ctx
}

// ---- what an ending asks of the Device (lifecycle) ----

// SayEnding tells the app server the Device is ending, and why, giving the
// word a moment to go before the socket does.
func (d *Daemon) SayEnding(reason string) bool {
	if !d.up.Linked() {
		return false
	}
	d.up.Ending(reason)
	d.send(wire.Notify("device.ending", wire.EndingParams{Reason: reason}))
	time.Sleep(200 * time.Millisecond)
	return true
}

// Drop closes the socket, with the reason said last, and stops everything
// serve started.
func (d *Daemon) Drop() {
	d.run.mu.Lock()
	end := d.run.end
	d.run.mu.Unlock()
	d.up.Close()
	if end != nil {
		end()
	}
}

// send takes what notify returns.
func (d *Daemon) send(payload []byte, err error) { d.up.Send(payload, err) }

// ---- the socket, as it serves the Device (uplink) ----

func (d *Daemon) Status(state string) { d.Ui.Status(state) }

// Opened is the socket open: the server's key learned where none is held, an
// update fetched where the app server runs another version, idle channels
// closed while it lasts, and then connected.
func (d *Daemon) Opened(ctx context.Context, header http.Header) bool {
	d.learnServerPublicKey(header.Get("X-ViewScale-Server-Public-Key"))
	d.updateTo(header.Get("X-ViewScale-Version"))
	go d.closeIdle(ctx)
	return d.connected()
}

func (d *Daemon) Message(msg wire.Envelope) { go d.Safely(d.askedOn(msg), func() { d.dispatch(msg) }) }

func (d *Daemon) Frame(payload []byte) {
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

func (d *Daemon) Dropped() { d.CloseChannels(nil) }
func (d *Daemon) Removed() { d.removeSelf() }

// Watch looks at the Policy file, which the tray and the command line both
// write without telling the daemon anything: Get Policy pressed is asked of
// the app server, and a state that changed is told to it. The app server
// says whatever changes on its side as it changes.
func (d *Daemon) Watch() {
	d.askForPolicy()
	d.reportPolicy()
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
					d.up.SendRaw(ws.OpText, raw)
				}
				return
			}
			defer release()
		}
		result, err := d.request(msg.Method, msg.Params)
		if raw, marshalled := wire.Answer(msg.ID, result, err); marshalled == nil {
			d.up.SendRaw(ws.OpText, raw)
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
		Appliances: d.appliances.Hashes()}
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
	d.up.Close()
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
func (d *Daemon) Appliances() *appliance.List { return d.appliances }

func (d *Daemon) Switches() policy.File { return d.policy.Get() }

func (d *Daemon) SetSwitch(change func(*policy.File)) {
	d.policy.Change(change)
	d.reportPolicy()
	d.askForPolicy()
}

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
