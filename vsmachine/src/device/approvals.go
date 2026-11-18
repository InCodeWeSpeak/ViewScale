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

// caller is the channel as the gate asks about it.
func (c *Channel) caller() gate.Caller {
	g := gate.Caller{Audience: c.Audience, Who: c.named(), Name: c.shown(), Log: c.logWho(), Gone: c.Ctx.Done()}
	if c.Routed != nil {
		g.Routed = c.Routed.Name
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

// Approval asks the gate to allow kind for this channel, asking the person
// at the computer where the Policy says to. It answers why not, or nil.
func (d *Daemon) Approval(c *Channel, k wire.Kind, waiting func()) error {
	return d.gate.Check(c.caller(), k, waiting)
}

// approvalNow is approval for an agent's ask of feature, which waits for the
// answer in the call: the app server is told it waits, so it waits for the
// call that long. It answers the refusal, or nil. Every ask reaches this
// computer, so one on an Appliance's channel is refused before anybody here
// is asked anything.
func (d *Daemon) approvalNow(c *Channel, k wire.Kind, feature string) error {
	if c.Routed != nil {
		return wire.RefusedBy(wire.FeatureUnavailable("on_appliance", feature, "channel is to an Appliance"))
	}
	why := d.Approval(c, k, func() {
		d.send(wire.Notify("ask.waiting", wire.AskWaitingParams{ChannelID: c.ChannelID, Kind: k}))
	})
	if why != nil {
		return wire.RefusedBy(why)
	}
	return nil
}

// ---- asking on a person's channel ----
//
// A channel's one worker is never held up by a question: a message that needs
// one is put aside while the person at the computer is asked, and goes back
// in the channel's queue once it is allowed, to be handled in its turn like
// anything else. Messages that need the same answer while it is asked wait
// for it together, so a page asking for the screen twice raises one card.

// gated is handle, a call held until kind is allowed for this channel's
// audience, and refused with the reason when it is not.
func gated(k wire.Kind, handle func(*Daemon, *Channel, wire.ChannelMessage)) func(*Daemon, *Channel, wire.ChannelMessage) {
	return func(d *Daemon, c *Channel, m wire.ChannelMessage) {
		if d.allowedOn(c, m, k) {
			handle(d, c, m)
		}
	}
}

// gatedHere is gated for a channel on this Device. One for an Appliance is
// held to the Appliance's own level where it is used instead.
func gatedHere(k wire.Kind, handle func(*Daemon, *Channel, wire.ChannelMessage)) func(*Daemon, *Channel, wire.ChannelMessage) {
	held := gated(k, handle)
	return func(d *Daemon, c *Channel, m wire.ChannelMessage) {
		if c.Routed != nil {
			handle(d, c, m)
			return
		}
		held(d, c, m)
	}
}

// refuse answers a call held for a setting with the reason it was not allowed.
func (d *Daemon) refuse(c *Channel, m wire.ChannelMessage, why error) {
	d.Replying(c, m)(nil, wire.RefusedBy(why))
}

// allowedOn is whether m may be handled now. Off is refused at once, and so is
// a message that needs Control where the screen has none to give. Prompt puts
// m aside and asks, unless a question for the same kind is already out for
// this channel, which m then waits on.
func (d *Daemon) allowedOn(c *Channel, m wire.ChannelMessage, k wire.Kind) bool {
	switch d.Standing(c.Audience, k) {
	case wire.LevelAllow:
		return true
	case wire.LevelOff:
		d.refuse(c, m, wire.Forbidden(c.Audience, k, wire.LevelOff))
		return false
	}
	c.mu.Lock()
	if c.asking == nil {
		c.asking = map[wire.Kind][]wire.ChannelMessage{}
	}
	out := len(c.asking[k]) > 0
	c.asking[k] = append(c.asking[k], m)
	c.mu.Unlock()
	if out {
		return false
	}
	go d.Safely(c, func() {
		why := d.Approval(c, k, func() { d.say(c, "ask.waiting", wire.AskWaitingParams{Kind: k}) })
		c.mu.Lock()
		aside := c.asking[k]
		delete(c.asking, k)
		c.mu.Unlock()
		if c.Ctx.Err() != nil {
			return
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
