// Package hub is every online Device, each held as one object: its daemon's
// socket, the channels open on it and who holds them, the hosts of its
// invites, and an Install waiting on it, in the app server's own memory.
//
// Nothing here has to survive a restart. A daemon redials within seconds, a
// viewer's page connects again, and an agent's next call finds its channel
// gone and connects again; what an invite's host was is read back from the
// database when its Device is back.

package common

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Hub is every Device the app server is holding.
type Hub struct {
	db  *sql.DB
	log *slog.Logger

	mu      sync.Mutex
	devices map[string]*Device
}

// New is a hub over db.
// Nothing is connected to a hub just made, so every Device reads offline from
// now: a stop that wrote nothing for the sockets it held left them online.
func New(db *sql.DB, log *slog.Logger) *Hub {
	if _, err := db.Exec("UPDATE device_connections SET offline_since=? WHERE online_since>=COALESCE(offline_since,0)", time.Now().Unix()); err != nil {
		log.Error("Devices not marked offline", "err", err)
	}
	return &Hub{db: db, log: log, devices: map[string]*Device{}}
}

// device is the object for a Device, made the first time it is asked for.
func (h *Hub) device(id string) *Device {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.devices[id]
	if m == nil {
		m = &Device{hub: h, id: id, viewers: map[string]map[*viewer]bool{}, agents: map[string]*agentChannel{}, hosts: map[string]time.Time{}}
		h.devices[id] = m
	}
	return m
}

// forget drops a Device's object once nothing on it is left to keep: no
// socket, channel, host or Install. Sessions come and go, and each would
// otherwise leave one behind for as long as the app server runs.
func (h *Hub) forget(m *Device) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.daemon == nil && len(m.viewers) == 0 && len(m.agents) == 0 && len(m.hosts) == 0 && m.install == nil && m.installing == nil {
		m.forgotten = true
		delete(h.devices, m.id)
	}
}

// safely runs do, a goroutine of the hub's own, so a fault in one Device's
// business is logged and goes no further than that.
func (m *Device) safely(do func()) {
	defer func() {
		if v := recover(); v != nil {
			m.hub.log.Error("hub fault", "device", m.id, "panic", v)
		}
	}()
	do()
}

// Device is one Device's object.
type Device struct {
	hub *Hub
	id  string

	mu sync.Mutex
	// forgotten is an object the hub has let go: the next daemon takes a new
	// one.
	forgotten bool
	daemon    *daemon
	// viewers are the clients' sockets, by the channel each holds.
	viewers map[string]map[*viewer]bool
	// agents are the agents' channels held here, by channel: an agent's
	// channel has no socket.
	agents map[string]*agentChannel
	// hosts are the Connections that made invites to this Device: the zero
	// time while one has a channel here, and otherwise when its last one
	// closed.
	hosts     map[string]time.Time
	hostTimer *time.Timer
	// settling is a settle running, and unsettled one more asked for meanwhile;
	// endTimer settles it again when the first of those on it stops standing
	// with nothing written to say so.
	settling, unsettled bool
	endTimer            *time.Timer
	// install is where an Install waiting on the service's connect puts the
	// Device, and installing settles that wait.
	install    *Destination
	installing chan string
}

// The waits on the Device. Fifteen seconds for any one answer bounds the
// call, not the command; a channel's opening or an agent's ask is waited for
// longer once the Device says it is asking the person at the computer.
const (
	answerWait   = 15 * time.Second
	approvalWait = 65 * time.Second
	askWait      = 25 * time.Second
	installWait  = 180 * time.Second
)

// MaxMessage is the most the Device reads in one message, header included.
// Larger is refused here rather than sent to a Device that drops its whole
// link at one.
const MaxMessage = 8 << 20

// Refusals in the Device's words.
var (
	ErrOffline  = InState("Device", "offline")
	errTooLarge = BodyExceeds("the size limit")
	errNoAnswer = NoResponse("Device")
)

