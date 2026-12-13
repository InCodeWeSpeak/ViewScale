package device

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/gate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"time"
)

// ---- the Policy, checked in one place (gate) ----

// asker is the person at the computer as the gate asks them: through the
// window this Device has when the question is put, which RunDaemon gives it
// before anything can ask.
type asker struct{ d *Daemon }

func (a asker) Ask(q wire.Question, wait time.Duration, gone <-chan struct{}) (wire.Choice, string) {
	return a.d.Ui.Ask(q, wait, gone)
}

// caller is the channel, for audience a, as the gate asks about it.
func (c *Channel) caller(a wire.Audience) gate.Caller {
	g := gate.Caller{Audience: a, Who: c.named(), Name: c.shown(), Log: c.logWho(a), Gone: c.Ctx.Done()}
	if c.JumpDevice != nil {
		g.JumpDevice = c.JumpDevice.Name
	}
	return g
}

// AnyApproved is whether anything stands allowed for the session.
func (d *Daemon) AnyApproved() bool { return d.gate.AnyApproved() }

// StopAllowing is the window's Stop allowing: every Allow kept for the
// session taken back, for people and agents, Connect included, so the next
// use that asks asks again. What is open stays open.
func (d *Daemon) StopAllowing() {
	if d.gate.StopAllowing() {
		audit.System("Stopped allowing.")
		d.chatLog.Note(wire.ChatMessage{Text: "Stopped allowing for this session."})
	}
}

// Standing is how this audience stands for kind now.
func (d *Daemon) Standing(a wire.Audience, k wire.Kind) wire.Level {
	return d.gate.Standing(a, k)
}

// ScreenOffers is what the screen's one question offers this audience.
func (d *Daemon) ScreenOffers(a wire.Audience, k wire.Kind) []wire.Choice {
	return d.gate.Offers(a, k)
}

// Approval asks the gate to allow kind for audience a on this channel, asking
// the person at the computer where the Policy says to. It answers why not, or
// nil.
func (d *Daemon) Approval(c *Channel, a wire.Audience, k wire.Kind, waiting func()) error {
	return d.gate.Check(c.caller(a), k, waiting)
}

// letIn is the Policy's say on audience a joining a channel already open,
// at its first call: Connect on this Device, and on a Jump Device its own
// Connect and this Device's Jump Server. It answers the kind to be allowed
// here, or the refusal.
func letIn(c *Channel, a wire.Audience) (wire.Kind, error) {
	r := c.JumpDevice
	if r == nil {
		return wire.KindConnect, nil
	}
	if gate.JumpDevice(r, a, wire.KindConnect) != wire.LevelAllow {
		return "", wire.Forbidden(a, wire.KindConnect, r.Policy.Level(a, wire.KindConnect))
	}
	return wire.KindJumpServer, nil
}

// approvalNow is approval for an agent's ask, which waits for the answer in
// the call: the app server is told it waits, so it waits for the call that
// long. It answers the refusal, or nil. Every ask reaches this computer, so
// one on a Jump Device's channel is refused before anybody here is asked
// anything.
func (d *Daemon) approvalNow(c *Channel, a wire.Audience, k wire.Kind) error {
	// A Jump Device has nobody at it to ask: its own level is the answer, and
	// only for what its protocol has.
	if r := c.JumpDevice; r != nil {
		has := k == wire.KindCommands
		if wire.OnScreen(r.Protocol) {
			has = k == wire.KindScreenView || k == wire.KindScreenControl
		}
		if !has {
			return wire.RefusedBy(wire.FeatureUnavailable("on_jump_device", feature[k], "Jump Device protocol is "+r.Protocol))
		}
		if level := gate.JumpDevice(r, a, k); level != wire.LevelAllow {
			return wire.RefusedBy(wire.Forbidden(a, k, r.Policy.Level(a, k)))
		}
		return nil
	}
	why := d.Approval(c, a, k, func() {
		d.send(wire.Notify("ask.waiting", wire.AskWaitingParams{ChannelID: c.ChannelID, Kind: k}))
	})
	if why != nil {
		return wire.RefusedBy(why)
	}
	return nil
}

// feature names what a setting is for, in a refusal.
var feature = map[wire.Kind]string{wire.KindScreenView: "Screen", wire.KindScreenControl: "Screen", wire.KindCommands: "Shell", wire.KindFiles: "Files"}

// ---- asking on a person's channel ----
//
// A channel's one worker is never held up by a question: a message that needs
// one is put aside while the person at the computer is asked, and goes back
// in the channel's queue once it is allowed, to be handled in its turn like
// anything else. Messages that need the same answer while it is asked wait
// for it together, so a page asking for the screen twice raises one card.

// refuse answers a call held for a setting with the reason it was not allowed.
func (d *Daemon) refuse(c *Channel, m wire.ChannelMessage, why error) {
	d.Replying(c, m)(nil, wire.RefusedBy(why))
}

// allowedOn is whether m may be handled now, for the audience it says. Off is
// refused at once, and so is a message that needs Control where the screen
// has none to give. Prompt puts m aside and asks, unless a question for the
// same audience and kind is already out for this channel, which m then waits
// on.
func (d *Daemon) allowedOn(c *Channel, m wire.ChannelMessage, k wire.Kind) bool {
	a := m.Audience
	switch d.Standing(a, k) {
	case wire.LevelAllow:
		return true
	case wire.LevelOff:
		d.refuse(c, m, wire.Forbidden(a, k, wire.LevelOff))
		return false
	}
	key := asked{a, k}
	c.mu.Lock()
	if c.asking == nil {
		c.asking = map[asked][]wire.ChannelMessage{}
	}
	out := len(c.asking[key]) > 0
	c.asking[key] = append(c.asking[key], m)
	c.mu.Unlock()
	if out {
		return false
	}
	go d.Safely(c, func() {
		why := d.Approval(c, a, k, func() { d.say(c, "ask.waiting", wire.AskWaitingParams{Kind: k}) })
		c.mu.Lock()
		aside := c.asking[key]
		delete(c.asking, key)
		c.mu.Unlock()
		if c.Ctx.Err() != nil {
			return
		}
		// An audience let in has its side now, whatever the Policy says by the
		// time its calls come round again.
		if why == nil && (k == wire.KindConnect || k == wire.KindJumpServer) {
			d.joinSide(c, a)
		}
		for _, held := range aside {
			if why != nil {
				d.refuse(c, held, why)
				continue
			}
			d.again(c, held)
		}
	})
	return false
}

// again puts a message back in its channel's queue, counted against the
// channel's allowance as it was when it first arrived.
func (d *Daemon) again(c *Channel, m wire.ChannelMessage) {
	method := channelMethod(c, m.Method)
	if method == nil {
		return
	}
	in := Inbound{Kind: wire.FrameMessage, M: m}
	if d.takeIn(c, in.size()) && !c.Inbox.PutAt(method.priority, in) {
		c.Allow.GiveIn(in.size())
	}
}
