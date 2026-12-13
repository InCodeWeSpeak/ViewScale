package device_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/direct"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/seal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/device"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/tests/viewer"
)

// Every kind of channel takes one of the same places, and there are
// MaxChannels of them: the next is refused, and a channel opened again under
// its own id takes no second place.
func TestChannelsCounted(t *testing.T) {
	d := device.New(device.Config{})
	for i := range device.MaxChannels {
		audience := wire.AudiencePerson
		if i%2 == 1 {
			audience = wire.AudienceAgent
		}
		if !d.AddChannel(&device.Channel{ChannelID: strconv.Itoa(i), OpenedAs: audience}) {
			t.Fatalf("channel %d refused", i+1)
		}
	}
	if d.AddChannel(&device.Channel{ChannelID: "one more", OpenedAs: wire.AudienceAgent}) {
		t.Fatal("one past the limit was taken")
	}
	if !d.AddChannel(&device.Channel{ChannelID: "0", OpenedAs: wire.AudiencePerson}) {
		t.Fatal("a channel already open was refused its own place")
	}
}

// What a client sends is only queued where it arrives, nothing of it handled
// there: the highest priority first, ties in the order they came, and
// anything not in the table dropped.
func TestHeardQueuesByPriority(t *testing.T) {
	d := device.New(device.Config{})
	c := &device.Channel{ChannelID: "c", Allow: lanes.NewAllowance(), Inbox: lanes.NewQueue[device.Inbound]()}
	for _, method := range []string{"files.list", "screen.start", "chat.create", "screen.ask", "no.such", "channel.ping", "audio.ask", "files.get"} {
		frame, err := wire.Message(wire.AudiencePerson, method, map[string]any{"n": 2})
		if err != nil {
			t.Fatal(err)
		}
		d.Heard(c, frame)
	}
	d.Heard(c, wire.Framed(wire.FrameFile, []byte("chunk")))
	var got []string
	for {
		in, ok := c.Inbox.Get()
		if !ok {
			break
		}
		if in.Kind == wire.FrameFile {
			got = append(got, "file:"+string(in.Body))
		} else {
			got = append(got, in.M.Method)
		}
	}
	want := []string{"screen.ask", "audio.ask", "screen.start", "chat.create", "channel.ping", "files.list", "files.get", "file:chunk"}
	if !slices.Equal(got, want) {
		t.Fatalf("taken %q, not %q", got, want)
	}
}

// startWorker gives a channel built by a test its queue and its worker.
func startWorker(t *testing.T, d *device.Daemon, c *device.Channel) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	c.Ctx, c.Stop = ctx, stop
	c.Inbox = lanes.NewQueue[device.Inbound]()
	go d.Work(c)
}

// replyOf is a JSON-RPC reply as it crosses the wire.
type replyOf[R any] struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Result  *R     `json:"result"`
	Error   *struct {
		Code    int       `json:"code"`
		Message string    `json:"message"`
		Reason  wire.Code `json:"reason"`
	} `json:"error"`
}

// replyingChannel is a channel with its worker, whose every frame sent back is
// put on the channel it answers.
func replyingChannel(t *testing.T, d *device.Daemon, c *device.Channel) chan []byte {
	t.Helper()
	c.Allow = lanes.NewAllowance()
	sent := make(chan []byte, 16)
	fitted(d, c)
	c.Lanes = lanes.NewLanes(nil, func(plain []byte, _ bool) error { sent <- plain; return nil },
		func() *direct.Direct { return nil }, c.Allow)
	t.Cleanup(c.Lanes.Close)
	startWorker(t, d, c)
	return sent
}

// call sends one call on c, and reads the reply to it into R.
func call[R any](t *testing.T, d *device.Daemon, c *device.Channel, sent chan []byte, id int64, method string, params any) replyOf[R] {
	t.Helper()
	return callAs[R](t, d, c, sent, wire.AudiencePerson, id, method, params)
}

// callAs is call said for audience a.
func callAs[R any](t *testing.T, d *device.Daemon, c *device.Channel, sent chan []byte, a wire.Audience, id int64, method string, params any) replyOf[R] {
	t.Helper()
	frame, err := wire.CallMessage(a, id, method, params)
	if err != nil {
		t.Fatal(err)
	}
	d.Heard(c, frame)
	for deadline := time.After(2 * time.Second); ; {
		select {
		case plain := <-sent:
			var m replyOf[R]
			if plain[0] != wire.FrameMessage || json.Unmarshal(plain[1:], &m) != nil {
				t.Fatalf("answered %q", plain)
			}
			if m.Method != "" {
				// A notification said meanwhile, not the reply.
				continue
			}
			if m.JSONRPC != "2.0" || m.ID != id {
				t.Fatalf("answered %s", plain[1:])
			}
			return m
		case <-deadline:
			t.Fatalf("%s: no reply", method)
		}
	}
}