// msg is JSON-RPC 2.0, both ways, because the other end is Go and that is
// what it speaks: a notification carries a method and params; a request an
// id as well, answered with that id and a result or an error.
type msg struct {
	ID     *int64          `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Message string `json:"message"`
		Reason  string `json:"reason"`
	} `json:"error,omitempty"`
}

// params is what a message carries, whichever half it arrived in.
func (m *msg) params() map[string]any {
	out := map[string]any{}
	raw := m.Params
	if len(raw) == 0 {
		raw = m.Result
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// magic opens every frame on the Device's socket, which carries every
// channel at once: "VSF1", one byte of channel-id length, the id, the
// payload. A viewer's socket is one channel, so it needs no header: it is
// stripped on the way out and added on the way in, from the channel that
// socket holds, so a viewer can never name somebody else's.
var magic = []byte("VSF1")

func frame(channel string, payload []byte) []byte {
	out := make([]byte, 0, 5+len(channel)+len(payload))
	out = append(out, magic...)
	out = append(out, byte(len(channel)))
	out = append(out, channel...)
	return append(out, payload...)
}

func unframe(b []byte) (string, []byte, bool) {
	if len(b) < 5 || string(b[:4]) != string(magic) || len(b) < 5+int(b[4]) {
		return "", nil, false
	}
	n := int(b[4])
	return string(b[5 : 5+n]), b[5+n:], true
}

// closeSoon closes a socket without waiting on its far end's answer.
func closeSoon(c *websocket.Conn, code websocket.StatusCode, reason string) {
	go c.Close(code, trim(reason, 100))
}

// notification is a message the far end is not asked to answer.
func notification(method string, params any) []byte {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	return b
}

var errClosed = errors.New("closed")

// An agent holds no socket and no key, so the app server is its end of the
// channel, and holds the viewer key a browser would. Each tool call is one
// ask, sent to the Device as a request and answered as one, matched by the
// request's id, both sealed with the channel's keys as a person's frames are.
// The channel's id is kept on the agent's MCP session row; which Device
// carries it, and its keys, are kept here, since a Jump Device's channel
// rides on its Jump Server.

// agentChannel is an agent's channel: the Session holding it, and its keys.
type agentChannel struct {
	session string
	keys    *channelKeys
}

// OpenAgent opens an agent's channel the way every channel opens, and waits
// for the Device's answer: a refusal is the refusal of the call that asked.
// The wait outlasts a caller that gives up: the person at the computer may
// still say Allow, and a channel the Device opens has to be one the hub
// knows, or nothing that takes access away could ever close it.
func (h *Hub) OpenAgent(ctx context.Context, deviceID string, o Open) error {
	m := h.device(deviceID)
	viewer, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	o.ViewerKey = base64.RawURLEncoding.EncodeToString(viewer.PublicKey().Bytes())
	ok, err := m.current().ask(context.WithoutCancel(ctx), "channel.open", o.params(), answerWait, o.Channel)
	if err != nil {
		return err
	}
	deviceKey, err := base64.RawURLEncoding.DecodeString(str(ok["deviceKey"]))
	if err != nil {
		return errUnsealed
	}
	keys, err := channelKeysFor(viewer, deviceKey, o.Channel)
	if err != nil {
		return errUnsealed
	}
	m.mu.Lock()
	m.agents[o.Channel] = &agentChannel{session: o.Session, keys: keys}
	m.mu.Unlock()
	m.settleSoon()
	return nil
}

// errNoAgentChannel is an agent's channel no Device here carries: closed by
// the Device, or held before the app server restarted.
var errNoAgentChannel = &Error{Status: http.StatusNotFound, Message: "Channel not found.", Reason: "no_such_channel"}

// errUnsealed is an agent's channel or ask whose sealing did not hold.
var errUnsealed = Failed(http.StatusBadGateway, "Channel", "Device answer not sealed")

// agentOn is the Device carrying an agent's channel and the channel, nil for
// none.
func (h *Hub) agentOn(channel string) (*Device, *agentChannel) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.devices {
		m.mu.Lock()
		a := m.agents[channel]
		m.mu.Unlock()
		if a != nil {
			return m, a
		}
	}
	return nil, nil
}

// AgentAsk is one ask on an open channel, and the Device's answer to it.
func (h *Hub) AgentAsk(ctx context.Context, channel, method string, params map[string]any) (map[string]any, error) {
	if channel == "" || method == "" {
		return nil, Required("channel_id and method")
	}
	if params == nil {
		params = map[string]any{}
	}
	m, a := h.agentOn(channel)
	if m == nil {
		return nil, errNoAgentChannel
	}
	// Whoever seals a call says its audience: an ask carried here is always
	// an agent's.
	inner, err := json.Marshal(map[string]any{"method": method, "params": params, "audience": "agent"})
	if err != nil {
		return nil, err
	}
	sealed := base64.RawURLEncoding.EncodeToString(a.keys.sealToDevice(inner))
	answer, err := m.current().ask(ctx, "agent.ask", map[string]any{"channel_id": channel, "sealed": sealed}, askWait, channel)
	if err != nil {
		return nil, err
	}
	raw, err := base64.RawURLEncoding.DecodeString(str(answer["sealed"]))
	if err != nil {
		return nil, errUnsealed
	}
	plain, err := a.keys.openFromDevice(raw)
	if err != nil {
		return nil, errUnsealed
	}
	var result map[string]any
	if json.Unmarshal(plain, &result) != nil {
		return nil, errUnsealed
	}
	return result, nil
}

// AgentClose closes an agent's channel, when it connects elsewhere or its
// hold lapses.
func (h *Hub) AgentClose(channel, reason string) {
	if channel == "" {
		return
	}
	if reason == "" {
		reason = "Disconnected."
	}
	m, _ := h.agentOn(channel)
	if m == nil {
		return
	}
	m.current().notify("channel.close", map[string]any{"channel_id": channel, "reason": reason})
	m.mu.Lock()
	delete(m.agents, channel)
	m.mu.Unlock()
}

// Destination is where Install puts the Device, as the app server checked it:
// a Segment, or no Segment and its owner for a personal one, the Policy it
// takes, and the name it is given, empty to keep its own.
type Destination struct {
	SegmentID, OwnerID, PolicyID, Name string
}

// nullable is s, or NULL where it is empty.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Install tells a session to install, and waits for the service it hands
// the Device to to connect saying it is installed. Where it goes is kept
// here, not written, until then, so an install declined or failed at the
// computer moved nothing. The session's own answer counts only as a refusal.
func (h *Hub) Install(ctx context.Context, deviceID string, to Destination) error {
	m := h.device(deviceID)
	d := m.current()
	if d == nil {
		return ErrOffline
	}
	if to.SegmentID == "" && to.OwnerID == "" {
		return Required("segment_id")
	}
	m.mu.Lock()
	if m.installing != nil {
		m.mu.Unlock()
		return InState("Device", "installing")
	}
	settled := make(chan string, 1)
	m.install, m.installing = &to, settled
	m.mu.Unlock()

	go m.safely(func() {
		_, err := d.ask(context.WithoutCancel(ctx), "device.install", map[string]any{}, installWait, "")
		// A refusal is the session's answer; a socket gone or a wait run out
		// is not, and the service may still connect. installing is the
		// daemon still busy with an earlier Install, which may yet go ahead,
		// so the destination stays.
		e, refused := As(err)
		if !refused || e.Status != http.StatusConflict || e == ErrOffline {
			return
		}
		if e.Reason != "installing" {
			m.mu.Lock()
			m.install = nil
			m.mu.Unlock()
		}
		m.installed(e.Message)
	})

	var refused string
	select {
	case refused = <-settled:
	case <-time.After(installWait):
		refused = "No answer."
		m.installed("")
	}
	switch refused {
	case "":
		return nil
	case "No answer.":
		return errNoAnswer
	}
	return Fail(http.StatusConflict, refused)
}

// installed settles the Install waiting, with the refusal or "" for done.
func (m *Device) installed(refused string) {
	m.mu.Lock()
	settle := m.installing
	m.installing = nil
	m.mu.Unlock()
	if settle != nil {
		settle <- refused
	}
}

// endDeviceInvites ends every open invite to a Device gone,
// and revokes the guests' Connections they gave: nobody is let onto a
// Device that is no longer there.
func endDeviceInvites(ctx context.Context, q Querier, deviceID string) error {
	at := time.Now().Unix()
	if _, err := q.ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE kind='guest' AND revoked_at IS NULL
		AND invite_id IN (SELECT id FROM device_invites WHERE device_id=? AND ended_at IS NULL)`, at, deviceID); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, "UPDATE device_invites SET ended_at=? WHERE device_id=? AND ended_at IS NULL", at, deviceID)
	return err
}

// A client, a person's Connect page or a script with an API key, holds one
// channel, and everything it does with the Device rides it as sealed bytes,
// passed through without being read: a screen tile, a keystroke, a command, a
// line of chat and a file all travel the same. What the app server reads is only
// its own: that a channel opened, and that it closed.

// viewer is one client's socket, holding one channel.
type viewer struct {
	c       *websocket.Conn
	channel string
	session string
	// out is what is to be written to it, in order, so one slow viewer never
	// holds up the Device's socket or anybody else's.
	out chan outbound
	// queued is the bytes in out.
	queued atomic.Int64
	once   sync.Once
	shut   sync.Once
	done   chan struct{}
	// ending is its close begun: it is checked again for nothing more.
	ending atomic.Bool

	// spent counts what it sent the Device in the current ten seconds.
	since time.Time
	bytes int
}

// outbound is one thing to write, or, with closing set, the socket's close,
// which goes after everything queued before it.
type outbound struct {
	typ     websocket.MessageType
	data    []byte
	closing bool
	code    websocket.StatusCode
	reason  string
}

// Open is a channel's opening, as the connect gate decided it.
type Open struct {
	Channel   string
	Audience  string
	ViewerKey string
	// Who is on it, for everybody on the Device to see.
	Who, Email, UserID, Client string
	// Session is the Connection it opens on, checked again whenever access
	// may have been taken away.
	Session string
	// ICE is the servers each end tries its direct path with.
	ICE []any
	// JumpDevice is the Jump Device the channel is for, when it is not for the
	// Device it opens on.
	JumpDevice string
}

