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
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/files"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/service"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
)

// Channel is one client's connection to this Device: a person's Connect page,
// a script with an API key, or an agent's held channel. Every channel is the
// same: each call on it says its audience, a person or an agent, and is
// checked against the Policy for that audience when it is used rather than
// when the channel opened, so a level changed mid-session takes effect on the
// next use. What a call starts -- a place at the screen, on the shared
// session, in the chat, its files -- is kept apart for each audience (Side).
type Channel struct {
	Daemon    *Daemon
	ChannelID string
	// OpenedAs is the audience of the call that opened the channel, let in
	// when it opened; another audience is let in at its first call.
	OpenedAs wire.Audience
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
	// mu is this channel's own lock, for its sides and what it has put aside
	// while the person at the computer is asked.
	mu sync.Mutex
	// sides is what each audience let in on this channel holds, and frames is
	// the side the client's raw frames -- typing into the Shell, a file's
	// bytes -- belong to: the one whose call last started them.
	sides  map[wire.Audience]*Side
	frames atomic.Pointer[Side]
	// What this channel has put aside while the person at the computer is
	// asked, by the audience and kind asked about (approvals.go).
	asking map[asked][]wire.ChannelMessage
	// When the client last said anything on it, in Unix seconds. A channel
	// that has gone quiet for channelIdle is closed.
	heardAt atomic.Int64
	Keys    *seal.ChannelKeys
	Lanes   *lanes.Lanes
	Ctx     context.Context
	Stop    context.CancelFunc
	// The direct path to the client and the offers of one, how many have
	// dropped under the channel since it opened, and the ICE servers the app
	// server handed this end for the channel, which each offer is answered
	// with.
	Paths *direct.Setups
	drops atomic.Int32
	Ice   []wire.ICEServer
	// What the client sends, waiting for the channel's one worker: tagged and
	// queued by whichever loop read it, and taken highest priority first.
	Inbox *lanes.Queue[Inbound]
	// What every queue of this channel holds, in bytes, each way.
	Allow *lanes.Allowance

	// The Jump Device this channel is for, nil for this Device.
	JumpDevice *wire.JumpDevice
}

// Side is one audience on a channel: its place at the Screen, on the shared
// session (the Terminal or the Jump Device's), in the chat, and its files.
// It is the channel as each feature sees it, named in the log as its
// audience.
type Side struct {
	*Channel
	Audience wire.Audience
	seat     *viewing.Seat
	line     *terminal.Line
	party    *chat.Party
	Files    *files.Transfers
}

// asked is what a channel puts messages aside for: one audience, one kind.
type asked struct {
	a wire.Audience
	k wire.Kind
}

// Side is the side for audience a, nil until it is let in.
func (c *Channel) Side(a wire.Audience) *Side {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sides[a]
}

