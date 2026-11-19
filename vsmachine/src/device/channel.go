package device

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/direct"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/elevate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/gate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/seal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/viewing"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/files"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/install"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/policy"
)

// Channel is one client's connection to this Device: a person's Connect page,
// a script with an API key, or an agent's one call. Everything that client
// does rides it -- the screen, chat, files -- each checked against the Policy when it
// is used rather than when the channel opened, so a level changed mid-session
// takes effect on the next use.
type Channel struct {
	Daemon    *Daemon
	ChannelID string
	Audience  wire.Audience
	// who is on the other end, for a line of chat to be attributed to and for
	// everybody on this Device to see: the account, its name and address, and
	// what it came in on.
	who    string
	email  string
	userID string
	client string
	// admitted is that the person at the computer let this channel in; it is
	// kept for the session, for its audience, once the channel has its place.
	admitted bool
	// mu is this channel's own lock, for what it has put aside while the
	// person at the computer is asked, its direct path, the offer of one
	// being set up, and whether it has closed.
	mu sync.Mutex
	// What this channel has put aside while the person at the computer is
	// asked, by the kind asked about (approvals.go).
	asking map[wire.Kind][]wire.ChannelMessage
	// When the client last said anything on it, in Unix seconds. A channel
	// that has gone quiet for channelIdle is closed.
	heardAt atomic.Int64
	Keys    *seal.ChannelKeys
	Lanes   *lanes.Lanes
	Ctx     context.Context
	Stop    context.CancelFunc
	// The direct path to the client, once one is offered and opens, and
	// whether the channel has closed, after which none is taken; how many
	// have dropped under the channel since it opened, and the ICE servers the
	// app server handed this end for the channel, which each offer is answered
	// with.
	direct *direct.Direct
	closed bool
	drops  atomic.Int32
	Ice    []wire.ICEServer
	// An offer of a direct path waiting to be set up, and whether one is being
	// set up now: one at a time, the latest replacing any that waits. setup is
	// the latest offered, waiting or not, which the client's candidates are
	// taken for.
	offer    atomic.Pointer[DirectSetup]
	Offering atomic.Bool
	setup    *DirectSetup
	// What the client sends, waiting for the channel's one worker: tagged and
	// queued by whichever loop read it, and taken highest priority first.
	Inbox *lanes.Queue[Inbound]
	// What every queue of this channel holds, in bytes, each way.
	Allow *lanes.Allowance

	// This channel at the Screen, and its files.
	seat  *viewing.Seat
	Files *files.Transfers
	// The Appliance this channel is for, nil for this Device, and its place
	// on the shared session, the Terminal or the Appliance's.
	Routed *wire.RoutedDevice
	line   *terminal.Line
	// This channel in the chat.
	party *chat.Party
}