func (o Open) params() map[string]any {
	p := map[string]any{
		"channel_id": o.Channel, "audience": o.Audience,
		"who": o.Who, "email": o.Email, "user_id": o.UserID, "client": o.Client,
	}
	if o.ViewerKey != "" {
		p["viewer_key"] = o.ViewerKey
	}
	if o.ICE != nil {
		p["ice_servers"] = o.ICE
	}
	if o.JumpDevice != "" {
		p["jump_device"] = o.JumpDevice
	}
	return p
}

// ViewerOn is a client's channel on the Device: the Device opens it and
// says what the client may use now, and what it then does on it is checked
// there, use by use. The socket is answered at once, and told when the
// Device has opened the channel, or why it would not; opened runs once it
// is taken. It returns once the socket has closed; an error is a refusal made
// before the socket was taken.
func (h *Hub) ViewerOn(deviceID string, w http.ResponseWriter, r *http.Request, o Open, opened func()) error {
	return h.device(deviceID).openViewer(w, r, o, opened)
}

func (m *Device) openViewer(w http.ResponseWriter, r *http.Request, o Open, opened func()) error {
	d := m.current()
	if d == nil {
		return ErrOffline
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return nil
	}
	// Above MaxMessage, so one over it is read and refused in words.
	conn.SetReadLimit(MaxMessage + 64<<10)
	if opened != nil {
		opened()
	}
	v := &viewer{c: conn, channel: o.Channel, session: o.Session, out: make(chan outbound, 1024), done: make(chan struct{})}
	m.mu.Lock()
	if m.viewers[o.Channel] == nil {
		m.viewers[o.Channel] = map[*viewer]bool{}
	}
	m.viewers[o.Channel][v] = true
	m.mu.Unlock()
	ctx := context.WithoutCancel(r.Context())
	go m.safely(func() { v.write(ctx) })
	// A host's channel opening inside their minute keeps their invites.
	m.arrived(o.Session)

	go m.safely(func() {
		ok, err := d.ask(ctx, "channel.open", o.params(), answerWait, o.Channel)
		if err != nil {
			said, code := "Refused.", ""
			if e, isRefusal := As(err); isRefusal {
				said, code = e.Message, e.Reason
			}
			v.say(notification("channel.close", map[string]any{"channel_id": o.Channel, "reason": said, "code": code}))
			v.end(websocket.StatusInternalError, said)
			return
		}
		ok["channel_id"] = o.Channel
		if o.ICE != nil {
			ok["ice_servers"] = o.ICE
		}
		v.say(notification("channel.open.ok", ok))
		// When its Session stops standing on its own is counted from now.
		m.settleSoon()
	})

	m.readViewer(ctx, v)
	return nil
}

// say queues text for the viewer; one too far behind is closed rather than
// waited for.
func (v *viewer) say(b []byte) { v.queue(outbound{typ: websocket.MessageText, data: b}) }

func (v *viewer) queue(o outbound) {
	if v.queued.Add(int64(len(o.data))) > queueMost {
		v.queued.Add(-int64(len(o.data)))
		v.closed(websocket.StatusPolicyViolation, "Too slow.")
		return
	}
	select {
	case <-v.done:
	case v.out <- o:
	default:
		v.closed(websocket.StatusPolicyViolation, "Too slow.")
	}
}

// queueMost is the most waiting to be written to one viewer, or to one
// Device. Behind that, its socket is closed rather than held for: one that
// stopped reading must not fill the app server's memory.
const queueMost = 32 << 20

func (v *viewer) write(ctx context.Context) {
	for {
		select {
		case <-v.done:
			return
		case o := <-v.out:
			if o.closing {
				v.closed(o.code, o.reason)
				return
			}
			v.queued.Add(-int64(len(o.data)))
			wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := v.c.Write(wctx, o.typ, o.data)
			cancel()
			if err != nil {
				v.closed(websocket.StatusGoingAway, "")
				return
			}
		}
	}
}

// closing is whether its close has begun.
func (v *viewer) closing() bool { return v.ending.Load() }

// closed closes the socket now, once.
func (v *viewer) closed(code websocket.StatusCode, reason string) {
	v.ending.Store(true)
	v.shut.Do(func() {
		close(v.done)
		closeSoon(v.c, code, reason)
	})
}

// end closes the viewer's socket, once, after what is queued for it, or at
// once when too much is.
func (v *viewer) end(code websocket.StatusCode, reason string) {
	v.ending.Store(true)
	v.once.Do(func() {
		select {
		case v.out <- outbound{closing: true, code: code, reason: reason}:
		default:
			v.closed(code, reason)
		}
	})
}

// What one viewer may send the Device: 128 MiB in any ten seconds, counted
// afresh each ten. A viewer faster than the Device's own link would
// otherwise pile its bytes up in the app server's memory. Well above real use.
const (
	spendBytes = 128 << 20
	spendEvery = 10 * time.Second
)

// readViewer is what a viewer sends, until its socket closes. Bytes go to the
// Device with the channel's header added; text from a viewer is nothing the
// app server reads.
func (m *Device) readViewer(ctx context.Context, v *viewer) {
	defer m.viewerClosed(ctx, v)
	for {
		typ, data, err := v.c.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageBinary {
			continue
		}
		// The Device drops its whole link at a message larger than it reads,
		// and every channel with it, so one that large ends only this one.
		if 5+len(v.channel)+len(data) > MaxMessage {
			m.refuse(v, websocket.StatusMessageTooBig, errTooLarge.Error())
			return
		}
		if now := time.Now(); now.Sub(v.since) >= spendEvery {
			v.since, v.bytes = now, 0
		}
		v.bytes += len(data)
		if v.bytes > spendBytes {
			m.refuse(v, websocket.StatusPolicyViolation, "Too much at once.")
			return
		}
		if d := m.current(); d != nil {
			_ = d.relay(frame(v.channel, data))
		}
	}
}

func (m *Device) refuse(v *viewer, code websocket.StatusCode, reason string) {
	v.say(notification("channel.close", map[string]any{"channel_id": v.channel, "reason": reason}))
	v.end(code, reason)
}

// viewerClosed is a client's socket gone: the last viewer of a channel
// leaving closes it at the Device, and a host's last channel closing starts
// their minute.
func (m *Device) viewerClosed(ctx context.Context, v *viewer) {
	v.end(websocket.StatusNormalClosure, "")
	m.mu.Lock()
	delete(m.viewers[v.channel], v)
	last := len(m.viewers[v.channel]) == 0
	if last {
		delete(m.viewers, v.channel)
	}
	m.mu.Unlock()
	if last {
		m.current().notify("channel.close", map[string]any{"channel_id": v.channel, "reason": "the viewer went"})
	}
	m.left(ctx, v.session)
	m.hub.forget(m)
}

// toViewers is bytes from the Device, header stripped, to whoever is on that
// channel.
func (m *Device) toViewers(channel string, payload []byte) {
	for _, v := range m.viewersOf(channel) {
		v.queue(outbound{typ: websocket.MessageBinary, data: payload})
	}
}

func (m *Device) viewersOf(channel string) []*viewer {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*viewer, 0, len(m.viewers[channel]))
	for v := range m.viewers[channel] {
		out = append(out, v)
	}
	return out
}

