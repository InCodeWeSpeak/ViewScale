package device

import (
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"sync"
	"time"
)

// ---- the one table of what may be asked of this Device ----
//
// Every method a caller may use is one entry: its priority on a channel, and
// what is done with it for each caller that may use it -- a person or a
// script on a sealed channel, a channel for an Appliance, an agent in an ask.
// A method with no handler for a caller is not that caller's, and is answered
// so where it arrives. Nothing on a channel is ever one of this Device's other
// instructions, and each use is checked against the Policy before it runs.
// Each handler only starts what takes long -- a command, a download -- so a
// channel's worker is soon free for the next.

// method is one entry.
type method struct {
	// priority is its place in a channel's queue.
	priority int
	// channel is the method said on a channel, nil for none; appliance is that
	// a channel for an Appliance may say it too. Anything else would be said
	// to this computer, by somebody who was let onto something else.
	channel   func(d *Daemon, c *Channel, m wire.ChannelMessage)
	appliance bool
	// ask is the method asked by an agent on its held channel, nil for none.
	ask askMethod
}

// methods is the table, made on first use: its handlers reach Heard and
// again, which read it.
func methods() map[string]method {
	table.once.Do(func() { table.methods = methodTable() })
	return table.methods
}

var table struct {
	once    sync.Once
	methods map[string]method
}