// OpenChannel opens a client's one channel. It answers with what that client
// may use now, so the client can show what is there; each use is checked again
// when it arrives.
//
// It is the one way in. Every channel -- a person's page, a script with an API
// key, an agent's held channel -- opens here, is let in here
// where the Policy asks the person at the computer first, is counted here
// against MaxChannels, and is held to the same allowance.
func (d *Daemon) OpenChannel(p wire.ChannelOpenParams) (*wire.ChannelOpenOk, error) {
	var keys *seal.ChannelKeys
	var deviceKey string
	if p.ViewerKey != "" {
		raw, err := wire.B64.DecodeString(p.ViewerKey)
		if err != nil {
			return nil, wire.RefusedBy(wire.MustBe("bad_viewer_key", "viewer_key", "an X25519 public key in base64url"))
		}
		// A key of this Device's own for this channel alone, its public half
		// sent back with the answer. The private half derives the channel's
		// keys here and is never kept, so a recording of the channel stays
		// sealed even to whoever later takes this Device's own keys.
		mine, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		if keys, err = seal.ChannelKeysFor(mine, raw, p.ChannelID); err != nil {
			return nil, wire.RefusedBy(wire.MustBe("bad_viewer_key", "viewer_key", "an X25519 public key in base64url"))
		}
		deviceKey = wire.B64.EncodeToString(mine.PublicKey().Bytes())
	}
	// A person always holds a key, so a person's channel without one is refused
	// rather than opened in the clear. Only an agent's is opened without one.
	if keys == nil && p.Audience != wire.AudienceAgent {
		return nil, wire.RefusedBy(wire.Required("no_viewer_key", "viewer_key"))
	}
	var routed *wire.RoutedDevice
	if p.Routed != "" {
		var err error
		if routed, err = d.appliances.For(p.Routed); err != nil {
			return nil, err
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	c := &Channel{
		Routed: routed,
		Daemon: d, ChannelID: p.ChannelID, Audience: p.Audience, who: p.Who, email: p.Email, userID: p.UserID, client: p.Client,
		Keys: keys, Ice: p.ICEServers, Ctx: ctx, Stop: stop, Allow: lanes.NewAllowance(),
		Inbox: lanes.NewQueue[Inbound](),
	}
	d.Prepare(c)
	// Let in before it takes anything else: a channel still waiting hears no
	// chat and holds no place.
	letOn, err := d.admit(c)
	if err != nil {
		stop()
		return nil, err
	}
	defer letOn()
	d.talk.Join(c.party)
	c.touch()
	var seal func([]byte) ([]byte, error)
	if keys != nil {
		seal = keys.SealToViewerBytes
	}
	c.Lanes = lanes.NewLanes(seal,
		func(sealed []byte, bulk bool) error {
			return d.appServerFrame(wire.FrameEncode(c.ChannelID, sealed), bulk)
		},
		func() *direct.Direct { return d.DirectOf(c) }, c.Allow)
	if !d.AddChannel(c) {
		stop()
		c.Lanes.Close()
		d.talk.Leave(c.party)
		return nil, wire.RefusedBy(wire.TooMany("too_many_open", "open channels", MaxChannels, MaxChannels))
	}
	go d.Work(c)
	d.peopleChanged()
	d.elevate.Announce(c.elevateCaller(), c.Say)

	if routed != nil {
		return &wire.ChannelOpenOk{
			ChannelID: p.ChannelID, Sealed: keys != nil, DeviceKey: deviceKey,
			Commands: gate.Appliance(routed, p.Audience, wire.KindCommands),
			View:     gate.Appliance(routed, p.Audience, wire.KindScreenView),
			Control:  gate.Appliance(routed, p.Audience, wire.KindScreenControl),
			Files:    wire.LevelOff, Elevate: wire.LevelOff,
		}, nil
	}
	elevateLevel := wire.LevelOff
	if install.CanElevate {
		elevateLevel = d.gate.Level(p.Audience, wire.KindElevate)
	}
	return &wire.ChannelOpenOk{
		ChannelID: p.ChannelID, Sealed: keys != nil, DeviceKey: deviceKey,
		Commands: d.Standing(p.Audience, wire.KindCommands),
		View:     d.Standing(p.Audience, wire.KindScreenView),
		Control:  d.Standing(p.Audience, wire.KindScreenControl),
		Files:    d.Standing(p.Audience, wire.KindFiles),
		Elevate:  elevateLevel,
	}, nil
}

// Prepare gives a channel its place in each feature that keeps something for
// it: its seat at the Screen, its place on a shared session, its files, and
// its place in the chat.
// It starts nothing; every channel opened is prepared.
func (d *Daemon) Prepare(c *Channel) *Channel {
	c.Daemon = d
	sealed := c.Keys != nil
	c.line = d.terminal.Line(c, c.Routed, c.Audience, sealed)
	// An Appliance's Screen is its page, which its place on the session holds.
	var page viewing.OnPage
	if c.Routed != nil {
		page = onPage{c.line}
	}
	c.seat = d.screen.Seat(c, c.Audience, sealed, page)
	c.Files = files.NewTransfers(c, func() error {
		if level := d.Standing(c.Audience, wire.KindFiles); level != wire.LevelAllow {
			return wire.Forbidden(c.Audience, wire.KindFiles, level)
		}
		return nil
	}, d.talk.Landed)
	// In the chat, but hearing nothing until it is let in (OpenChannel).
	c.party = d.talk.Party(c, c.Allow, chat.Who{Name: c.who, UserID: c.userID, Log: c.logWho(), Agent: c.Audience == wire.AudienceAgent}, sealed)
	return c
}

// onPage is a channel's place on an Appliance's page, as the Screen uses it.
type onPage struct{ line *terminal.Line }

func (p onPage) Open(width, height int, done func(error)) { p.line.OpenPage(width, height, done) }

func (p onPage) Leave() { p.line.Leave(nil) }

func (p onPage) Page() viewing.Page {
	if page := p.line.Page(); page != nil {
		return page
	}
	return nil
}

// ---- letting a channel in ----

// admit is whether a channel may open now, as the Policy's Connect says for
// its audience: off refuses, allow lets it in. Prompt waits for the person at
// the computer, up to AskWait, unless somebody there let this audience in
// already this session: once one is allowed, every later channel of the same
// audience joins without asking until every channel is gone, and then the
// next has to be let in again. A temporary session asks as an install does.
// One question at a time: an open arriving while anything is asked waits
// behind it, and joins once that one is in. It answers what lets the next
// question on, once this channel has its place.
func (d *Daemon) admit(c *Channel) (func(), error) {
	none := func() {}
	if c.Routed != nil {
		if gate.Appliance(c.Routed, c.Audience, wire.KindConnect) != wire.LevelAllow {
			audit.System("Connection refused: " + c.logWho() + " (not allowed)")
			return nil, wire.RefusedBy(wire.Forbidden(c.Audience, wire.KindConnect, c.Routed.Policy.Level(c.Audience, wire.KindConnect)))
		}
		// This Device's own Route Appliances: whether it carries the connection at all,
		// asked of the person at it on Prompt.
		if why := d.Approval(c, wire.KindRoute, func() {
			d.send(wire.Notify("channel.waiting", wire.ChannelWaitingParams{ChannelID: c.ChannelID}))
		}); why != nil {
			audit.System("Connection refused: " + c.logWho() + " (" + why.Error() + ")")
			return nil, wire.RefusedBy(why)
		}
		return none, nil
	}
	switch d.Standing(c.Audience, wire.KindConnect) {
	case wire.LevelOff:
		audit.System("Connection refused: " + c.logWho() + " (not allowed)")
		return nil, wire.RefusedBy(wire.Forbidden(c.Audience, wire.KindConnect, wire.LevelOff))
	case wire.LevelAllow:
		return none, nil
	}
	deadline := time.Now().Add(policy.AskWait)
	defer d.waiting(c)()
	// Its viewer is told it waits, and the app server waits for it that long.
	d.send(wire.Notify("channel.waiting", wire.ChannelWaitingParams{ChannelID: c.ChannelID}))
	who := c.logWho()
	// The gate's one ask, holding the turn until this channel has its place.
	said, by, letOn := d.gate.Ask(c.caller(), deadline,
		func() bool { return d.Standing(c.Audience, wire.KindConnect) != wire.LevelPrompt },
		func() wire.Question {
			return wire.Question{Kind: wire.KindConnect, Audience: c.Audience, Who: c.named(), Name: c.shown(), Offers: wire.OffersAllow}
		})
	if letOn == nil {
		if c.Ctx.Err() == nil {
			audit.System("Connection unanswered: " + who)
		}
		return nil, wire.RefusedBy(wire.ErrNoAnswer)
	}
	if said == wire.ChoiceCovered {
		// Let in behind the one allowed before it, or the Policy changed while
		// it waited.
		if d.Standing(c.Audience, wire.KindConnect) == wire.LevelAllow {
			return letOn, nil
		}
		letOn()
		return nil, wire.RefusedBy(wire.Forbidden(c.Audience, wire.KindConnect, wire.LevelOff))
	}
	if said == wire.ChoiceAllow {
		audit.Line(by, "Connection allowed: "+who)
		c.admitted = true
		return letOn, nil
	}
	letOn()
	switch {
	case said == wire.ChoiceDeny:
		audit.Line(by, "Connection declined: "+who)
		d.chatLog.Note(wire.ChatMessage{Text: windowName(c) + " was not let in."})
		return nil, wire.RefusedBy(wire.ErrDeclined)
	case said == wire.ChoiceNobody:
		audit.System("Connection refused: " + who + " (nobody signed in)")
		return nil, wire.RefusedBy(wire.NobodySignedIn("Approval"))
	case c.Ctx.Err() == nil:
		// One closed while it waited is nobody's to answer, and says nothing.
		audit.System("Connection unanswered: " + who)
		d.chatLog.Note(wire.ChatMessage{Text: windowName(c) + " was not let in: no answer."})
	}
	return nil, wire.RefusedBy(wire.ErrNoAnswer)
}

// say is one message to the client, carried on its channel, so the app server passes
// it along without reading any of it. It waits while the channel has no room.
func (d *Daemon) say(c *Channel, method string, params any) {
	c.Lanes.Say(method, params)
}

// sayNow is a small message that goes at once, room or not: said from a loop
// that serves every channel, or under a lock one does, which no one channel
// may hold up.
func (d *Daemon) sayNow(c *Channel, method string, params any) {
	c.Lanes.SayNow(method, params)
}

func (d *Daemon) DirectOf(c *Channel) *direct.Direct {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.direct
}

// closeDirect is the channel closed: its direct path closes, and none is
// taken after.
func (c *Channel) closeDirect() {
	c.mu.Lock()
	direct := c.direct
	c.closed = true
	c.mu.Unlock()
	direct.Close()
}

// Offered is the latest offer of a direct path the client made, waiting or
// not, which its candidates are taken for; nil for none.
func (c *Channel) Offered() *DirectSetup {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.setup
}

// DirectSetup is one offer of a direct path, and the client's candidates for
// it: held while the offer waits to be answered, and handed to its path once it
// has been.
type DirectSetup struct {
	id  int64
	sdp string

	mu     sync.Mutex
	held   []string
	taken  int
	direct *direct.Direct
	over   bool
}

// ID is the setup's number, as the client gave it.
func (s *DirectSetup) ID() int64 { return s.id }

// Held is the client's candidates held for the setup, waiting for its path.
func (s *DirectSetup) Held() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.held)
}