// waiting is the Device saying a channel it is opening waits for the person
// at the computer: its opening is waited for until they answer, and its
// viewer is told, to say so.
func (m *Device) waiting(d *daemon, p map[string]any, msg *msg) {
	channel := str(p["channel_id"])
	if channel == "" {
		return
	}
	d.waitLonger(channel, approvalWait)
	b, _ := json.Marshal(msg)
	for _, v := range m.viewersOf(channel) {
		v.say(b)
	}
}

// deviceClosed is the Device closing a channel, told to its viewers. An
// agent's is no longer held.
func (m *Device) deviceClosed(p map[string]any, msg *msg) {
	channel := str(p["channel_id"])
	if channel == "" {
		return
	}
	b, _ := json.Marshal(msg)
	for _, v := range m.viewersOf(channel) {
		v.say(b)
	}
	m.mu.Lock()
	delete(m.agents, channel)
	m.mu.Unlock()
}

// recheck asks the app server again, whenever access may have been taken
// away, who of those on the Device still stand: the Session live, its
// membership enabled, its role and Segments still reaching the Device. Every
// channel whose Session fails is closed, at the client and at the Device,
// which ends a direct path with it; an agent's held channel the same way.
// Asked with only, just those Sessions are checked, and closed with the reason
// given; asked for everybody, it is set to ask again when the first of those
// still standing stops on their own.
func (m *Device) recheck(ctx context.Context, only map[string]bool, reason string) error {
	asked := func(s string) bool { return only == nil || only[s] }
	m.mu.Lock()
	var sessions []string
	for _, vs := range m.viewers {
		for v := range vs {
			if v.session != "" && asked(v.session) && !v.closing() && !slices.Contains(sessions, v.session) {
				sessions = append(sessions, v.session)
			}
		}
	}
	for _, a := range m.agents {
		if a.session != "" && asked(a.session) && !slices.Contains(sessions, a.session) {
			sessions = append(sessions, a.session)
		}
	}
	m.mu.Unlock()
	if len(sessions) == 0 {
		if only == nil {
			m.armEnd(0)
		}
		return nil
	}
	ok, err := Standing(ctx, m.hub.db, m.id, sessions)
	if err != nil {
		return err
	}
	if only == nil {
		until, err := StandsUntil(ctx, m.hub.db, ok)
		if err != nil {
			return err
		}
		m.armEnd(until)
	}
	standing := map[string]bool{}
	for _, s := range ok {
		standing[s] = true
	}

	ending := map[string]bool{}
	var closing []*viewer
	m.mu.Lock()
	for channel, vs := range m.viewers {
		for v := range vs {
			if !standing[v.session] && asked(v.session) && !v.closing() {
				ending[channel] = true
				closing = append(closing, v)
			}
		}
	}
	for channel, a := range m.agents {
		if a.session != "" && !standing[a.session] && asked(a.session) {
			ending[channel] = true
			delete(m.agents, channel)
		}
	}
	m.mu.Unlock()
	for _, v := range closing {
		v.say(notification("channel.close", map[string]any{"channel_id": v.channel, "reason": reason}))
		v.end(websocket.StatusPolicyViolation, reason)
	}
	d := m.current()
	for channel := range ending {
		d.notify("channel.close", map[string]any{"channel_id": channel, "reason": reason})
	}
	return nil
}

// armEnd settles the Device again at until, unix seconds, when a Session on
// it expires or its member's time frame ends: nothing is written when either
// happens, so nothing else would close what they hold. Zero is never.
func (m *Device) armEnd(until int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.endTimer != nil {
		m.endTimer.Stop()
		m.endTimer = nil
	}
	if until > 0 {
		m.endTimer = time.AfterFunc(max(time.Until(time.Unix(until+1, 0)), 0), m.settleSoon)
	}
}

// Settle brings the Devices a write may have changed up to date with it, at
// once and without waiting on any of them: those named, and the Device
// carrying any of them that is a Jump Device; with none named, every Device
// online. Each is sent the state as it stands where it differs from what it
// was last sent, so settling twice sends nothing more. Called after the write
// has committed.
func (h *Hub) Settle(ctx context.Context, deviceIDs ...string) {
	ctx = context.WithoutCancel(ctx)
	go func() {
		ids := deviceIDs
		if len(ids) > 0 {
			rows, err := Rows(ctx, h.db, "SELECT DISTINCT jump_server_id FROM device_connections WHERE device_id IN ("+Placeholders(len(ids))+") AND jump_server_id IS NOT NULL", Strings(ids)...)
			if err != nil {
				h.log.Error("Jump Servers not read", "err", err)
			}
			for _, r := range rows {
				if id, _ := r.String("jump_server_id"); id != "" {
					ids = append(ids, id)
				}
			}
		}
		var settling []*Device
		h.mu.Lock()
		for id, m := range h.devices {
			if len(ids) == 0 || slices.Contains(ids, id) {
				settling = append(settling, m)
			}
		}
		h.mu.Unlock()
		for _, m := range settling {
			m.settleSoon()
		}
	}()
}

// settleSoon settles the Device on a goroutine of its own, one settle at a
// time: asked again while one runs, it runs once more after.
func (m *Device) settleSoon() {
	m.mu.Lock()
	m.unsettled = true
	running := m.settling
	m.settling = true
	m.mu.Unlock()
	if running {
		return
	}
	go func() {
		for {
			m.mu.Lock()
			if !m.unsettled {
				m.settling = false
				m.mu.Unlock()
				return
			}
			m.unsettled = false
			m.mu.Unlock()
			m.safely(func() { m.settle(context.Background()) })
		}
	}()
}

// settle is everything the Device must know, sent where it differs from what
// was last sent on this socket: deleted, it is closed with 4410;
// its Policy is offered; its Jump Devices are sent; and everybody on it is
// checked again.
func (m *Device) settle(ctx context.Context) {
	d := m.current()
	if d == nil {
		return
	}
	here, err := Exists(ctx, m.hub.db, "SELECT 1 FROM devices WHERE id=?", m.id)
	if err != nil {
		m.hub.log.Error("device not settled", "device", m.id, "err", err)
		return
	}
	if !here {
		m.gone(ctx, d)
		return
	}
	// Its Jump Devices first: a Device that pressed Get Policy takes theirs
	// until it takes its own, which this offer may be.
	if err := m.hub.sendJumpDevices(ctx, d, m.id, false); err != nil {
		m.hub.log.Error("jump devices not sent", "device", m.id, "err", err)
	}
	if o, err := m.hub.assigned(ctx, m.id); err != nil {
		m.hub.log.Error("policy not offered", "device", m.id, "err", err)
	} else if o != nil && !d.wasOffered(*o.Hash) {
		m.send(d, *o)
	}
	if err := m.recheck(ctx, nil, "Disconnected."); err != nil {
		m.hub.log.Error("channels not checked", "device", m.id, "err", err)
	}
}

// closeAll is the Device going: every channel riding on its socket goes
// with it, an agent's held one too.
func (m *Device) closeAll(reason string) {
	m.mu.Lock()
	m.agents = map[string]*agentChannel{}
	var all []*viewer
	for _, vs := range m.viewers {
		for v := range vs {
			all = append(all, v)
		}
	}
	m.mu.Unlock()
	for _, v := range all {
		v.say(notification("channel.close", map[string]any{"reason": reason}))
		v.end(websocket.StatusGoingAway, reason)
	}
}