// channel.ping is a call, answered in its turn by the channel's worker with
// the same id, and with when it was read and answered.
func TestPingAnsweredWithItsID(t *testing.T) {
	d := device.New(device.Config{})
	c := &device.Channel{ChannelID: "c"}
	sent := replyingChannel(t, d, c)
	m := call[wire.ChannelPongParams](t, d, c, sent, 7, "channel.ping", struct{}{})
	if m.Error != nil || m.Result == nil || m.Result.Arrived == 0 || m.Result.Answered < m.Result.Arrived {
		t.Fatalf("answered %+v", m)
	}
}

// A call to a method there is not, or one a Jump Device's channel may not
// make, is answered "Method not found." with its own id; the same sent as a
// notification is answered by nothing.
func TestUnknownCallAnsweredNoMethod(t *testing.T) {
	for _, tc := range []struct {
		name       string
		jumpDevice *wire.JumpDevice
		method     string
	}{
		{"no such method", nil, "no.such"},
		{"not on a Jump Device", &wire.JumpDevice{ID: "mch_r", Protocol: "ssh"}, "files.list"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := device.New(device.Config{})
			c := &device.Channel{ChannelID: "c", JumpDevice: tc.jumpDevice}
			sent := replyingChannel(t, d, c)
			frame, err := wire.Message(wire.AudiencePerson, tc.method, struct{}{})
			if err != nil {
				t.Fatal(err)
			}
			d.Heard(c, frame)
			m := call[struct{}](t, d, c, sent, 41, tc.method, struct{}{})
			if m.Result != nil || m.Error == nil || m.Error.Code != wire.CodeNoMethod {
				t.Fatalf("answered %+v", m)
			}
			select {
			case plain := <-sent:
				t.Fatalf("the notification was answered too: %s", plain[1:])
			case <-time.After(50 * time.Millisecond):
			}
		})
	}
}

// A call refused comes back as an error with the call's own id: Off refuses
// it at once, with the reason and the code that says asking again changes
// nothing, and nothing else is said.
func TestRefusedCallAnsweredWithItsID(t *testing.T) {
	d, _ := askingDaemon(false, wire.PolicyForDevice{PersonScreenView: wire.LevelOff, PersonCommands: wire.LevelOff})
	c := &device.Channel{ChannelID: "c", OpenedAs: wire.AudiencePerson}
	sent := replyingChannel(t, d, c)
	d.AddChannel(c)
	for i, method := range []string{"screen.start", "session.open"} {
		m := call[struct{}](t, d, c, sent, int64(10+i), method, struct{}{})
		if m.Result != nil || m.Error == nil || m.Error.Code != wire.CodeRefused || m.Error.Reason != wire.CodeNotAllowed {
			t.Fatalf("%s answered %+v", method, m)
		}
	}
	select {
	case plain := <-sent:
		t.Fatalf("said more: %s", plain[1:])
	case <-time.After(50 * time.Millisecond):
	}
}

// A call whose params do not read is answered "Invalid params.".
func TestCallWithBadParams(t *testing.T) {
	d, _ := askingDaemon(false, wire.PolicyForDevice{PersonCommands: wire.LevelAllow})
	c := &device.Channel{ChannelID: "c", OpenedAs: wire.AudiencePerson}
	sent := replyingChannel(t, d, c)
	d.AddChannel(c)
	m := call[struct{}](t, d, c, sent, 3, "chat.create", map[string]any{"text": 5})
	if m.Error == nil || m.Error.Code != wire.CodeBadParams {
		t.Fatalf("answered %+v", m)
	}
}

// A message's params are read before its handler sees them: none at all is the
// empty value, and params that do not read drop the message.
func TestOnReadsParamsOrDrops(t *testing.T) {
	var got []string
	handle := device.On(func(_ *device.Daemon, _ *device.Side, p wire.ChatSayParams) { got = append(got, p.Text) })
	for _, params := range []string{`{"text":"hi"}`, ``, `{"text":`, `{"text":5}`} {
		handle(nil, nil, wire.ChannelMessage{Params: json.RawMessage(params)})
	}
	if !slices.Equal(got, []string{"hi", ""}) {
		t.Fatalf("handed on %q", got)
	}
}