// Path is the setup's direct path, once it has been answered.
func (s *DirectSetup) Path() *direct.Direct {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.direct
}

// add is one of the client's candidates for this setup. It answers the path
// to add it to, once there is one; until then it is held, and held says so.
// Past MaxCandidates, or once the setup is over, it is dropped.
func (s *DirectSetup) add(candidate string) (to *direct.Direct, held bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.over || s.taken >= direct.MaxCandidates {
		return nil, false
	}
	s.taken++
	if s.direct != nil {
		return s.direct, false
	}
	s.held = append(s.held, candidate)
	return nil, true
}

// answered gives the setup its path, and answers what was held for it.
func (s *DirectSetup) answered(direct *direct.Direct) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.held
	s.held, s.direct = nil, direct
	return held
}

// end is the setup closed unanswered, or overtaken while it waited: nothing
// more is held for it, and it answers what was.
func (s *DirectSetup) end() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.held
	s.held, s.over = nil, true
	return held
}

// offerDirect takes a client's offer of a direct path. One is set up at a time
// on a channel: an offer arriving meanwhile waits, replacing any that already
// waits, and the setup it overtakes is closed rather than answered. The
// client's candidates are taken for the latest offer alone. A waiting offer,
// and the candidates held for it, count against the channel's allowance.
func (d *Daemon) offerDirect(c *Channel, p wire.DirectParams) {
	if !d.takeIn(c, len(p.SDP)) {
		return
	}
	s := &DirectSetup{id: p.Setup, sdp: p.SDP}
	c.mu.Lock()
	c.setup = s
	c.mu.Unlock()
	if old := c.offer.Swap(s); old != nil {
		c.Allow.GiveIn(len(old.sdp))
		d.giveBack(c, old.end())
	}
	if c.Offering.CompareAndSwap(false, true) {
		go d.Safely(c, func() { d.DirectOffers(c) })
	}
}

