package device

import (
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"sync"
	"time"
)

// ---- the one table of what may be asked of this Device ----
//
// Every method a caller may use is one entry: its priority on a channel, and
// what is done with it for each caller that may use it -- a person or a
// script on a sealed channel, a channel for a Jump Device, an agent in an ask.
// A method with no handler for a caller is not that caller's, and is answered
// so where it arrives. Nothing on a channel is ever one of this Device's other
// instructions, and each use is checked against the setting it needs before it
// runs, by the dispatcher, not the handler: a person's message is put aside and
// queued again once allowed, and an agent's call waits (approvals.go).
// Each handler only starts what takes long -- a command, a download -- so a
// channel's worker is soon free for the next.

// method is one entry.
type method struct {
	// priority is its place in a channel's queue.
	priority int
	// channel is the method said on a channel, nil for none; jumpDevice is that
	// a channel for a Jump Device may say it too. Anything else would be said
	// to this computer, by somebody who was let onto something else.
	channel    func(d *Daemon, c *Side, m wire.ChannelMessage)
	jumpDevice bool
	// ask is the method asked by an agent on its held channel, nil for none.
	ask askMethod
	// needs is the Policy setting a use of it needs, read from what it
	// carries; nothing for a method that needs none. Every method says.
	needs func(params json.RawMessage) wire.Kind
}

// need is a method that always needs k.
func need(k wire.Kind) func(json.RawMessage) wire.Kind {
	return func(json.RawMessage) wire.Kind { return k }
}

// needsNothing is a method that needs no setting: it starts nothing new, or
// is held to the Policy where it is used.
func needsNothing(json.RawMessage) wire.Kind { return "" }

// screens is the screens and the one shown, chosen first when one is.
func (d *Daemon) screens(chosen *string) (any, error) {
	screens, current, err := d.screen.Screens(chosen)
	if err != nil {
		return nil, err
	}
	return wire.ChannelScreensParams{Screens: screens, Chosen: current}, nil
}

// chooseScreen is screens.update: the screen shown, for everybody watching.
func (d *Daemon) chooseScreen(p wire.ScreensUpdateParams) (any, error) {
	if p.Chosen == "" {
		return nil, wire.RefusedBy(wire.Required("no_chosen", "chosen"))
	}
	return d.screens(&p.Chosen)
}

// actionsNeed is driving the screen, for an agent's use of it with actions to
// take; one with none is refused without asking anybody.
func actionsNeed(params json.RawMessage) wire.Kind {
	var a wire.ScreenUseAsk
	if json.Unmarshal(params, &a) != nil || len(a.Actions) == 0 {
		return ""
	}
	return wire.KindScreenControl
}