// daemon is a Device's one connection: TLS only and never end to end,
// because the app server is one of its two ends. Most of what travels on it is
// meant for somebody else and passes through unread.
type daemon struct {
	c *websocket.Conn
	// keys seal what is written to it and open what is read, in the order
	// each goes: one writer, one reader.
	keys    *Socket
	mu      sync.Mutex
	waiting map[int64]*waiter
	// out is what is to be written to it, in order, by one writer, so nothing
	// a request does waits on the Device's socket.
	out chan outbound
	// queued is the bytes in out, and room is said each time some go.
	queued atomic.Int64
	room   chan struct{}
	shut   sync.Once
	done   chan struct{}
	// offered is the hash of the Policy last offered on this socket, and
	// pending whether the Device has yet to answer it; jumpDevices is the hash of
	// the Jump Devices it was last sent. Each is under mu.
	offered     string
	pending     bool
	jumpDevices string
}

// wasOffered is whether hash is the Policy last offered on this socket.
func (d *daemon) wasOffered(hash string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.offered == hash
}

// newDaemon is the Device's socket, and its writer started.
func newDaemon(c *websocket.Conn) *daemon {
	d := &daemon{c: c, waiting: map[int64]*waiter{}, out: make(chan outbound, 4096), room: make(chan struct{}, 1), done: make(chan struct{})}
	go d.write()
	return d
}

// relayMost is how far behind a Device's socket may be before a viewer's
// bytes wait for it, so a fast viewer is held back as far as the Device's
// link is, and never fills its queue. Anything else is queued at once, up to
// queueMost, behind which the socket is closed and the Device connects again
// and is brought up to date.
const relayMost = 4 << 20

func (d *daemon) write() {
	for {
		select {
		case <-d.done:
			return
		case o := <-d.out:
			d.queued.Add(-int64(len(o.data)))
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			err := d.c.Write(ctx, o.typ, d.keys.Seal(byte(o.typ), o.data))
			cancel()
			select {
			case d.room <- struct{}{}:
			default:
			}
			if err != nil {
				d.close(websocket.StatusGoingAway, "")
				return
			}
		}
	}
}

// queue is b to be written, never waited on. A Device too far behind is
// closed.
func (d *daemon) queue(typ websocket.MessageType, b []byte) error {
	if d == nil {
		return errClosed
	}
	if d.queued.Add(int64(len(b))) > queueMost {
		d.queued.Add(-int64(len(b)))
		d.close(websocket.StatusPolicyViolation, "Too slow.")
		return errClosed
	}
	select {
	case <-d.done:
	case d.out <- outbound{typ: typ, data: b}:
		return nil
	default:
		d.close(websocket.StatusPolicyViolation, "Too slow.")
	}
	d.queued.Add(-int64(len(b)))
	return errClosed
}

// relay is a viewer's bytes to be written, once the queue has room for them.
func (d *daemon) relay(b []byte) error {
	for d.queued.Load() > relayMost {
		select {
		case <-d.room:
		case <-d.done:
			return errClosed
		}
	}
	return d.queue(websocket.MessageBinary, b)
}

// close closes the socket now, once, and stops its writer.
func (d *daemon) close(code websocket.StatusCode, reason string) {
	d.shut.Do(func() {
		close(d.done)
		closeSoon(d.c, code, reason)
	})
}

// waiter is an answer being waited for, and the channel it opens where it
// opens one, so the Device saying it asks the person at the computer can
// wait it longer.
type waiter struct {
	channel string
	answer  chan *msg
	longer  chan time.Duration
}

var lastID atomic.Int64

// send queues text for the daemon.
func (d *daemon) send(b []byte) error { return d.queue(websocket.MessageText, b) }