// CandidateDirect is one of the client's candidates, sent as it found it after
// its offer. One for any setup but the latest offered is dropped.
func (d *Daemon) CandidateDirect(c *Channel, p wire.CandidateParams) {
	s := c.Offered()
	if s == nil || s.id != p.Setup || !d.takeIn(c, len(p.Candidate)) {
		return
	}
	to, held := s.add(p.Candidate)
	if !held {
		c.Allow.GiveIn(len(p.Candidate))
	}
	to.Candidate(p.Candidate)
}

// giveBack is candidates no longer held, given back to the allowance.
func (d *Daemon) giveBack(c *Channel, held []string) {
	for _, candidate := range held {
		c.Allow.GiveIn(len(candidate))
	}
}

// DirectOffers sets up the waiting offers, one after another, until none waits.
func (d *Daemon) DirectOffers(c *Channel) {
	for {
		s := c.offer.Swap(nil)
		if s == nil {
			c.Offering.Store(false)
			// One may have arrived between the two.
			if c.offer.Load() == nil || !c.Offering.CompareAndSwap(false, true) {
				return
			}
			continue
		}
		d.directOffer(c, s)
		c.Allow.GiveIn(len(s.sdp))
	}
}

// directOffer answers one setup, and hands its path the candidates the client
// sent while it waited; a setup not answered drops them.
func (d *Daemon) directOffer(c *Channel, s *DirectSetup) {
	direct := d.answerDirect(c, s)
	if direct == nil {
		d.giveBack(c, s.end())
		return
	}
	held := s.answered(direct)
	for _, candidate := range held {
		direct.Candidate(candidate)
	}
	d.giveBack(c, held)
}