// allSides is every side let in on the channel.
func (c *Channel) allSides() []*Side {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*Side, 0, len(c.sides))
	for _, s := range c.sides {
		out = append(out, s)
	}
	return out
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
	// Every channel is sealed: a person's with their browser's key, an agent's
	// with the one the app server holds for it. One without is refused rather
	// than opened in the clear.
	if keys == nil {
		return nil, wire.RefusedBy(wire.Required("no_viewer_key", "viewer_key"))
	}
	var jumpDevice *wire.JumpDevice
	if p.JumpDevice != "" {
		var err error
		if jumpDevice, err = d.jumpDevices.For(p.JumpDevice); err != nil {
			return nil, err
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	c := &Channel{
		JumpDevice: jumpDevice,
		Daemon:     d, ChannelID: p.ChannelID, OpenedAs: p.Audience, who: p.Who, email: p.Email, userID: p.UserID, client: p.Client,
		Keys: keys, Ice: p.ICEServers, Ctx: ctx, Stop: stop, Allow: lanes.NewAllowance(),
		Inbox: lanes.NewQueue[Inbound](),
	}
	if !p.Audience.Valid() {
		stop()
		return nil, wire.RefusedBy(wire.ErrAudience)
	}
	opener := d.Prepare(c, p.Audience)
	// Let in before it takes anything else: a channel still waiting hears no
	// chat and holds no place.
	letOn, err := d.admit(c)
	if err != nil {
		stop()
		return nil, err
	}
	defer letOn()
	d.talk.Join(opener.party)
	c.touch()
	var seal func([]byte) ([]byte, error)
	if keys != nil {
		seal = keys.SealToViewerBytes
	}
	c.Lanes = lanes.NewLanes(seal,
		func(sealed []byte, bulk bool) error {
			return d.up.Frame(wire.FrameEncode(c.ChannelID, sealed), bulk)
		},
		func() *direct.Direct { return d.DirectOf(c) }, c.Allow)
	if !d.AddChannel(c) {
		stop()
		c.Lanes.Close()
		d.talk.Leave(opener.party)
		return nil, wire.RefusedBy(wire.TooMany("too_many_open", "open channels", MaxChannels, MaxChannels))
	}
	go d.Work(c)
	d.peopleChanged()
	d.elevate.Announce(opener.elevateCaller(), c.Say)

	if jumpDevice != nil {
		return &wire.ChannelOpenOk{
			ChannelID: p.ChannelID, Sealed: keys != nil, DeviceKey: deviceKey,
			Commands: gate.JumpDevice(jumpDevice, p.Audience, wire.KindCommands),
			View:     gate.JumpDevice(jumpDevice, p.Audience, wire.KindScreenView),
			Control:  gate.JumpDevice(jumpDevice, p.Audience, wire.KindScreenControl),
			Files:    wire.LevelOff, Elevate: wire.LevelOff,
		}, nil
	}
	elevateLevel := wire.LevelOff
	if service.CanElevate {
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

// Prepare gives a channel its side for audience a: its place in each feature
// that keeps something for it -- its seat at the Screen, its place on a
// shared session, its files, and its place in the chat. It starts nothing.
// The channel's own paths are made with its first side.
func (d *Daemon) Prepare(c *Channel, a wire.Audience) *Side {
	c.Daemon = d
	sealed := c.Keys != nil
	s := &Side{Channel: c, Audience: a}
	s.line = d.terminal.Line(s, c.JumpDevice, a, sealed)
	// A Jump Device's Screen is its page, which its place on the session holds.
	var page viewing.OnPage
	if c.JumpDevice != nil {
		page = onPage{s.line}
	}
	s.seat = d.screen.Seat(s, a, sealed, page)
	s.Files = files.NewTransfers(s, func() error {
		if level := d.Standing(a, wire.KindFiles); level != wire.LevelAllow {
			return wire.Forbidden(a, wire.KindFiles, level)
		}
		return nil
	}, d.talk.Landed)
	// In the chat, but hearing nothing until it is let in.
	s.party = d.talk.Party(s, c.Allow, chat.Who{Name: c.who, UserID: c.userID, Log: s.Who(), Agent: a == wire.AudienceAgent}, sealed)
	c.mu.Lock()
	if c.sides == nil {
		c.sides = map[wire.Audience]*Side{}
	}
	c.sides[a] = s
	c.mu.Unlock()
	c.frames.CompareAndSwap(nil, s)
	if c.Paths != nil {
		return s
	}
	c.Paths = &direct.Setups{Sealed: sealed, Ice: c.Ice,
		Take:    func(n int) bool { return d.takeIn(c, n) },
		Give:    c.Allow.GiveIn,
		Heard:   func(frame []byte) { d.Heard(c, frame) },
		Switch:  func(path *direct.Direct) { c.Lanes.Switch(path) },
		Dropped: func() { d.DirectDropped(c) },
		Say:     func(method string, params any) { d.say(c, method, params) },
		Safely:  func(work func()) { d.Safely(c, work) }}
	return s
}

// onPage is a channel's place on a Jump Device's page, as the Screen uses it.
type onPage struct{ line *terminal.Line }

func (p onPage) Open(start wire.ScreenStartParams, done func(error)) {
	p.line.OpenPage(start, done)
}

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
	if c.JumpDevice != nil {
		if gate.JumpDevice(c.JumpDevice, c.OpenedAs, wire.KindConnect) != wire.LevelAllow {
			audit.System("Connection refused: " + c.logWho(c.OpenedAs) + " (not allowed)")
			return nil, wire.RefusedBy(wire.Forbidden(c.OpenedAs, wire.KindConnect, c.JumpDevice.Policy.Level(c.OpenedAs, wire.KindConnect)))
		}
		// This Device's own Jump Server: whether it carries the connection at
		// all. It is Off or Allow, so nobody here is asked.
		if why := d.Approval(c, c.OpenedAs, wire.KindJumpServer, func() {
			d.send(wire.Notify("channel.waiting", wire.ChannelWaitingParams{ChannelID: c.ChannelID}))
		}); why != nil {
			audit.System("Connection refused: " + c.logWho(c.OpenedAs) + " (" + why.Error() + ")")
			return nil, wire.RefusedBy(why)
		}
		return none, nil
	}
	switch d.Standing(c.OpenedAs, wire.KindConnect) {
	case wire.LevelOff:
		audit.System("Connection refused: " + c.logWho(c.OpenedAs) + " (not allowed)")
		return nil, wire.RefusedBy(wire.Forbidden(c.OpenedAs, wire.KindConnect, wire.LevelOff))
	case wire.LevelAllow:
		return none, nil
	}
	deadline := time.Now().Add(store.AskWait)
	defer d.waiting(c)()
	// Its viewer is told it waits, and the app server waits for it that long.
	d.send(wire.Notify("channel.waiting", wire.ChannelWaitingParams{ChannelID: c.ChannelID}))
	who := c.logWho(c.OpenedAs)
	// The gate's one ask, holding the turn until this channel has its place.
	said, by, letOn := d.gate.Ask(c.caller(c.OpenedAs), deadline,
		func() bool { return d.Standing(c.OpenedAs, wire.KindConnect) != wire.LevelPrompt },
		func() wire.Question {
			return wire.Question{Kind: wire.KindConnect, Audience: c.OpenedAs, Who: c.named(), Name: c.shown(), Offers: wire.OffersAllow}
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
		if d.Standing(c.OpenedAs, wire.KindConnect) == wire.LevelAllow {
			return letOn, nil
		}
		letOn()
		return nil, wire.RefusedBy(wire.Forbidden(c.OpenedAs, wire.KindConnect, wire.LevelOff))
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
		d.chatLog.Note(wire.ChatMessage{Text: windowName(c, c.OpenedAs) + " was not let in."})
		return nil, wire.RefusedBy(wire.ErrDeclined)
	case said == wire.ChoiceNobody:
		audit.System("Connection refused: " + who + " (nobody signed in)")
		return nil, wire.RefusedBy(wire.NobodySignedIn("Approval"))
	case c.Ctx.Err() == nil:
		// One closed while it waited is nobody's to answer, and says nothing.
		audit.System("Connection unanswered: " + who)
		d.chatLog.Note(wire.ChatMessage{Text: windowName(c, c.OpenedAs) + " was not let in: no answer."})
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

func (d *Daemon) DirectOf(c *Channel) *direct.Direct { return c.Paths.Path() }

// DirectDropped is a direct path lost after it carried this channel. Frames
// sent on it in the seconds before may not have arrived, and the channel carries
// on through the app server with a hole where they were. The screen redraws as it
// changes and chat carries on; a file's bytes are a stream the hole would
// corrupt without anybody knowing, so a file on its way in either direction
// fails and says so.
func (d *Daemon) DirectDropped(c *Channel) {
	c.drops.Add(1)
	for _, s := range c.allSides() {
		s.Files.PathDropped()
	}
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
		if c.JumpDevice != nil {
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
func On[P any](handle func(*Daemon, *Side, P)) func(*Daemon, *Side, wire.ChannelMessage) {
	return func(d *Daemon, c *Side, m wire.ChannelMessage) {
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
func Call[P any](handle func(*Daemon, *Side, P) (any, error)) func(*Daemon, *Side, wire.ChannelMessage) {
	return CallLater(func(d *Daemon, c *Side, p P, reply wire.Reply) { reply(handle(d, c, p)) })
}

// CallLater is Call for what is answered once something it starts has an
// answer: handle takes the reply to answer with.
func CallLater[P any](handle func(*Daemon, *Side, P, wire.Reply)) func(*Daemon, *Side, wire.ChannelMessage) {
	return func(d *Daemon, c *Side, m wire.ChannelMessage) {
		reply := d.Replying(c.Channel, m)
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
				c.frames.Load().Files.Write(in.Body)
			case wire.FrameSession:
				c.frames.Load().line.Write(in.Body)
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
// dropped. A channel for a Jump Device is held to the Jump Device's own Policy
// where it is used instead.
//
// Its audience is let in first, at the first call it makes on the channel,
// as the Policy's Connect says for it. A method that is only asked (asks.go)
// runs aside and answers when it is done, so the question it may wait on
// holds up nothing else on the channel.
func (d *Daemon) channelSaid(c *Channel, m wire.ChannelMessage) {
	method := channelMethod(c, m.Method)
	if method == nil || c.Ctx.Err() != nil {
		return
	}
	if !m.Audience.Valid() {
		d.refuse(c, m, wire.ErrAudience)
		return
	}
	s := c.Side(m.Audience)
	if s == nil {
		k, why := letIn(c, m.Audience)
		if why != nil {
			d.refuse(c, m, why)
			return
		}
		if !d.allowedOn(c, m, k) {
			return
		}
		s = d.joinSide(c, m.Audience)
	}
	k := method.needs(m.Params)
	if k != "" && c.JumpDevice == nil && !d.allowedOn(c, m, k) {
		return
	}
	if method.channel != nil {
		method.channel(d, s, m)
		return
	}
	// An ask on a Jump Device's channel is held to the Jump Device's own level,
	// as one the app server carries is.
	reply := d.Replying(c, m)
	go d.Safely(c, func() {
		if k != "" && c.JumpDevice != nil {
			if err := d.approvalNow(c, m.Audience, k); err != nil {
				reply(nil, err)
				return
			}
		}
		reply(method.ask(d, s, m.Params))
	})
}

// joinSide is audience a let in on a channel already open: its side, in the
// chat, and said to everybody on this Device.
func (d *Daemon) joinSide(c *Channel, a wire.Audience) *Side {
	if s := c.Side(a); s != nil {
		return s
	}
	s := d.Prepare(c, a)
	d.talk.Join(s.party)
	d.peopleChanged()
	return s
}

// elevateCaller is the side as elevating asks about it.
func (s *Side) elevateCaller() elevate.Caller {
	return elevate.Caller{Audience: s.Audience, Who: s.Who()}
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
func (c *Channel) logWho(a wire.Audience) string {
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
	if a == wire.AudienceAgent {
		who += " (agent)"
	}
	return who
}

// ---- a channel as what rides it sees it ----

func (c *Channel) ID() string { return c.ChannelID }

// Who is the side as the log names it. Its id is the channel's with its
// audience, so a shared session tells one audience's place from the other's.
func (s *Side) Who() string { return s.logWho(s.Audience) }

func (s *Side) ID() string { return s.ChannelID + "/" + string(s.Audience) }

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

// Seat is the side at the Screen.
func (s *Side) Seat() *viewing.Seat { return s.seat }