// An agent's ask is refused in words when its channel is not held, when there
// is no such ask, and when what it carries does not read.
func TestAgentAskRefusals(t *testing.T) {
	d := device.New(device.Config{})
	d.AddChannel(d.Prepare(&device.Channel{ChannelID: "held", OpenedAs: wire.AudienceAgent, Keys: testKeys(t, "held"), Allow: lanes.NewAllowance()}, wire.AudienceAgent).Channel)
	for _, tc := range []struct {
		channel, method string
		params          json.RawMessage
		want            string
	}{
		{"gone", "chat.list", nil, "Channel not found."},
		{"held", "no.such", nil, "Unknown method: no.such."},
		{"held", "screen.use", json.RawMessage(`{}`), "actions is required."},
	} {
		if _, err := agentAsk(d, tc.channel, tc.method, tc.params); err == nil || err.Error() != tc.want {
			t.Errorf("%s on %s: %v, not %q", tc.method, tc.channel, err, tc.want)
		}
	}
	// An ask not sealed with the channel's keys is refused unread.
	if _, err := d.AgentAsk(wire.AgentAskParams{ChannelID: "held", Sealed: wire.B64.EncodeToString([]byte("not sealed at all"))}); err == nil || !strings.Contains(err.Error(), "sealed must be") {
		t.Errorf("an unsealed ask: %v", err)
	}
}