// answerDirect answers a client's offer of a direct path, and answers the path,
// or nil when it was not answered. Only a sealed channel goes direct: the
// direct path carries the same sealed frames, and a channel with no keys has
// nothing sealed to carry. The answer goes at once, and this end's candidates
// follow it as they are found. Once the data channel opens, the word that this
// end has switched goes on the app server path after everything sent before it, and
// then frames go direct. A client may offer again after a path drops; the new
// one replaces the old.
func (d *Daemon) answerDirect(c *Channel, s *DirectSetup) *direct.Direct {
	if c.Keys == nil || s.sdp == "" {
		return nil
	}
	var path *direct.Direct
	path, answer, err := direct.AnswerDirect(s.sdp, c.Ice,
		func(frame []byte) { d.Safely(c, func() { d.Heard(c, frame) }) },
		func() { go d.Safely(c, func() { c.Lanes.Switch(path) }) },
		func() { d.Safely(c, func() { d.DirectDropped(c) }) })
	if err != nil {
		return nil
	}
	// A newer offer arrived while this one was set up: this one is closed, and
	// that one answered instead.
	if c.offer.Load() != nil {
		path.Close()
		return nil
	}
	c.mu.Lock()
	old, live := c.direct, !c.closed
	if live {
		c.direct = path
	}
	c.mu.Unlock()
	old.Close()
	if !live {
		path.Close()
		return nil
	}
	d.say(c, "p2p.answer", wire.DirectParams{Setup: s.id, SDP: answer})
	path.Trickle(func(candidate string) {
		d.say(c, "p2p.candidate", wire.CandidateParams{Setup: s.id, Candidate: candidate})
	})
	return path
}

// DirectDropped is a direct path lost after it carried this channel. Frames
// sent on it in the seconds before may not have arrived, and the channel carries
// on through the app server with a hole where they were. The screen redraws as it
// changes and chat carries on; a file's bytes are a stream the hole would
// corrupt without anybody knowing, so a file on its way in either direction
// fails and says so.
func (d *Daemon) DirectDropped(c *Channel) {
	c.drops.Add(1)
	c.Files.PathDropped()
}

// Heard is a frame the client sent, on either path. The loop that read it does
// nothing more than open it, tag it with its priority and queue it for the
// channel's worker: nothing a client sends holds up the reading of any other
// channel. The channel is the one the frame arrived on; nothing in it can name
// another.
func (d *Daemon) Heard(c *Channel, payload []byte) {
	c.touch()
	if c.Keys != nil {
		opened, err := c.Keys.OpenFromViewerBytes(payload)
		if err != nil {
			d.CloseChannel(c.ChannelID, errUnsealed)
			return
		}
		payload = opened
	}
	if len(payload) == 0 {
		return
	}
	in, priority := Inbound{Kind: payload[0]}, priorityBulk
	switch in.Kind {
	case wire.FrameFile:
		if c.Routed != nil {
			return
		}
		in.Body = payload[1:]
	case wire.FrameSession:
		in.Body, priority = payload[1:], priorityUse
	case wire.FrameMessage:
		if json.Unmarshal(payload[1:], &in.M) != nil {
			return
		}
		method := channelMethod(c, in.M.Method)
		if method == nil {
			// At once: this loop reads for every channel, and waits on none.
			if in.M.IsCall() {
				c.Lanes.AnswerNow(in.M.ID, nil, wire.NoMethod)
			}
			return
		}
		in.M.Arrived = time.Now().UnixMilli()
		priority = method.priority
	default:
		return
	}
	if d.takeIn(c, in.size()) && !c.Inbox.PutAt(priority, in) {
		c.Allow.GiveIn(in.size())
	}
}