// ask sends method and waits up to wait for its answer, not for the write.
// channel names the channel it opens or asks on, for a wait made longer.
func (d *daemon) ask(ctx context.Context, method string, params map[string]any, wait time.Duration, channel string) (map[string]any, error) {
	if d == nil {
		return nil, ErrOffline
	}
	id := lastID.Add(1)
	w := &waiter{channel: channel, answer: make(chan *msg, 1), longer: make(chan time.Duration, 1)}
	d.mu.Lock()
	d.waiting[id] = w
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.waiting, id)
		d.mu.Unlock()
	}()
	if err := d.post(&id, method, params); err != nil {
		if err == errClosed {
			return nil, ErrOffline
		}
		return nil, err
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case m := <-w.answer:
			if m.Error != nil {
				said := m.Error.Message
				if said == "" {
					said = "Refused."
				}
				return nil, &Error{Status: http.StatusConflict, Message: said, Reason: m.Error.Reason}
			}
			// A result of null, or of no shape, is an empty one.
			out := map[string]any{}
			if json.Unmarshal(m.Result, &out) != nil || out == nil {
				out = map[string]any{}
			}
			return out, nil
		case d := <-w.longer:
			timer.Reset(d)
		case <-timer.C:
			return nil, errNoAnswer
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// offer sends a message with an id whose answer nobody waits on: the Device
// replies in its own time, as a message of its own. It says whether it was
// sent.
func (d *daemon) offer(method string, params any) bool {
	if d == nil {
		return false
	}
	id := lastID.Add(1)
	return d.post(&id, method, params) == nil
}

// notify is a message the Device is not asked to answer.
func (d *daemon) notify(method string, params any) error {
	if d == nil {
		return errClosed
	}
	return d.post(nil, method, params)
}

// post queues method for the Device, a request when id is set. The socket
// seals it as it is written.
func (d *daemon) post(id *int64, method string, params any) error {
	if d == nil {
		return errClosed
	}
	m := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if id != nil {
		m["id"] = *id
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) > MaxMessage {
		return errTooLarge
	}
	return d.send(b)
}

// answered hands an answer to whoever asked, and says whether anybody did.
func (d *daemon) answered(m *msg) bool {
	if m.ID == nil || m.Method != "" {
		return false
	}
	d.mu.Lock()
	w := d.waiting[*m.ID]
	d.mu.Unlock()
	if w == nil {
		return false
	}
	// A second answer to one question is nobody's.
	select {
	case w.answer <- m:
	default:
	}
	return true
}

// waitLonger waits this long from now for whatever was asked on channel.
func (d *daemon) waitLonger(channel string, wait time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, w := range d.waiting {
		if w.channel == channel {
			select {
			case w.longer <- wait:
			default:
			}
		}
	}
}

// Connect is a daemon's connection: the Device and the keys its socket is
// sealed with.
type Connect struct {
	DeviceID string
	Keys     *Socket
}

// helloWait is how long a socket may wait for the Device's first message.
const helloWait = 15 * time.Second

// ConnectDaemon takes the Device's socket; one deleted is 410 before it gets
// here. Its first message is what the computer says it is, sealed: one that
// does not open is closed with 4401 having taken nothing, so the socket of
// anybody without the Device's key replaces nothing. That is recorded first.
// The socket then replaces any before it: one Device, one connection. It
// returns once the socket has closed.
func (h *Hub) ConnectDaemon(w http.ResponseWriter, r *http.Request, c Connect) error {
	ctx := context.WithoutCancel(r.Context())
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return nil
	}
	conn.SetReadLimit(MaxMessage + 1024)
	p, err := hello(ctx, conn, c.Keys)
	if err != nil {
		closeSoon(conn, 4401, "Not proven.")
		return nil
	}
	m := h.device(c.DeviceID)
	m.mu.Lock()
	to := m.install
	m.mu.Unlock()
	// installed and run_as are taken from every connect, and so is what the
	// computer is, which can change after it joined. The Device's name is
	// people's and is never changed here. admin is collapsed into user,
	// because the app server records what the kernel enforces.
	// A session says it is installed only as the service Install handed it
	// to, or it would be out of every count on its own say.
	var installed, runAs any
	if v, ok := p["installed"].(bool); ok && (!v || to != nil) {
		installed = map[bool]int{true: 1, false: 0}[v]
	}
	switch p["run_as"] {
	case "system":
		runAs = "system"
	case nil, "":
	default:
		runAs = "user"
	}
	osName := str(p["os"])
	if osName != "windows" && osName != "linux" {
		osName = ""
	}
	// Whether there is a desktop to show, which a desktop installed later
	// changes at the next connect.
	var desktop any
	if v, ok := p["desktop"].(bool); ok {
		desktop = map[bool]int{true: 1, false: 0}[v]
	}
	var locals []string
	if list, ok := p["local_ips"].([]any); ok {
		for _, x := range list {
			if s, ok := x.(string); ok && len(locals) < 16 {
				locals = append(locals, s)
			}
		}
	}
	res, err := h.db.ExecContext(ctx, `UPDATE device_connections SET installed=COALESCE(?,installed),run_as=COALESCE(?,run_as),
		vsmachine_version=COALESCE(?,vsmachine_version),os_version=COALESCE(?,os_version),
		hostname=COALESCE(?,hostname),os=COALESCE(?,os),arch=COALESCE(?,arch),desktop=COALESCE(?,desktop),
		online_since=?,local_ips=COALESCE(?,local_ips) WHERE device_id=? AND protocol='daemon'`,
		installed, runAs, devicesCut(str(p["version"]), 40), devicesCut(str(p["os_version"]), 120), devicesCut(str(p["hostname"]), 120), orNil(osName),
		devicesCut(str(p["arch"]), 40), desktop, time.Now().Unix(), devicesCut(strings.Join(locals, ","), 400), c.DeviceID)
	if err != nil {
		closeSoon(conn, websocket.StatusInternalError, "")
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		closeSoon(conn, 4410, "gone")
		return nil
	}

	// Install from the Connect page lands here: the computer's own service
	// connecting as this Device, installed. Where it goes is written now and
	// not before, so an install declined or failed at the computer moved
	// nothing.
	if p["installed"] != true {
		to = nil
	}
	if to != nil {
		if _, err := h.db.ExecContext(ctx, "UPDATE devices SET owner_id=?,segment_id=?,policy_id=?,name=COALESCE(?,name) WHERE id=?",
			nullable(to.OwnerID), nullable(to.SegmentID), to.PolicyID, nullable(to.Name), c.DeviceID); err != nil {
			closeSoon(conn, websocket.StatusInternalError, "")
			return err
		}
	}

	d := newDaemon(conn)
	d.keys = c.Keys

	// An object forgotten since is not the Device's any more.
	for {
		m.mu.Lock()
		if !m.forgotten {
			break
		}
		m.mu.Unlock()
		m = h.device(c.DeviceID)
	}
	old := m.daemon
	m.daemon = d
	if to != nil {
		m.install = nil
	}
	m.mu.Unlock()
	// A daemon that redialled before the old socket was noticed dead
	// replaces it here. The Device let the old socket's channels go when it
	// lost it, so their viewers are closed, and each page connects again.
	if old != nil {
		old.close(websocket.StatusServiceRestart, "replaced")
		m.closeAll("Reconnected.")
	}
	// A new socket has been sent nothing, so the Device is offered its
	// Policy, the one an Install's destination gave it after one, and its
	// Jump Devices; its answer to the offer is its verdict.
	m.settleSoon()
	if to != nil {
		m.installed("")
	}
	// Nobody could be on it while it was gone: every host not back yet has a
	// minute from now before their invites end.
	m.deviceBack(ctx)
	// The release this app server runs, and the hash of this Device's build
	// of it, which it updates to when the version differs from its own.
	if sum := ReleaseBuilds[str(p["os"])+"-"+str(p["arch"])]; Version != "" && sum != "" {
		d.notify("release.set", map[string]any{"version": Version, "sha256": sum})
	}

	m.read(ctx, d)
	return nil
}