// Unchecked is every method that does not say what it needs, which should be
// none.
func Unchecked() []string {
	var out []string
	for name, m := range methods() {
		if m.needs == nil {
			out = append(out, name)
		}
	}
	return out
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
		"channel.heartbeat": {priority: priorityPace, jumpDevice: true, needs: needsNothing, channel: func(*Daemon, *Side, wire.ChannelMessage) {}},
		// An offer is answered aside, one setup at a time, and each candidate goes
		// to the setup it belongs to.
		"p2p.offer":     {priority: priorityPace, jumpDevice: true, needs: needsNothing, channel: On(func(_ *Daemon, c *Side, p wire.DirectParams) { c.Paths.Offer(p) })},
		"p2p.candidate": {priority: priorityPace, jumpDevice: true, needs: needsNothing, channel: On(func(_ *Daemon, c *Side, p wire.CandidateParams) { c.Paths.Candidate(p) })},
		// How far into a file the client has asked for, and the download on its
		// way, stopped: both about a download already allowed.
		"files.more":   {priority: priorityPace, needs: needsNothing, channel: On(func(d *Daemon, c *Side, p wire.FilesMoreParams) { c.Files.Asked(p.Upto) })},
		"files.cancel": {priority: priorityPace, needs: needsNothing, channel: func(_ *Daemon, c *Side, _ wire.ChannelMessage) { c.Files.Cancel() }},
		// More pictures asked for, and the whole screen. Asked for whole, the next
		// picture is the whole screen, and goes even with no ask open.
		// A page sends every picture it has, so neither asks for anything there.
		"screen.ask":  {priority: priorityPace, jumpDevice: true, needs: needsNothing, channel: On(func(d *Daemon, c *Side, p wire.ScreenAskParams) { d.screen.Ask(c.seat, p.N) })},
		"screen.full": {priority: priorityPace, jumpDevice: true, needs: needsNothing, channel: func(d *Daemon, c *Side, _ wire.ChannelMessage) { d.screen.Full(c.seat) }},
		// More of the sound asked for.
		"audio.ask": {priority: priorityPace, needs: needsNothing, channel: On(func(d *Daemon, c *Side, p wire.SoundAskParams) { d.screen.SoundAsk(c.seat, p.N) })},

		// A round trip timed: answered in its turn like anything else, so the
		// time is how long an action takes to come back, and with when it was
		// read and answered, so the page can tell this Device's part of it from
		// the network's.
		"channel.ping": {priority: priorityUse, jumpDevice: true, needs: needsNothing, channel: func(d *Daemon, c *Side, m wire.ChannelMessage) {
			d.Replying(c.Channel, m)(wire.ChannelPongParams{Arrived: m.Arrived, Answered: time.Now().UnixMilli()}, nil)
		}},
		// Talking to whoever is at the computer needs nothing beyond reaching the
		// Device. The line itself reaches whoever said it as chat.said, as it
		// reaches everybody.
		"chat.create": {priority: priorityUse, needs: needsNothing,
			channel: Call(func(d *Daemon, c *Side, p wire.ChatSayParams) (any, error) {
				if _, why := d.talk.Say(c.party, p.Text); why != nil {
					return nil, wire.RefusedBy(why)
				}
				return nil, nil
			}),
			ask: onAsk(func(d *Daemon, c *Side, a wire.SayAsk) (any, error) {
				m, why := d.talk.Say(c.party, a.Text)
				if why != nil {
					return nil, wire.RefusedBy(why)
				}
				return map[string]any{"said": true, "message": m}, nil
			})},
		// What has been said here since the last read, kept for an agent's channel
		// from the moment it opened, then cleared.
		"chat.list": {needs: needsNothing, ask: func(d *Daemon, c *Side, _ json.RawMessage) (any, error) {
			return map[string]any{"messages": d.talk.Read(c.party)}, nil
		}},
		"people.list": {jumpDevice: true, needs: needsNothing, ask: func(d *Daemon, c *Side, _ json.RawMessage) (any, error) {
			return wire.ChannelPeopleParams{People: d.people(c.JumpDevice)}, nil
		}},
		// This computer's screen answers under the capture's lock, ahead of the
		// first picture, so without waiting for room; a Jump Device's page
		// answers once it has joined it.
		"screen.start": {priority: priorityUse, jumpDevice: true, needs: need(wire.KindScreenView), channel: func(d *Daemon, c *Side, m wire.ChannelMessage) {
			var p wire.ScreenStartParams
			reply := d.ReplyingNow(c.Channel, m)
			if c.JumpDevice != nil {
				reply = d.Replying(c.Channel, m)
			}
			if len(m.Params) > 0 && json.Unmarshal(m.Params, &p) != nil {
				reply(nil, wire.BadParams)
				return
			}
			d.screen.Start(c.seat, p, reply)
		}},
		// An agent's text read of the screen, picture of it, and driving of it.
		// On a Web Jump Device it is its page; on an RDP one its desktop, once
		// somebody signed in to it.
		"screen.read": {jumpDevice: true, needs: need(wire.KindScreenView), ask: func(d *Daemon, c *Side, _ json.RawMessage) (any, error) {
			if c.JumpDevice != nil {
				return d.readJumpDevice(c)
			}
			return d.screen.Read()
		}},
		"screen.view": {jumpDevice: true, needs: need(wire.KindScreenView), ask: func(d *Daemon, c *Side, _ json.RawMessage) (any, error) {
			if c.JumpDevice != nil {
				return d.viewJumpDevice(c)
			}
			return d.screen.View(c.seat)
		}},
		"screen.use": {jumpDevice: true, needs: actionsNeed, ask: onAsk(func(d *Daemon, c *Side, a wire.ScreenUseAsk) (any, error) {
			if len(a.Actions) == 0 {
				return nil, wire.RefusedBy(wire.Required("nothing_to_do", "actions"))
			}
			if c.JumpDevice != nil {
				return d.useJumpDevice(c, a.Actions)
			}
			return d.screen.Use(c.seat, a.Actions)
		})},
		"screen.control": {priority: priorityUse, needs: need(wire.KindScreenControl), channel: Call(func(d *Daemon, c *Side, _ struct{}) (any, error) { return d.screen.Control(c.seat) })},
		"screen.stop":    {priority: priorityUse, jumpDevice: true, needs: needsNothing, channel: func(d *Daemon, c *Side, _ wire.ChannelMessage) { d.screen.Stop(c.seat) }},
		// Input is held to the Policy where it is done (viewing).
		"channel.input": {priority: priorityUse, jumpDevice: true, needs: needsNothing, channel: On(func(d *Daemon, c *Side, p wire.ChannelInputParams) { d.screen.Input(c.seat, p.Events) })},
		// The list of screens is seeing the screen; choosing one changes the
		// picture under everybody watching, so it is driving it.
		"screens.list": {priority: priorityUse, needs: need(wire.KindScreenView),
			channel: Call(func(d *Daemon, c *Side, _ struct{}) (any, error) { return d.screens(nil) }),
			ask:     func(d *Daemon, c *Side, _ json.RawMessage) (any, error) { return d.screens(nil) }},
		"screens.update": {priority: priorityUse, needs: need(wire.KindScreenControl),
			channel: Call(func(d *Daemon, c *Side, p wire.ScreensUpdateParams) (any, error) { return d.chooseScreen(p) }),
			ask:     onAsk(func(d *Daemon, c *Side, p wire.ScreensUpdateParams) (any, error) { return d.chooseScreen(p) })},
		// Sending a Web Jump Device's page to an address, or back or forward,
		// is driving it.
		"page.update": {priority: priorityUse, jumpDevice: true, needs: need(wire.KindScreenControl),
			channel: Call(func(d *Daemon, c *Side, p wire.PageUpdateParams) (any, error) { return nil, c.line.Go(p.To) })},
		// Copying and pasting are driving the screen, as Ctrl+C and a paste are on
		// the page.
		"clipboard.read": {priority: priorityUse, jumpDevice: true, needs: need(wire.KindScreenControl),
			channel: Call(func(d *Daemon, c *Side, _ struct{}) (any, error) {
				return d.screen.ChannelClipboard(c.seat, wire.ChannelClipboardParams{})
			}),
			ask: func(d *Daemon, c *Side, _ json.RawMessage) (any, error) {
				if c.JumpDevice != nil {
					return d.jumpDeviceClipboard(c, nil)
				}
				return d.screen.AskClipboard(c.seat, nil)
			}},
		"clipboard.update": {priority: priorityUse, jumpDevice: true, needs: need(wire.KindScreenControl),
			channel: Call(func(d *Daemon, c *Side, p wire.ClipboardUpdateParams) (any, error) {
				if p.Text == "" {
					return nil, wire.RefusedBy(wire.Required("no_text", "text"))
				}
				return d.screen.ChannelClipboard(c.seat, wire.ChannelClipboardParams{Text: p.Text})
			}),
			ask: onAsk(func(d *Daemon, c *Side, p wire.ClipboardUpdateParams) (any, error) {
				if p.Text == "" {
					return nil, wire.RefusedBy(wire.Required("no_text", "text"))
				}
				if c.JumpDevice != nil {
					return d.jumpDeviceClipboard(c, &p.Text)
				}
				return d.screen.AskClipboard(c.seat, &p.Text)
			})},
		// What the client types into its session, and a file's bytes on their way
		// in, are raw frames, which carry no audience: they belong to the side
		// whose call opened the session or the upload.
		// The shared session: the Terminal, held to Commands on this Device and
		// asked once for each audience on Prompt; a Jump Device's own, held to its
		// own Policy.
		"session.open":  {priority: priorityUse, jumpDevice: true, needs: need(wire.KindCommands), channel: CallLater(func(_ *Daemon, c *Side, p wire.SessionOpenParams, reply wire.Reply) { c.frames.Store(c); c.line.Open(p, reply) })},
		"session.size":  {priority: priorityUse, jumpDevice: true, needs: needsNothing, channel: On(func(_ *Daemon, c *Side, p wire.SessionSizeParams) { c.line.Size(p) })},
		"session.leave": {priority: priorityUse, jumpDevice: true, needs: needsNothing, channel: func(_ *Daemon, c *Side, _ wire.ChannelMessage) { c.line.Leave(nil) }},
		"session.clear": {priority: priorityUse, jumpDevice: true, needs: needsNothing, channel: Call(func(_ *Daemon, c *Side, _ struct{}) (any, error) { return c.line.Clear() })},
		// The Terminal everybody on this Device shares, as an agent uses it: typed
		// into, and read as a person reads the screen. On an SSH Jump Device it is
		// its login, once somebody signed in to it.
		"terminal.type": {jumpDevice: true, needs: need(wire.KindCommands), ask: onAsk(func(d *Daemon, c *Side, p wire.SessionTypeParams) (any, error) {
			return d.terminal.Type(c.Who(), c.JumpDevice, p)
		})},
		"terminal.run": {jumpDevice: true, needs: need(wire.KindCommands), ask: onAsk(func(d *Daemon, c *Side, p wire.TerminalRunParams) (any, error) {
			return d.terminal.Run(c.Who(), c.JumpDevice, p)
		})},
		"terminal.read": {jumpDevice: true, needs: need(wire.KindCommands), ask: onAsk(func(d *Daemon, c *Side, _ struct{}) (any, error) {
			return d.terminal.Read(c.JumpDevice)
		})},
		// An agent signing in to an SSH or RDP Jump Device nobody is signed in
		// to, held to the Jump Device's own level there.
		"sign_in.create": {jumpDevice: true, needs: needsNothing, ask: onAsk(func(d *Daemon, c *Side, p wire.JumpDeviceSignInParams) (any, error) {
			return d.terminal.SignIn(c.Who(), c.JumpDevice, c.Audience, p)
		})},
		// Elevating is held to the Policy where it is done (elevate).
		"elevation.create": {priority: priorityUse, needs: needsNothing,
			channel: CallLater(func(d *Daemon, c *Side, p wire.DeviceElevateParams, reply wire.Reply) {
				d.elevate.Asked(c.elevateCaller(), p, reply)
			}),
			ask: onAsk(func(d *Daemon, c *Side, p wire.DeviceElevateParams) (any, error) {
				return d.elevate.Ask(c.elevateCaller(), p)
			})},
		// The session ends a moment after the answer leaves, since it takes this
		// process with it: ended at once, it closed the channel under the answer.
		"elevation.delete": {priority: priorityUse, needs: needsNothing,
			channel: Call(func(d *Daemon, c *Side, _ struct{}) (any, error) {
				return nil, d.elevate.End(c.elevateCaller(), time.Second)
			}),
			ask: func(d *Daemon, c *Side, _ json.RawMessage) (any, error) {
				if err := d.elevate.End(c.elevateCaller(), time.Second); err != nil {
					return nil, err
				}
				return map[string]any{"ended": true}, nil
			}},
		// The sound follows Screen View.
		"audio.start": {priority: priorityUse, needs: need(wire.KindScreenView), channel: Call(func(d *Daemon, c *Side, _ struct{}) (any, error) { return d.screen.SoundStart(c.seat) })},
		"audio.stop":  {priority: priorityUse, needs: needsNothing, channel: func(d *Daemon, c *Side, _ wire.ChannelMessage) { d.screen.SoundStop(c.seat) }},

		"files.list":   {priority: priorityBulk, needs: need(wire.KindFiles), channel: Call(func(_ *Daemon, c *Side, p wire.FilesListParams) (any, error) { return c.Files.List(p) })},
		"files.get":    {priority: priorityBulk, needs: need(wire.KindFiles), channel: CallLater(func(_ *Daemon, c *Side, p wire.FilesGetParams, reply wire.Reply) { c.Files.Get(p, reply) })},
		"files.put":    {priority: priorityBulk, needs: need(wire.KindFiles), channel: Call(func(_ *Daemon, c *Side, p wire.FilesPutParams) (any, error) { c.frames.Store(c); return c.Files.Put(p) })},
		"files.delete": {priority: priorityBulk, needs: need(wire.KindFiles), channel: Call(func(_ *Daemon, c *Side, p wire.FilesDeleteParams) (any, error) { return c.Files.Remove(p) })},
		// The word that the client has switched, taken in order with the bulk
		// around it: what arrived directly and was held for the word joins the
		// queue behind it.
		"p2p.switched": {priority: priorityBulk, jumpDevice: true, needs: needsNothing, channel: func(d *Daemon, c *Side, _ wire.ChannelMessage) { d.DirectOf(c.Channel).Switched() }},
	}
}

// channelMethod is what a channel may say as m: nil where it may not, a
// channel for a Jump Device saying what is not a Jump Device's among them.
// A method that is only asked may be said too, and is answered as an ask.
func channelMethod(c *Channel, name string) *method {
	m, known := methods()[name]
	if !known || (m.channel == nil && m.ask == nil) || (c.JumpDevice != nil && !m.jumpDevice) {
		return nil
	}
	return &m
}