// Inbound is one thing a client sent, waiting for its channel's worker: a
// message, or a frame of a file.
type Inbound struct {
	Kind byte
	M    wire.ChannelMessage
	Body []byte
}

// size is what it holds while it waits.
func (in Inbound) size() int {
	if in.Kind == wire.FrameMessage {
		return in.M.Size()
	}
	return len(in.Body)
}

// The priorities of what a client sends. Its worker takes the highest waiting
// first, and those of one priority in the order they arrived.
const (
	// Files, their bytes, and the word that the client has moved
	// onto the direct path: in order with each other, since that word has to
	// follow the bytes sent before it.
	priorityBulk = 1
	// Everything a person does: input, chat, the clipboard, commands, starting
	// and stopping the screen and the sound. In order, so keys typed in a burst
	// are typed in that order.
	priorityUse = 2
	// What paces what goes back -- pictures and sound asked for, a download's
	// credit -- and the channel's own upkeep: never behind anything else.
	priorityPace = 3
)

// On reads what a message carries into P and hands it on. A message whose
// params do not read is dropped; one with none hands on P empty.
func On[P any](handle func(*Daemon, *Channel, P)) func(*Daemon, *Channel, wire.ChannelMessage) {
	return func(d *Daemon, c *Channel, m wire.ChannelMessage) {
		var p P
		if len(m.Params) == 0 || json.Unmarshal(m.Params, &p) == nil {
			handle(d, c, p)
		}
	}
}

// Replying is how m is answered, once, waiting for room. A message with no id
// is a notification, and answering it sends nothing.
func (d *Daemon) Replying(c *Channel, m wire.ChannelMessage) wire.Reply {
	return replying(m, c.Lanes.Answer)
}

// ReplyingNow is Replying for a small reply given under a lock that serves
// every channel, which must not wait on this one.
func (d *Daemon) ReplyingNow(c *Channel, m wire.ChannelMessage) wire.Reply {
	return replying(m, c.Lanes.AnswerNow)
}

func replying(m wire.ChannelMessage, send func(json.RawMessage, any, error) error) wire.Reply {
	var answered atomic.Bool
	return func(result any, err error) bool {
		if !answered.CompareAndSwap(false, true) {
			return false
		}
		if m.IsCall() {
			send(m.ID, result, err)
		}
		return true
	}
}

// Call reads what a call carries into P, and what handle returns is its reply.
// A call whose params do not read is answered so.
func Call[P any](handle func(*Daemon, *Channel, P) (any, error)) func(*Daemon, *Channel, wire.ChannelMessage) {
	return CallLater(func(d *Daemon, c *Channel, p P, reply wire.Reply) { reply(handle(d, c, p)) })
}

// CallLater is Call for what is answered once something it starts has an
// answer: handle takes the reply to answer with.
func CallLater[P any](handle func(*Daemon, *Channel, P, wire.Reply)) func(*Daemon, *Channel, wire.ChannelMessage) {
	return func(d *Daemon, c *Channel, m wire.ChannelMessage) {
		reply := d.Replying(c, m)
		var p P
		if len(m.Params) > 0 && json.Unmarshal(m.Params, &p) != nil {
			reply(nil, wire.BadParams)
			return
		}
		handle(d, c, p, reply)
	}
}

// takeIn counts bytes arriving into one of a channel's queues. Past its
// allowance they are refused, and that channel, and no other, is closed and
// told why.
func (d *Daemon) takeIn(c *Channel, n int) bool {
	if c.Allow.TakeIn(n) {
		return true
	}
	d.CloseChannel(c.ChannelID, lanes.ErrTooMuch)
	return false
}

// Work is a channel's one worker: it takes what the client sent, highest
// priority first, and handles each in turn until the channel closes.
func (d *Daemon) Work(c *Channel) {
	for c.Ctx.Err() == nil {
		in, ok := c.Inbox.Get()
		if !ok {
			select {
			case <-c.Ctx.Done():
				return
			case <-c.Inbox.Ready():
			}
			continue
		}
		c.Allow.GiveIn(in.size())
		d.Safely(c, func() {
			switch in.Kind {
			case wire.FrameFile:
				// In order, as they arrived: a file is its chunks in the order they came.
				c.Files.Write(in.Body)
			case wire.FrameSession:
				c.line.Write(in.Body)
			default:
				d.channelSaid(c, in.M)
			}
		})
	}
}