// hello is the Device's first message on its socket, opened: device.hello,
// with what the computer is.
func hello(ctx context.Context, conn *websocket.Conn, keys *Socket) (map[string]any, error) {
	waited, cancel := context.WithTimeout(ctx, helloWait)
	defer cancel()
	typ, data, err := conn.Read(waited)
	if err != nil {
		return nil, err
	}
	plain, err := keys.Open(byte(typ), data)
	if err != nil {
		return nil, err
	}
	var said struct {
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	if json.Unmarshal(plain, &said) != nil || said.Method != "device.hello" || said.Params == nil {
		return nil, errUnsealedMessage
	}
	return said.Params, nil
}

// silentFor is how long a Device's socket may say nothing before it is taken
// for dead.
const silentFor = 3 * time.Minute

// read is everything the daemon says, until its socket closes.
func (m *Device) read(ctx context.Context, d *daemon) {
	defer m.closed(ctx, d)
	for {
		// The Device pings every minute, so three with nothing heard is a
		// socket gone without closing: it is closed, and the Device is offline.
		heard, cancel := context.WithTimeout(ctx, silentFor)
		typ, sealed, err := d.c.Read(heard)
		cancel()
		if err != nil {
			return
		}
		// A message that does not open is not the Device's: the socket ends.
		data, err := d.keys.Open(byte(typ), sealed)
		if err != nil {
			d.close(websocket.StatusPolicyViolation, "Not proven.")
			return
		}
		// Bytes travel as bytes and are passed through without being read,
		// which is all that could be done with sealed ones anyway.
		if typ == websocket.MessageBinary {
			if channel, payload, ok := unframe(data); ok {
				m.toViewers(channel, payload)
			}
			continue
		}
		// The Device pings every minute and gives up on a link that answers
		// nothing for three.
		if string(data) == "ping" {
			_ = d.send([]byte("pong"))
			continue
		}
		var msg msg
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		if d.answered(&msg) {
			continue
		}
		if err := m.heard(ctx, d, &msg); err != nil {
			m.hub.log.Error("device message dropped", "device", m.id, "method", msg.Method, "err", err)
		}
	}
}

// heard is text from the Device meant for this object: the Policy it holds,
// Get Policy, its ending, what its Jump Devices answered, a channel waiting or
// closing. Whether it is there is the socket's alone: it says nothing on a
// schedule but the ping.
func (m *Device) heard(ctx context.Context, d *daemon, msg *msg) error {
	p := msg.params()
	switch {
	// What the Device answered to an offered Policy: nobody is waiting on
	// it, so it lands here.
	case msg.Method == "" && len(msg.Result) > 0:
		if accepts, ok := p["accepts_updates"].(bool); ok {
			if err := m.jumpDevicesHeld(ctx, p); err != nil {
				return err
			}
			return m.reported(ctx, d, str(p["hash"]), accepts, false)
		}
	case msg.Method == "device.ending":
		// A session sends this when its window closes, and any Device when it
		// is uninstalled: it is deleted on the spot, with what points at it,
		// and its activity stays. An installed Device's socket dropping on its
		// own sends nothing and deletes nothing.
		if _, err := m.hub.db.ExecContext(ctx, "DELETE FROM devices WHERE id=?", m.id); err != nil {
			return err
		}
		m.closeAll("The Device is gone.")
		d.close(websocket.StatusNormalClosure, "ended")
	case msg.Method == "jump_devices.state":
		return m.jumpDevicesState(ctx, p)
	case msg.Method == "policy.state":
		if err := m.jumpDevicesHeld(ctx, p); err != nil {
			return err
		}
		return m.reported(ctx, d, str(p["hash"]), p["accepts_updates"] == true, true)
	case msg.Method == "policy.get":
		// Get Policy: its Jump Devices' Policies again, then its own, which the
		// Device takes them up to.
		if err := m.hub.sendJumpDevices(ctx, d, m.id, true); err != nil {
			return err
		}
		return m.requested(ctx, d)
	case msg.Method == "channel.waiting":
		m.waiting(d, p, msg)
	case msg.Method == "ask.waiting":
		if channel := str(p["channel_id"]); channel != "" {
			d.waitLonger(channel, approvalWait)
		}
	case msg.Method == "channel.close":
		m.deviceClosed(p, msg)
	}
	return nil
}

// gone is said by closing with 4410 and in no other way: the daemon learns it
// is gone from that code, or from a 410 at its next upgrade.
func (m *Device) gone(ctx context.Context, d *daemon) {
	if err := endDeviceInvites(ctx, m.hub.db, m.id); err != nil {
		m.hub.log.Error("invites not ended", "device", m.id, "err", err)
	}
	m.closeAll("The Device is gone.")
	d.close(4410, "gone")
}

// closed is the daemon's socket closing: the offline timestamp moves
// forward, and every channel riding on it goes with it. A socket already
// replaced by a redial counts for nothing.
func (m *Device) closed(ctx context.Context, d *daemon) {
	d.close(websocket.StatusNormalClosure, "")
	m.mu.Lock()
	current := m.daemon == d
	if current {
		m.daemon = nil
	}
	m.mu.Unlock()
	if !current {
		return
	}
	// Offline now, and so is every Jump Device it carries, which nothing else
	// can reach.
	now := time.Now().Unix()
	if _, err := m.hub.db.ExecContext(ctx, `UPDATE device_connections SET offline_since=?
		WHERE (device_id=? AND protocol='daemon') OR (jump_server_id=? AND online_since>=COALESCE(offline_since,0))`, now, m.id, m.id); err != nil {
		m.hub.log.Error("offline not written", "device", m.id, "err", err)
	}
	m.closeAll("Offline.")
	m.hub.forget(m)
}

// current is the daemon's socket, or nil while the Device is offline.
func (m *Device) current() *daemon {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.daemon
}

func devicesCut(s string, n int) any {
	if s == "" {
		return nil
	}
	return trim(s, n)
}

// trim is s to at most n bytes, not splitting a character.
func trim(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Invites: who is let onto this Device by somebody connected to it, the
// host, and the one thing that ends that, the host leaving. The app server decides
// who may invite and writes the invite; what it cannot know is whether the
// host is here, and this can. When a host's last channel closes it waits a
// minute, since a reload or a dropped network comes back on its own, and if
// the host is not back by then it ends their open invites to this Device and
// closes the invitees' channels, "Host disconnected.". The Device going
// offline ends nothing: the minute is counted again from when it is back.

// grace is how long a host may be gone before their invites end.
const grace = time.Minute

// here is whether a Connection has a client's channel open on the Device.
// An agent's held channel has no socket, and an agent never hosts.
func (m *Device) here(session string) bool {
	for _, vs := range m.viewers {
		for v := range vs {
			if v.session == session {
				return true
			}
		}
	}
	return false
}

// InvitesHost is whether the Connection making an invite is connected to the
// Device now. When it is, it is kept as a host from then on.
func (h *Hub) InvitesHost(deviceID, session string) bool {
	m := h.device(deviceID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if session == "" || m.daemon == nil || !m.here(session) {
		return false
	}
	m.hosts[session] = time.Time{}
	return true
}

// arrived is a channel opened on a Connection: a host back inside the minute
// is here again, and nothing ends.
func (m *Device) arrived(session string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if at, ok := m.hosts[session]; ok && !at.IsZero() {
		m.hosts[session] = time.Time{}
	}
}

// left is a client's socket closed: when it was a host's last channel here,
// and the Device is still here, the host's minute starts.
func (m *Device) left(ctx context.Context, session string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	at, host := m.hosts[session]
	if session == "" || !host || !at.IsZero() || m.here(session) || m.daemon == nil {
		return
	}
	m.hosts[session] = time.Now()
	m.arm()
}

// deviceBack is the Device connected: nobody could be on it while it was
// gone, so every host not here has its minute from now. The hosts are read
// back from the open invites too, so an app server that restarted meanwhile still
// ends theirs.
func (m *Device) deviceBack(ctx context.Context) {
	rows, err := Rows(ctx, m.hub.db, "SELECT DISTINCT host_session_id FROM device_invites WHERE device_id=? AND ended_at IS NULL AND host_session_id IS NOT NULL", m.id)
	if err != nil {
		m.hub.log.Error("hosts not read", "device", m.id, "err", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range rows {
		if s, _ := r.String("host_session_id"); s != "" {
			if _, ok := m.hosts[s]; !ok {
				m.hosts[s] = time.Time{}
			}
		}
	}
	now := time.Now()
	for s := range m.hosts {
		if m.here(s) {
			m.hosts[s] = time.Time{}
		} else {
			m.hosts[s] = now
		}
	}
	m.arm()
}

// arm sets the timer for the first host whose minute runs out. Called with
// the lock held.
func (m *Device) arm() {
	var first time.Time
	for _, at := range m.hosts {
		if !at.IsZero() && (first.IsZero() || at.Before(first)) {
			first = at
		}
	}
	if first.IsZero() {
		return
	}
	wait := time.Until(first.Add(grace))
	if m.hostTimer != nil {
		m.hostTimer.Stop()
	}
	m.hostTimer = time.AfterFunc(max(wait, 0), func() { m.safely(func() { m.alarm(context.Background()) }) })
}

// alarm is a host's minute run out: every host gone a minute, with the
// Device here, has their open invites to this Device ended, a guest's
// Connections revoked with them, and the invitees' channels closed. With the
// Device gone, nothing ends: its coming back sets the minute again.
func (m *Device) alarm(ctx context.Context) {
	m.mu.Lock()
	if m.daemon == nil {
		m.mu.Unlock()
		return
	}
	now := time.Now()
	var gone []string
	for s, at := range m.hosts {
		if !at.IsZero() && !m.here(s) && now.Sub(at) >= grace {
			gone = append(gone, s)
		}
	}
	m.mu.Unlock()

	ended, err := m.endInvites(ctx, gone)
	if err != nil {
		// Tried again in a minute; standing holds the line meanwhile.
		m.hub.log.Error("invites not ended", "device", m.id, "err", err)
		m.mu.Lock()
		m.hostTimer = time.AfterFunc(grace, func() { m.safely(func() { m.alarm(context.Background()) }) })
		m.mu.Unlock()
		return
	}
	m.mu.Lock()
	for _, s := range gone {
		delete(m.hosts, s)
	}
	for s, at := range m.hosts {
		if !at.IsZero() && m.here(s) {
			m.hosts[s] = time.Time{}
		}
	}
	m.arm()
	m.mu.Unlock()
	if err := m.closeInvitees(ctx, ended, "Host disconnected."); err != nil {
		m.hub.log.Error("invitees not closed", "device", m.id, "err", err)
	}
}

// endInvites ends these hosts' open invites to this Device and revokes the
// guests' Connections they gave, as Remove does to one. It answers the
// invites ended.
func (m *Device) endInvites(ctx context.Context, hosts []string) ([]string, error) {
	if len(hosts) == 0 {
		return nil, nil
	}
	tx, err := m.hub.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	rows, err := Rows(ctx, tx, "UPDATE device_invites SET ended_at=? WHERE device_id=? AND ended_at IS NULL AND host_session_id IN ("+Placeholders(len(hosts))+") RETURNING id",
		append([]any{now, m.id}, Strings(hosts)...)...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, r := range rows {
		id, _ := r.String("id")
		ids = append(ids, id)
	}
	if len(ids) > 0 {
		if _, err := tx.ExecContext(ctx, "UPDATE sessions SET revoked_at=? WHERE kind='guest' AND revoked_at IS NULL AND invite_id IN ("+Placeholders(len(ids))+")",
			append([]any{now}, Strings(ids)...)...); err != nil {
			return nil, err
		}
	}
	return ids, tx.Commit()
}

// InvitesEnded is the app server's Remove: one invite ended there, and its
// invitees' channels closed now.
func (h *Hub) InvitesEnded(ctx context.Context, deviceID string, inviteIDs []string, reason string) error {
	if reason == "" {
		reason = "Disconnected."
	}
	return h.device(deviceID).closeInvitees(ctx, inviteIDs, reason)
}

// closeInvitees checks again, with the app server, the channels the invitees of
// these invites hold here, a guest's Connections and every Connection of an
// invited member, and closes those that no longer stand. A member who reaches
// the Device some other way keeps theirs.
func (m *Device) closeInvitees(ctx context.Context, inviteIDs []string, reason string) error {
	if len(inviteIDs) == 0 {
		return nil
	}
	in := Placeholders(len(inviteIDs))
	args := Strings(inviteIDs)
	rows, err := Rows(ctx, m.hub.db, `SELECT id FROM sessions WHERE invite_id IN (`+in+`)
		UNION SELECT sessions.id FROM device_invites JOIN sessions ON sessions.user_id=device_invites.user_id
		WHERE device_invites.id IN (`+in+`) AND device_invites.user_id IS NOT NULL`, append(args, args...)...)
	if err != nil {
		return err
	}
	only := map[string]bool{}
	for _, r := range rows {
		id, _ := r.String("id")
		only[id] = true
	}
	if len(only) == 0 {
		return nil
	}
	return m.recheck(ctx, only, reason)
}

// Offer is what a Device is handed: its Policy's levels, for both
// audiences, never either standing instruction or the description; and the
// hash the app server keeps for it.
type Offer struct {
	Policy map[string]string `json:"policy"`
	Hash   *string           `json:"hash"`
}

// OfferFor is the Policy as a Device is handed it, under hash.
func OfferFor(ctx context.Context, q Querier, policyID string, hash string) (Offer, error) {
	none := Offer{}
	if policyID == "" {
		return none, nil
	}
	row, err := One(ctx, q, "SELECT "+PolicyCols+" FROM policies WHERE id=?", policyID)
	if err != nil || row == nil {
		return none, err
	}
	if hash == "" {
		hash, _ = row.String("hash")
	}
	p := PolicyOf(row)
	handed := map[string]string{"id": p.ID, "name": p.Name}
	for k, v := range p.Levels {
		handed[k] = v
	}
	return Offer{Policy: handed, Hash: &hash}, nil
}

// assigned is the Policy the Device is assigned now, as it is offered, or
// nil where it has none the app server has hashed.
func (h *Hub) assigned(ctx context.Context, deviceID string) (*Offer, error) {
	var policyID string
	var hash sql.NullString
	err := h.db.QueryRowContext(ctx, "SELECT devices.policy_id,policies.hash FROM devices JOIN policies ON policies.id=devices.policy_id WHERE devices.id=?", deviceID).
		Scan(&policyID, &hash)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !hash.Valid) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	o, err := OfferFor(ctx, h.db, policyID, hash.String)
	return &o, err
}

// send offers a Policy, not gives it. A Device not taking updates keeps what
// it holds and remembers what it was offered, so its verdict stays about the
// Policy it is assigned now. One over 8 MiB is not sent, and so not offered.
// What was offered is noted under the lock it is queued in, so its answer
// cannot be read first.
func (m *Device) send(d *daemon, o Offer) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.offer("policy.set", o) && o.Hash != nil {
		d.offered, d.pending = *o.Hash, true
	}
}

// reported is what the Device says it holds, when that changes there and in
// answer to an offer: written only when it changed. An answer to an offer
// offers nothing back. A Device saying it holds another than its Policy is
// offered it, unless an offer of it is still unanswered, or one not taking
// updates was offered it already.
func (m *Device) reported(ctx context.Context, d *daemon, holds string, accepts, offer bool) error {
	var policyID, held, hash sql.NullString
	err := m.hub.db.QueryRowContext(ctx, `SELECT devices.policy_id,device_connections.policy_hash,policies.hash FROM devices
		JOIN device_connections ON device_connections.device_id=devices.id AND device_connections.protocol='daemon'
		LEFT JOIN policies ON policies.id=devices.policy_id WHERE devices.id=?`, m.id).Scan(&policyID, &held, &hash)
	// A deleted Device has nothing written and nothing offered.
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if holds != held.String || (holds == "") != !held.Valid {
		if _, err := m.hub.db.ExecContext(ctx, "UPDATE device_connections SET policy_hash=? WHERE device_id=? AND protocol='daemon'", orNil(holds), m.id); err != nil {
			return err
		}
	}
	d.mu.Lock()
	if !offer {
		d.pending = false
	}
	offered, pending := d.offered, d.pending
	d.mu.Unlock()
	if !offer || !policyID.Valid || !hash.Valid || holds == hash.String {
		return nil
	}
	if offered == hash.String && (pending || !accepts) {
		return nil
	}
	return m.requested(ctx, d)
}

// requested is the Policy the Device is assigned offered, whatever it holds
// and whether it takes updates: Get Policy, pressed at the Device, asks for
// it this way.
func (m *Device) requested(ctx context.Context, d *daemon) error {
	o, err := m.hub.assigned(ctx, m.id)
	if err != nil || o == nil {
		return err
	}
	m.send(d, *o)
	return nil
}