// testKeys are keys for a channel a test builds itself.
func testKeys(t *testing.T, channel string) *seal.ChannelKeys {
	t.Helper()
	a, _ := ecdh.X25519().GenerateKey(rand.Reader)
	b, _ := ecdh.X25519().GenerateKey(rand.Reader)
	keys, err := seal.ChannelKeysFor(a, b.PublicKey().Bytes(), channel)
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

// agentAsk is an agent's ask as the app server sends it, sealed with the
// channel's keys, and the answer opened. The channel's own keys seal toward
// the Device as the app server's do, since both ends derive the same two.
func agentAsk(d *device.Daemon, channel, method string, params json.RawMessage) (any, error) {
	plain, _ := json.Marshal(wire.AgentAsk{Method: method, Params: params, Audience: wire.AudienceAgent})
	p := wire.AgentAskParams{ChannelID: channel}
	c := d.Channel(channel)
	if c != nil && c.Keys != nil {
		sealed, _ := c.Keys.SealToDeviceBytes(plain)
		p.Sealed = wire.B64.EncodeToString(sealed)
	}
	out, err := d.AgentAsk(p)
	if err != nil {
		return nil, err
	}
	raw, _ := wire.B64.DecodeString(out.(map[string]string)["sealed"])
	opened, err := c.Keys.OpenFromDeviceBytes(raw)
	if err != nil {
		return nil, err
	}
	var result any
	return result, json.Unmarshal(opened, &result)
}

// ---- the screen's pace ----

// fitted gives a channel built by a test what OpenChannel gives it.
// Its side is the audience it opened as, a person's where it says none.
func fitted(d *device.Daemon, c *device.Channel) *device.Side {
	if c.OpenedAs == "" {
		c.OpenedAs = wire.AudiencePerson
	}
	return d.Prepare(c, c.OpenedAs)
}

// A direct path set up over a channel as a viewer sets one up, through an app server
// path faked in memory that carries the offer, the answer and every candidate
// sealed. The offer waits behind one already being set up, so the viewer's
// candidates that follow it are held, and handed to its path once it is
// answered; one for any other setup is dropped. The answer goes at once,
// though a STUN server that never answers holds gathering up for five
// seconds, and both ends move onto the path: with the Device's candidates
// reaching the viewer, and with none of them, on the viewer's held ones alone.
func TestDirectSetUpOverTheChannel(t *testing.T) {
	for _, theirs := range []bool{true, false} {
		t.Run(map[bool]string{true: "both ends' candidates", false: "the held ones alone"}[theirs], func(t *testing.T) {
			directOverTheChannel(t, theirs)
		})
	}
}

func directOverTheChannel(t *testing.T, deviceCandidates bool) {
	quiet, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer quiet.Close()
	servers := []wire.ICEServer{{URLs: []string{"stun:" + quiet.LocalAddr().String()}}}
	viewerKey, _ := ecdh.X25519().GenerateKey(rand.Reader)
	deviceKey, _ := ecdh.X25519().GenerateKey(rand.Reader)
	deviceKeys, err := seal.ChannelKeysFor(deviceKey, viewerKey.PublicKey().Bytes(), "c")
	if err != nil {
		t.Fatal(err)
	}
	viewerKeys, err := seal.ChannelKeysFor(viewerKey, deviceKey.PublicKey().Bytes(), "c")
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	defer close(done)
	toDevice, toViewer := make(chan []byte, 256), make(chan []byte, 256)
	pass := func(to chan []byte) func([]byte) {
		return func(sealed []byte) {
			select {
			case to <- sealed:
			case <-done:
			}
		}
	}

	d := device.New(device.Config{})
	c := fitted(d, &device.Channel{ChannelID: "c", Keys: deviceKeys, Ice: servers, Allow: lanes.NewAllowance()}).Channel
	startWorker(t, d, c)
	dropped := atomic.Int32{}
	c.Lanes = lanes.NewLanes(deviceKeys.SealToViewerBytes, func(sealed []byte, _ bool) error {
		if !deviceCandidates {
			if plain, err := viewerKeys.OpenFromDeviceBytes(sealed); err == nil && plain[0] == wire.FrameMessage {
				if method, _ := viewer.Said(plain[1:]); method == "p2p.candidate" {
					dropped.Add(1)
					return nil
				}
			}
		}
		pass(toViewer)(sealed)
		return nil
	}, func() *direct.Direct { return d.DirectOf(c) }, c.Allow)
	defer c.Lanes.Close()
	d.AddChannel(c)
	defer func() { d.DirectOf(c).Close() }()
	go func() {
		for {
			select {
			case sealed := <-toDevice:
				d.Heard(c, sealed)
			case <-done:
				return
			}
		}
	}()

	ch := &viewer.Channel{Keys: viewerKeys, ICEServers: servers}
	ch.Lanes = lanes.NewLanes(viewerKeys.SealToDeviceBytes, func(sealed []byte, _ bool) error {
		pass(toDevice)(sealed)
		return nil
	}, ch.Direct, lanes.NewAllowance())
	ch.Lanes.As = wire.AudiencePerson
	defer ch.Lanes.Close()
	answered := make(chan time.Time, 1)
	heard := atomic.Int32{}
	go func() {
		for {
			select {
			case sealed := <-toViewer:
				in, err := ch.Receive(sealed)
				if err != nil {
					t.Errorf("a frame did not open: %v", err)
					continue
				}
				switch in.Method {
				case "p2p.answer":
					answered <- time.Now()
				case "p2p.candidate":
					heard.Add(1)
				}
			case <-done:
				return
			}
		}
	}()

	// A setup is already under way, so the offer waits and its candidates are
	// held.
	c.Paths.Offering.Store(true)
	direct, err := ch.GoDirect(pass(toViewer), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer direct.Close()
	setup := c.Paths.Offered
	held := func() []string {
		s := setup()
		if s == nil {
			return nil
		}
		return s.Held()
	}
	waitUntil(t, 2*time.Second, func() bool { return len(held()) > 0 })
	// The rest of the viewer's own addresses, found at the same moment.
	time.Sleep(300 * time.Millisecond)
	before := held()
	stale := "candidate:1 1 udp 2130706431 192.0.2.1 9 typ host"
	c.Paths.Candidate(wire.CandidateParams{Setup: setup().ID() + 1, Candidate: stale})
	if after := held(); len(after) != len(before) || slices.Contains(after, stale) {
		t.Fatalf("a candidate for another setup was held: %q", after)
	}

	released := time.Now()
	go c.Paths.Offers()
	select {
	case at := <-answered:
		if took := at.Sub(released); took > time.Second {
			t.Fatalf("the answer took %s", took)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no answer")
	}
	waitUntil(t, 10*time.Second, func() bool { return direct.Sending() && d.DirectOf(c).Sending() })
	s := setup()
	if s.Path() != d.DirectOf(c) || len(s.Held()) != 0 {
		t.Fatal("the held candidates were not handed to the path")
	}
	if deviceCandidates && heard.Load() == 0 || !deviceCandidates && dropped.Load() == 0 {
		t.Fatal("the Device trickled no candidate")
	}
}

// waitUntil waits for ok, up to wait.
func waitUntil(t *testing.T, wait time.Duration, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out")
}

// ---- what the person at the computer is asked, and what they allow ----

// askedUI stands in for the person at the computer: every question is put on
// asked, and answered with what is sent on said, or not at all once the wait
// runs out or the question is put away.
type askedUI struct {
	asked chan wire.Question
	said  chan wire.Choice
}

func (u *askedUI) Ask(q wire.Question, wait time.Duration, gone <-chan struct{}) (wire.Choice, string) {
	u.asked <- q
	select {
	case said := <-u.said:
		return said, `LAB\tester`
	case <-time.After(wait):
	case <-gone:
	}
	return wire.ChoiceNone, ""
}

func (u *askedUI) Status(string) {}
func (u *askedUI) Log(string)    {}

// next is the next question put to the person at the computer, or a failure
// when none is.
func (u *askedUI) next(t *testing.T) wire.Question {
	t.Helper()
	select {
	case q := <-u.asked:
		return q
	case <-time.After(2 * time.Second):
		t.Fatal("nobody was asked")
	}
	return wire.Question{}
}

// none is that nobody has been asked.
func (u *askedUI) none(t *testing.T) {
	t.Helper()
	select {
	case q := <-u.asked:
		t.Fatalf("asked %+v", q)
	default:
	}
}

// askingDaemon is a Device holding this Policy, installed or a temporary
// session, whose person at the computer is the askedUI.
func askingDaemon(installed bool, held wire.PolicyForDevice) (*device.Daemon, *askedUI) {
	ui := &askedUI{asked: make(chan wire.Question, 16), said: make(chan wire.Choice, 16)}
	mode := device.Temporary
	if installed {
		mode = device.Installed
	}
	d := device.New(device.Config{Mode: mode, UI: ui})
	d.Policy().Change(func(f *store.PolicyFile) { f.Policy = &held })
	return d, ui
}

// opening is one channel asked for by this account, sealed: a person's, or
// an agent's with the key the app server holds for it.
func opening(t *testing.T, id string, audience wire.Audience, user string) wire.ChannelOpenParams {
	t.Helper()
	p := wire.ChannelOpenParams{ChannelID: id, Audience: audience, Who: "Maya Lin", Email: "maya@example.com", UserID: user, Client: "browser"}
	if audience == wire.AudienceAgent {
		p.Client = "agent"
	}
	viewer, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p.ViewerKey = wire.B64.EncodeToString(viewer.PublicKey().Bytes())
	return p
}

// openAside opens a channel without waiting for it, and answers how it went.
func openAside(d *device.Daemon, p wire.ChannelOpenParams) chan error {
	done := make(chan error, 1)
	go func() {
		_, err := d.OpenChannel(p)
		done <- err
	}()
	return done
}

func opened(t *testing.T, done chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the open never ended")
	}
	return nil
}

// shorter makes the wait for an answer this, for one test.
func shorter(t *testing.T, wait time.Duration) {
	was := store.AskWait
	store.AskWait = wait
	t.Cleanup(func() { store.AskWait = was })
}

// Connect prompt: the first channel waits for the person at the computer, who
// is told who it is, by name and address; unanswered it is refused "No
// answer." once the wait runs out, and holds no place.
func TestConnectWaitsThenNoAnswer(t *testing.T) {
	shorter(t, 300*time.Millisecond)
	d, ui := askingDaemon(true, wire.PolicyForDevice{PersonConnect: wire.LevelPrompt})
	began := time.Now()
	done := openAside(d, opening(t, "c1", wire.AudiencePerson, "usr_maya"))
	if q := ui.next(t); !q.Connecting() || q.Audience != wire.AudiencePerson || q.Who != "Maya Lin <maya@example.com>" || !slices.Equal(q.Offers, wire.OffersAllow) {
		t.Fatalf("asked %+v", q)
	}
	if err := opened(t, done); err == nil || err.Error() != wire.ErrNoAnswer.Error() {
		t.Fatalf("opened with %v, not %q", err, wire.ErrNoAnswer.Error())
	}
	if took := time.Since(began); took < 300*time.Millisecond {
		t.Fatalf("refused after %v, before the wait ran out", took)
	}
	if n := d.OpenCount(); n != 0 {
		t.Fatalf("%d channels open", n)
	}
}

// Deny refuses it "User refused.", and nobody signed in to ask refuses it at
// once.
func TestConnectDeclinedOrNobodyToAsk(t *testing.T) {
	d, ui := askingDaemon(true, wire.PolicyForDevice{AgentConnect: wire.LevelPrompt})
	for _, tc := range []struct {
		said wire.Choice
		want string
	}{{wire.ChoiceDeny, wire.ErrDeclined.Error()}, {wire.ChoiceNobody, "Approval unavailable: no user is signed in."}} {
		ui.said <- tc.said
		err := opened(t, openAside(d, opening(t, "c-"+string(tc.said), wire.AudienceAgent, "usr_maya")))
		if err == nil || err.Error() != tc.want {
			t.Fatalf("%s: opened with %v, not %q", tc.said, err, tc.want)
		}
		if q := ui.next(t); q.Audience != wire.AudienceAgent || window.Asking(q) != "An agent acting for Maya Lin <maya@example.com> wants to connect to this computer." {
			t.Fatalf("asked %q", window.Asking(q))
		}
	}
	if n := d.OpenCount(); n != 0 {
		t.Fatalf("%d channels open", n)
	}
}

// Connect off refuses every channel of that audience, naming the setting,
// without a question, and lets the other audience in.
func TestConnectOffRefuses(t *testing.T) {
	d, ui := askingDaemon(true, wire.PolicyForDevice{PersonConnect: wire.LevelOff, AgentConnect: wire.LevelAllow})
	if err := opened(t, openAside(d, opening(t, "p1", wire.AudiencePerson, "usr_maya"))); err == nil || err.Error() != "Not allowed by Policy: person_connect is off." {
		t.Fatalf("opened with %v", err)
	}
	if err := opened(t, openAside(d, opening(t, "a1", wire.AudienceAgent, "usr_maya"))); err != nil {
		t.Fatal(err)
	}
	ui.none(t)
}

// Once one is let in, the rest of its audience join without asking, whoever
// they are, until every channel is gone; then the next is asked about again.
// The other audience is asked about on its own: a person's Allow never lets an
// agent in.
func TestConnectAllowedLetsItsAudienceIn(t *testing.T) {
	d, ui := askingDaemon(true, wire.PolicyForDevice{PersonConnect: wire.LevelPrompt, AgentConnect: wire.LevelPrompt})
	ui.said <- wire.ChoiceAllow
	if err := opened(t, openAside(d, opening(t, "c1", wire.AudiencePerson, "usr_maya"))); err != nil {
		t.Fatal(err)
	}
	ui.next(t)
	if err := opened(t, openAside(d, opening(t, "c2", wire.AudiencePerson, "usr_other"))); err != nil {
		t.Fatal(err)
	}
	ui.none(t)
	done := openAside(d, opening(t, "c3", wire.AudienceAgent, "usr_maya"))
	if q := ui.next(t); q.Audience != wire.AudienceAgent {
		t.Fatalf("asked %+v", q)
	}
	ui.said <- wire.ChoiceAllow
	if err := opened(t, done); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"c1", "c2"} {
		d.CloseChannel(id, nil)
	}
	// One is still open, so the session goes on and the next person joins.
	if err := opened(t, openAside(d, opening(t, "c4", wire.AudiencePerson, "usr_maya"))); err != nil {
		t.Fatal(err)
	}
	ui.none(t)
	for _, id := range []string{"c3", "c4"} {
		d.CloseChannel(id, nil)
	}
	done = openAside(d, opening(t, "c5", wire.AudiencePerson, "usr_maya"))
	ui.next(t)
	ui.said <- wire.ChoiceAllow
	if err := opened(t, done); err != nil {
		t.Fatal(err)
	}
}

// A temporary session asks as an install does, since the Policy says to.
func TestConnectAskedOnASessionToo(t *testing.T) {
	d, ui := askingDaemon(false, wire.PolicyForDevice{PersonConnect: wire.LevelPrompt})
	done := openAside(d, opening(t, "c1", wire.AudiencePerson, "usr_maya"))
	ui.next(t)
	ui.said <- wire.ChoiceAllow
	if err := opened(t, done); err != nil {
		t.Fatal(err)
	}
}

// Stop allowing takes every Allow back, Connect included: the next channel is
// asked about although one is still open.
func TestStopAllowing(t *testing.T) {
	d, ui := askingDaemon(true, wire.PolicyForDevice{PersonConnect: wire.LevelPrompt})
	ui.said <- wire.ChoiceAllow
	if err := opened(t, openAside(d, opening(t, "c1", wire.AudiencePerson, "usr_maya"))); err != nil {
		t.Fatal(err)
	}
	ui.next(t)
	if !d.AnyApproved() {
		t.Fatal("nothing allowed after an Allow")
	}
	d.StopAllowing()
	done := openAside(d, opening(t, "c2", wire.AudiencePerson, "usr_maya"))
	ui.next(t)
	ui.said <- wire.ChoiceDeny
	if err := opened(t, done); err == nil || err.Error() != wire.ErrDeclined.Error() {
		t.Fatalf("opened with %v, not %q", err, wire.ErrDeclined.Error())
	}
}

// A channel let in without asking -- a person whose Connect is allow -- lets
// no agent in: an agent whose Connect is prompt is still asked about while the
// person is on. Once it is allowed the next agent joins, and every channel
// gone, the next agent is asked about again.
func TestConnectUnaskedLetsNobodyIn(t *testing.T) {
	d, ui := askingDaemon(true, wire.PolicyForDevice{PersonConnect: wire.LevelAllow, AgentConnect: wire.LevelPrompt})
	if err := opened(t, openAside(d, opening(t, "p1", wire.AudiencePerson, "usr_maya"))); err != nil {
		t.Fatal(err)
	}
	ui.none(t)
	done := openAside(d, opening(t, "a1", wire.AudienceAgent, "usr_maya"))
	if q := ui.next(t); !q.Connecting() || q.Audience != wire.AudienceAgent {
		t.Fatalf("asked %+v", q)
	}
	ui.said <- wire.ChoiceAllow
	if err := opened(t, done); err != nil {
		t.Fatal(err)
	}
	if err := opened(t, openAside(d, opening(t, "a2", wire.AudienceAgent, "usr_omar"))); err != nil {
		t.Fatal(err)
	}
	ui.none(t)
	for _, id := range []string{"p1", "a1", "a2"} {
		d.CloseChannel(id, nil)
	}
	if err := opened(t, openAside(d, opening(t, "p2", wire.AudiencePerson, "usr_maya"))); err != nil {
		t.Fatal(err)
	}
	done = openAside(d, opening(t, "a3", wire.AudienceAgent, "usr_maya"))
	ui.next(t)
	ui.said <- wire.ChoiceDeny
	if err := opened(t, done); err == nil || err.Error() != wire.ErrDeclined.Error() {
		t.Fatalf("opened with %v, not %q", err, wire.ErrDeclined.Error())
	}
}

// One question at a time: two opens arriving together with none open ask once,
// and the second joins once the first is let in.
func TestConnectAsksOnceForOpensTogether(t *testing.T) {
	d, ui := askingDaemon(true, wire.PolicyForDevice{PersonConnect: wire.LevelPrompt})
	first := openAside(d, opening(t, "c1", wire.AudiencePerson, "usr_maya"))
	ui.next(t)
	second := openAside(d, opening(t, "c2", wire.AudiencePerson, "usr_maya"))
	time.Sleep(50 * time.Millisecond)
	ui.none(t)
	ui.said <- wire.ChoiceAllow
	for _, done := range []chan error{first, second} {
		if err := opened(t, done); err != nil {
			t.Fatal(err)
		}
	}
	ui.none(t)
	if n := d.OpenCount(); n != 2 {
		t.Fatalf("%d channels open, not 2", n)
	}
}

// A channel the app server closes while it waits stops waiting, and its question
// is put away.
func TestConnectWaitEndsWithItsChannel(t *testing.T) {
	d, ui := askingDaemon(true, wire.PolicyForDevice{PersonConnect: wire.LevelPrompt})
	done := openAside(d, opening(t, "c1", wire.AudiencePerson, "usr_maya"))
	ui.next(t)
	d.CloseChannel("c1", errors.New("the viewer went"))
	if err := opened(t, done); err == nil {
		t.Fatal("opened after its channel was closed")
	}
	if n := d.OpenCount(); n != 0 {
		t.Fatalf("%d channels open", n)
	}
}

// The Terminal on Prompt is asked about once for each audience: an agent's
// Allow lets every later read and type of every agent through without asking,
// never a person's, until every channel on the Device is gone.
func TestTerminalAskedOncePerAudience(t *testing.T) {
	d, ui := askingDaemon(false, wire.PolicyForDevice{
		AgentConnect: wire.LevelAllow, AgentCommands: wire.LevelPrompt,
	})
	if err := opened(t, openAside(d, opening(t, "a1", wire.AudienceAgent, "usr_maya"))); err != nil {
		t.Fatal(err)
	}
	read := func() error {
		_, err := agentAsk(d, "a1", "terminal.read", json.RawMessage(`{}`))
		return err
	}
	done := make(chan error, 1)
	go func() { done <- read() }()
	if q := ui.next(t); q.Kind != wire.KindCommands || q.Audience != wire.AudienceAgent {
		t.Fatalf("asked %+v", q)
	}
	ui.said <- wire.ChoiceAllow
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := read(); err != nil {
		t.Fatal(err)
	}
	ui.none(t)
	d.CloseChannel("a1", nil)
	if err := opened(t, openAside(d, opening(t, "a2", wire.AudienceAgent, "usr_maya"))); err != nil {
		t.Fatal(err)
	}
	go func() {
		_, err := agentAsk(d, "a2", "terminal.read", json.RawMessage(`{}`))
		done <- err
	}()
	ui.next(t)
	ui.said <- wire.ChoiceDeny
	if err := <-done; err == nil {
		t.Fatal("read after a Deny")
	}
}

// Files prompt asks once: an Allow holds for the session, for that audience.
// A Deny is never kept, and off refuses without asking.
func TestFilesAllowHoldsForTheSession(t *testing.T) {
	d, ui := askingDaemon(false, wire.PolicyForDevice{PersonConnect: wire.LevelAllow, PersonFiles: wire.LevelPrompt})
	if err := opened(t, openAside(d, opening(t, "p1", wire.AudiencePerson, "usr_maya"))); err != nil {
		t.Fatal(err)
	}
	c := d.Channel("p1")
	waited := 0
	ui.said <- wire.ChoiceDeny
	if why := d.Approval(c, wire.AudiencePerson, wire.KindFiles, func() { waited++ }); !errors.Is(why, wire.ErrDeclined) {
		t.Fatalf("denied: %q", why)
	}
	if q := ui.next(t); q.Kind != wire.KindFiles || window.Asking(q) != "Maya Lin <maya@example.com> wants to use the files on this computer." {
		t.Fatalf("asked %+v", q)
	}
	ui.said <- wire.ChoiceAllow
	if why := d.Approval(c, wire.AudiencePerson, wire.KindFiles, func() { waited++ }); why != nil {
		t.Fatalf("allowed: %q", why)
	}
	ui.next(t)
	if why := d.Approval(c, wire.AudiencePerson, wire.KindFiles, func() { waited++ }); why != nil {
		t.Fatalf("again: %q", why)
	}
	ui.none(t)
	if waited != 2 {
		t.Fatalf("said it waited %d times, not 2", waited)
	}
	d.Policy().Change(func(f *store.PolicyFile) { f.Policy.PersonFiles = wire.LevelOff })
	if why := d.Approval(c, wire.AudiencePerson, wire.KindFiles, func() {}); wire.CodeOf(why) != wire.CodeNotAllowed {
		t.Fatalf("off: %q", why)
	}
	ui.none(t)
}

// The screen is one question offering only what the Policy can grant, and
// View answered to a request for Control declines Control and keeps watching.
func TestScreenCardOffersWhatCanBeGranted(t *testing.T) {
	for _, tc := range []struct {
		name          string
		view, control wire.Level
		kind          wire.Kind
		want          []wire.Choice
	}{
		{"prompt, prompt, at the start", wire.LevelPrompt, wire.LevelPrompt, wire.KindScreenView, []wire.Choice{wire.ChoiceDeny, wire.ChoiceView, wire.ChoiceControl}},
		{"prompt, off", wire.LevelPrompt, wire.LevelOff, wire.KindScreenView, []wire.Choice{wire.ChoiceDeny, wire.ChoiceView}},
		{"allow, prompt, Control turned on", wire.LevelAllow, wire.LevelPrompt, wire.KindScreenControl, []wire.Choice{wire.ChoiceDeny, wire.ChoiceControl}},
		{"prompt, prompt, Control first", wire.LevelPrompt, wire.LevelPrompt, wire.KindScreenControl, []wire.Choice{wire.ChoiceDeny, wire.ChoiceView, wire.ChoiceControl}},
	} {
		d, _ := askingDaemon(false, wire.PolicyForDevice{PersonScreenView: tc.view, PersonScreenControl: tc.control})
		if got := d.ScreenOffers(wire.AudiencePerson, tc.kind); !slices.Equal(got, tc.want) {
			t.Errorf("%s: offers %v, want %v", tc.name, got, tc.want)
		}
	}

	d, ui := askingDaemon(false, wire.PolicyForDevice{PersonConnect: wire.LevelAllow, PersonScreenView: wire.LevelPrompt, PersonScreenControl: wire.LevelPrompt})
	if err := opened(t, openAside(d, opening(t, "p1", wire.AudiencePerson, "usr_maya"))); err != nil {
		t.Fatal(err)
	}
	c := d.Channel("p1")
	ui.said <- wire.ChoiceView
	if why := d.Approval(c, wire.AudiencePerson, wire.KindScreenControl, func() {}); !errors.Is(why, wire.ErrDeclined) {
		t.Fatalf("View to Control: %q", why)
	}
	ui.next(t)
	if d.Standing(wire.AudiencePerson, wire.KindScreenView) != wire.LevelAllow || d.Standing(wire.AudiencePerson, wire.KindScreenControl) != wire.LevelPrompt {
		t.Fatal("View did not keep watching alone")
	}
	ui.said <- wire.ChoiceControl
	if why := d.Approval(c, wire.AudiencePerson, wire.KindScreenControl, func() {}); why != nil {
		t.Fatalf("View and Control: %q", why)
	}
	if q := ui.next(t); !slices.Equal(q.Offers, []wire.Choice{wire.ChoiceDeny, wire.ChoiceControl}) || window.Asking(q) != "Maya Lin <maya@example.com> wants to control the screen." {
		t.Fatalf("asked %+v", q)
	}
	if d.Standing(wire.AudiencePerson, wire.KindScreenControl) != wire.LevelAllow {
		t.Fatal("View and Control not kept")
	}
}