// Safely runs a piece of one channel's work, and a panic in it ends that
// channel and nothing else: it is written to the log and the channel is
// closed, aside, since whatever panicked may have been under a lock closing
// takes. With no channel, the log line is all.
func (d *Daemon) Safely(c *Channel, work func()) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		audit.System("Error: " + audit.OneLine(fmt.Sprint(r), 300) + ".")
		fmt.Fprintf(os.Stderr, "panic: %v\n%s", r, debug.Stack())
		if c != nil {
			go func() {
				if d.Channel(c.ChannelID) == c {
					d.CloseChannel(c.ChannelID, channelFault)
				}
			}()
		}
	}()
	work()
}

// channelFault is why a channel closed under a fault in this Device.
var channelFault = wire.Failed("device_error", "Channel", "internal error")

// errUnsealed is a frame that did not open with the channel's keys.
var errUnsealed = wire.Failed("unsealed", "Frame decryption", "")

// channelSaid is a message from a client, taken from its queue, once the
// setting it needs allows it. One left over from a channel that has closed is
// dropped. A channel for an Appliance is held to the Appliance's own Policy
// where it is used instead.
func (d *Daemon) channelSaid(c *Channel, m wire.ChannelMessage) {
	method := channelMethod(c, m.Method)
	if method == nil || c.Ctx.Err() != nil {
		return
	}
	if k := method.needs(m.Params); k != "" && c.Routed == nil && !d.allowedOn(c, m, k) {
		return
	}
	method.channel(d, c, m)
}

// elevateCaller is the channel as elevating asks about it.
func (c *Channel) elevateCaller() elevate.Caller {
	return elevate.Caller{Audience: c.Audience, Who: c.logWho()}
}

// named is who this channel is as the person at the computer reads it: the
// account's name, with its address beside it.
func (c *Channel) named() string {
	switch {
	case c.email == "" || c.email == c.who:
		return c.who
	case c.who == "":
		return c.email
	}
	return c.who + " <" + c.email + ">"
}

// shown is the account's name alone, as the window on the computer shows it:
// the address stays in the log.
func (c *Channel) shown() string {
	switch {
	case c.who != "":
		return c.who
	case c.email != "":
		return c.email
	}
	return "Somebody"
}

// logWho is who this channel is in the log: its account's name as it is now
// and its address, and its agent marked as the agent. A name can be changed by
// anyone, so it is never written without the address beside it.
func (c *Channel) logWho() string {
	who := c.email
	switch {
	case who == "":
		who = c.who
	case c.who != "" && c.who != c.email:
		who = c.who + " <" + c.email + ">"
	}
	if who == "" {
		who = "Somebody"
	}
	if c.client == "agent" {
		who += " (agent)"
	}
	return who
}

// ---- a channel as what rides it sees it ----

func (c *Channel) ID() string { return c.ChannelID }

func (c *Channel) Who() string { return c.logWho() }

func (c *Channel) Say(method string, params any) { c.Lanes.Say(method, params) }

func (c *Channel) SayNow(method string, params any) { c.Lanes.SayNow(method, params) }

func (c *Channel) SayAfter(method string, params any) error { return c.Lanes.SayAfter(method, params) }

func (c *Channel) TrySend(frame []byte) bool { return c.Lanes.TrySend(frame) }

func (c *Channel) Bulk(frame []byte) error { return c.Lanes.Bulk(frame) }

func (c *Channel) DropBulk(match func(frame []byte) bool) { c.Lanes.DropBulk(match) }

func (c *Channel) Safely(work func()) { c.Daemon.Safely(c, work) }

func (c *Channel) Open() bool { return c.Daemon.Channel(c.ChannelID) == c }

func (c *Channel) Done() <-chan struct{} { return c.Ctx.Done() }

func (c *Channel) Drops() int32 { return c.drops.Load() }

// Seat is the channel at the Screen.
func (c *Channel) Seat() *viewing.Seat { return c.seat }