func methodTable() map[string]method {
	return map[string]method{
		// Saying anything is what keeps a channel open; this says nothing else.
		"channel.heartbeat": {priority: priorityPace, appliance: true, channel: func(*Daemon, *Channel, wire.ChannelMessage) {}},
		// An offer is answered aside, one setup at a time, and each candidate goes
		// to the setup it belongs to.
		"p2p.offer":     {priority: priorityPace, appliance: true, channel: On((*Daemon).offerDirect)},
		"p2p.candidate": {priority: priorityPace, appliance: true, channel: On((*Daemon).CandidateDirect)},
		// How far into a file the client has asked for.
		"files.more": {priority: priorityPace, channel: On(func(d *Daemon, c *Channel, p wire.FilesMoreParams) { c.Files.Asked(p.Upto) })},
		// The download on its way, stopped. It asks for nothing, so it asks the
		// Policy nothing.
		"files.cancel": {priority: priorityPace, channel: func(_ *Daemon, c *Channel, _ wire.ChannelMessage) { c.Files.Cancel() }},
		// More pictures asked for, and the whole screen. Asked for whole, the next
		// picture is the whole screen, and goes even with no ask open.
		// A page sends every picture it has, so neither asks for anything there.
		"screen.ask":  {priority: priorityPace, appliance: true, channel: On(func(d *Daemon, c *Channel, p wire.ScreenAskParams) { d.screen.Ask(c.seat, p.N) })},
		"screen.full": {priority: priorityPace, appliance: true, channel: func(d *Daemon, c *Channel, _ wire.ChannelMessage) { d.screen.Full(c.seat) }},
		// More of the sound asked for.
		"audio.ask": {priority: priorityPace, channel: On(func(d *Daemon, c *Channel, p wire.SoundAskParams) { d.screen.SoundAsk(c.seat, p.N) })},

		// A round trip timed: answered in its turn like anything else, so the
		// time is how long an action takes to come back, and with when it was
		// read and answered, so the page can tell this Device's part of it from
		// the network's.
		"channel.ping": {priority: priorityUse, appliance: true, channel: func(d *Daemon, c *Channel, m wire.ChannelMessage) {
			d.Replying(c, m)(wire.ChannelPongParams{Arrived: m.Arrived, Answered: time.Now().UnixMilli()}, nil)
		}},
		// The line itself reaches whoever said it as chat.said, as it reaches
		// everybody.
		"chat.say": {priority: priorityUse,
			channel: Call(func(d *Daemon, c *Channel, p wire.ChatSayParams) (any, error) {
				if _, why := d.talk.Say(c.party, p.Text); why != nil {
					return nil, wire.RefusedBy(why)
				}
				return nil, nil
			}),
			ask: onAsk(func(d *Daemon, c *Channel, a wire.SayAsk) (any, error) {
				m, why := d.talk.Say(c.party, a.Text)
				if why != nil {
					return nil, wire.RefusedBy(why)
				}
				return map[string]any{"said": true, "message": m}, nil
			})},
		// What has been said here since the last read, kept for an agent's channel
		// from the moment it opened, then cleared.
		"chat.read": {ask: func(d *Daemon, c *Channel, _ json.RawMessage) (any, error) {
			return map[string]any{"messages": d.talk.Read(c.party)}, nil
		}},
		"channel.people": {ask: func(d *Daemon, _ *Channel, _ json.RawMessage) (any, error) {
			return wire.ChannelPeopleParams{People: d.people()}, nil
		}},
		// What needs a setting the Policy may ask about waits for the answer
		// aside, and comes back here once it is allowed (approvals.go).
		// This computer's screen answers under the capture's lock, ahead of the
		// first picture, so without waiting for room; an Appliance's page
		// answers once it has joined it.
		"screen.start": {priority: priorityUse, appliance: true, channel: gatedHere(wire.KindScreenView, func(d *Daemon, c *Channel, m wire.ChannelMessage) {
			var p wire.ScreenStartParams
			reply := d.ReplyingNow(c, m)
			if c.Routed != nil {
				reply = d.Replying(c, m)
			}
			if len(m.Params) > 0 && json.Unmarshal(m.Params, &p) != nil {
				reply(nil, wire.BadParams)
				return
			}
			d.screen.Start(c.seat, p, reply)
		})},
		// An agent's look at the screen, and its driving of it: one picture each.
		"screen.view": {ask: func(d *Daemon, c *Channel, _ json.RawMessage) (any, error) {
			if err := d.approvalNow(c, wire.KindScreenView, "Screen"); err != nil {
				return nil, err
			}
			return d.screen.Look(c.seat, nil, 0)
		}},
		// The actions are left unread until it is known the agent may drive.
		"screen.use": {ask: onAsk(func(d *Daemon, c *Channel, a wire.ScreenUseAsk) (any, error) {
			if len(a.Actions) == 0 {
				return nil, wire.RefusedBy(wire.Required("nothing_to_do", "actions"))
			}
			if err := d.approvalNow(c, wire.KindScreenControl, "Screen"); err != nil {
				return nil, err
			}
			return d.screen.Look(c.seat, a.Actions, a.SettleMS)
		})},
		"screen.control": {priority: priorityUse, channel: gated(wire.KindScreenControl, Call(func(d *Daemon, c *Channel, _ struct{}) (any, error) { return d.screen.Control(c.seat) }))},
		"screen.stop":    {priority: priorityUse, appliance: true, channel: func(d *Daemon, c *Channel, _ wire.ChannelMessage) { d.screen.Stop(c.seat) }},
		// Input is held to the Policy where it is done (viewing).
		"channel.input": {priority: priorityUse, appliance: true, channel: On(func(d *Daemon, c *Channel, p wire.ChannelInputParams) { d.screen.Input(c.seat, p.Events) })},
		// The list of screens is seeing the screen; choosing one changes the
		// picture under everybody watching, so it is driving it.
		"channel.screens": {priority: priorityUse, channel: func(d *Daemon, c *Channel, m wire.ChannelMessage) {
			var p wire.ChannelScreensParams
			json.Unmarshal(m.Params, &p)
			k := wire.KindScreenView
			if p.Chosen != "" {
				k = wire.KindScreenControl
			}
			gated(k, Call(func(d *Daemon, c *Channel, p wire.ChannelScreensParams) (any, error) {
				var chosen *string
				if p.Chosen != "" {
					chosen = &p.Chosen
				}
				screens, current, err := d.screen.Screens(chosen)
				if err != nil {
					return nil, err
				}
				return wire.ChannelScreensParams{Screens: screens, Chosen: current}, nil
			}))(d, c, m)
		}, ask: onAsk(func(d *Daemon, c *Channel, a wire.ScreensAsk) (any, error) {
			k := wire.KindScreenView
			if a.Chosen != nil {
				k = wire.KindScreenControl
			}
			if err := d.approvalNow(c, k, "Screen"); err != nil {
				return nil, err
			}
			screens, current, err := d.screen.Screens(a.Chosen)
			if err != nil {
				return nil, err
			}
			return map[string]any{"screens": screens, "chosen": current}, nil
		})},
		// Copying and pasting are driving the screen, as Ctrl+C and a paste are on
		// the page.
		"channel.clipboard": {priority: priorityUse, appliance: true,
			channel: gatedHere(wire.KindScreenControl, Call(func(d *Daemon, c *Channel, p wire.ChannelClipboardParams) (any, error) {
				return d.screen.ChannelClipboard(c.seat, p)
			})),
			ask: onAsk(func(d *Daemon, c *Channel, a wire.ClipboardAsk) (any, error) {
				if err := d.approvalNow(c, wire.KindScreenControl, "Clipboard"); err != nil {
					return nil, err
				}
				return d.screen.AskClipboard(c.seat, a.Text)
			})},
		// The shared session: the Terminal, held to Commands on this Device and
		// asked once for each audience on Prompt; an Appliance's own, held to its
		// own Policy.
		"session.open": {priority: priorityUse, appliance: true, channel: gatedHere(wire.KindCommands,
			CallLater(func(_ *Daemon, c *Channel, p wire.SessionOpenParams, reply wire.Reply) { c.line.Open(p, reply) }))},
		"session.size":  {priority: priorityUse, appliance: true, channel: On(func(_ *Daemon, c *Channel, p wire.SessionSizeParams) { c.line.Size(p) })},
		"session.leave": {priority: priorityUse, appliance: true, channel: func(_ *Daemon, c *Channel, _ wire.ChannelMessage) { c.line.Leave(nil) }},
		"session.reset": {priority: priorityUse, appliance: true, channel: Call(func(_ *Daemon, c *Channel, _ struct{}) (any, error) { return c.line.Reset() })},
		// The Terminal everybody on this Device shares, as an agent uses it: typed
		// into, and read as a person reads the screen. On Prompt, once the person
		// at the computer has allowed it.
		"session.type": {ask: onAsk(func(d *Daemon, c *Channel, p wire.SessionTypeParams) (any, error) {
			if err := d.approvalNow(c, wire.KindCommands, "Terminal"); err != nil {
				return nil, err
			}
			return d.terminal.Type(c.logWho(), p)
		})},
		"session.read": {ask: onAsk(func(d *Daemon, c *Channel, _ struct{}) (any, error) {
			if err := d.approvalNow(c, wire.KindCommands, "Terminal"); err != nil {
				return nil, err
			}
			return d.terminal.Read()
		})},
		"device.elevate": {priority: priorityUse,
			channel: CallLater(func(d *Daemon, c *Channel, p wire.DeviceElevateParams, reply wire.Reply) {
				d.elevate.Asked(c.elevateCaller(), p, reply)
			}),
			ask: onAsk(func(d *Daemon, c *Channel, p wire.DeviceElevateParams) (any, error) {
				return d.elevate.Ask(c.elevateCaller(), p)
			})},
		"device.unelevate": {priority: priorityUse,
			channel: Call(func(d *Daemon, c *Channel, _ struct{}) (any, error) {
				return nil, d.elevate.End(c.elevateCaller(), 0)
			}),
			// An agent's session ends a moment after the answer leaves, since it
			// takes this process with it.
			ask: func(d *Daemon, c *Channel, _ json.RawMessage) (any, error) {
				if err := d.elevate.End(c.elevateCaller(), time.Second); err != nil {
					return nil, err
				}
				return map[string]any{"ended": true}, nil
			}},
		// The sound follows Screen View.
		"audio.start": {priority: priorityUse, channel: gated(wire.KindScreenView, Call(func(d *Daemon, c *Channel, _ struct{}) (any, error) { return d.screen.SoundStart(c.seat) }))},
		"audio.stop":  {priority: priorityUse, channel: func(d *Daemon, c *Channel, _ wire.ChannelMessage) { d.screen.SoundStop(c.seat) }},

		"files.list":   {priority: priorityBulk, channel: gated(wire.KindFiles, Call(func(_ *Daemon, c *Channel, p wire.FilesListParams) (any, error) { return c.Files.List(p) }))},
		"files.get":    {priority: priorityBulk, channel: gated(wire.KindFiles, CallLater(func(_ *Daemon, c *Channel, p wire.FilesGetParams, reply wire.Reply) { c.Files.Get(p, reply) }))},
		"files.put":    {priority: priorityBulk, channel: gated(wire.KindFiles, Call(func(_ *Daemon, c *Channel, p wire.FilesPutParams) (any, error) { return c.Files.Put(p) }))},
		"files.delete": {priority: priorityBulk, channel: gated(wire.KindFiles, Call(func(_ *Daemon, c *Channel, p wire.FilesDeleteParams) (any, error) { return c.Files.Remove(p) }))},
		// The word that the client has switched, taken in order with the bulk
		// around it: what arrived directly and was held for the word joins the
		// queue behind it.
		"p2p.switched": {priority: priorityBulk, appliance: true, channel: func(d *Daemon, c *Channel, _ wire.ChannelMessage) { d.DirectOf(c).Switched() }},
	}
}

// channelMethod is what a channel may say as m: nil where it may not, a
// channel for an Appliance saying what is not an Appliance's among them.
func channelMethod(c *Channel, name string) *method {
	m, known := methods()[name]
	if !known || m.channel == nil || (c.Routed != nil && !m.appliance) {
		return nil
	}
	return &m
}
