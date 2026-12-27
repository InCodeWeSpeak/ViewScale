package device

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/viewing"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
)

// ---- asks carried by the app server ----
//
// An agent through the app server holds no socket and no key. Its channel is
// opened when it connects to this Device and stays open while its hold lasts;
// each tool call is one ask on that channel, carried by the app server as one
// request and answered as one, so the app server hands each answer back to
// the call that asked and has nothing else to sort. An ask is sealed with the
// channel's keys like anything else on a channel, and says its audience as
// any call does: the app server, which seals it, writes agent. Every ask is
// checked against what the Policy lets that audience do as it stands when the
// ask arrives, and one the Policy says to ask about waits in the call for the
// person at the computer to answer. A page may make the same asks on its own
// channel (channelSaid).

func (d *Daemon) AgentAsk(params wire.AgentAskParams) (any, error) {
	c := d.Channel(params.ChannelID)
	if c == nil || c.Keys == nil {
		return nil, wire.RefusedBy(wire.NotFound(wire.CodeNoSuchChannel, "Channel"))
	}
	// The ask is sealed with the channel's keys, as a person's frames are,
	// and so is the answer: the app server holds the viewer key for the agent.
	var p wire.AgentAsk
	sealed, err := wire.B64.DecodeString(params.Sealed)
	if err == nil {
		sealed, err = c.Keys.OpenFromViewerBytes(sealed)
	}
	if err != nil || json.Unmarshal(sealed, &p) != nil {
		return nil, errUnsealedAsk
	}
	c.touch()
	result, err := d.agentAsk(c, p)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	answer, err := c.Keys.SealToViewerBytes(plain)
	if err != nil {
		return nil, err
	}
	return map[string]string{"sealed": wire.B64.EncodeToString(answer)}, nil
}

var errUnsealedAsk = wire.RefusedBy(wire.MustBe("unsealed_ask", "sealed", "an ask sealed with the channel's keys"))

// agentAsk is one ask, opened. Its audience is let in at its first ask on the
// channel, as a call on a channel is.
func (d *Daemon) agentAsk(c *Channel, p wire.AgentAsk) (any, error) {
	method := methods()[p.Method]
	if method.ask == nil {
		return nil, wire.RefusedBy(wire.Unknown("no_such_ask", "method", p.Method))
	}
	if !p.Audience.Valid() {
		return nil, wire.RefusedBy(wire.ErrAudience)
	}
	// A Jump Device's channel asks only what a Jump Device has.
	if c.JumpDevice != nil && !method.jumpDevice {
		return nil, wire.RefusedBy(wire.FeatureUnavailable("on_jump_device", p.Method, "channel is to a Jump Device"))
	}
	s := c.Side(p.Audience)
	if s == nil {
		k, why := letIn(c, p.Audience)
		if why != nil {
			return nil, wire.RefusedBy(why)
		}
		if why := d.Approval(c, p.Audience, k, func() {
			d.send(wire.Notify("ask.waiting", wire.AskWaitingParams{ChannelID: c.ChannelID, Kind: k}))
		}); why != nil {
			return nil, wire.RefusedBy(why)
		}
		s = d.joinSide(c, p.Audience)
	}
	if k := method.needs(p.Params); k != "" {
		if err := d.approvalNow(c, p.Audience, k); err != nil {
			return nil, err
		}
	}
	return method.ask(d, s, p.Params)
}

// readJumpDevice reads visible UI elements from a Web Jump Device's page;
// RDP Jump Devices have no accessibility tree.
func (d *Daemon) readJumpDevice(c *Side) (any, error) {
	_, page, err := c.line.Desktop()
	if err != nil {
		return nil, err
	}
	out, err := page.Elements()
	if err != nil {
		return nil, wire.RefusedBy(err)
	}
	return out, nil
}

// viewJumpDevice is an agent's one picture of a Web Jump Device's page or an
// RDP Jump Device's desktop: the last picture it drew, the one whoever joins
// next is sent.
func (d *Daemon) viewJumpDevice(c *Side) (any, error) {
	h, _, err := c.line.Desktop()
	if err != nil {
		return nil, err
	}
	// A desktop just signed in to may not have drawn yet.
	for waited := time.Duration(0); ; waited += lookStep {
		if frame := h.Picture(); len(frame) >= 2 && frame[0] == 0xff && frame[1] == 0xd8 {
			return map[string]any{"image": base64.StdEncoding.EncodeToString(frame)}, nil
		}
		if waited >= lookWait {
			return nil, wire.RefusedBy(wire.Failed("no_picture", "Screenshot", fmt.Sprintf("no frame in %d seconds", int(lookWait.Seconds()))))
		}
		time.Sleep(lookStep)
	}
}

// useJumpDevice injects pointer and keyboard events onto a Web Jump Device's
// page or an RDP Jump Device's desktop.
func (d *Daemon) useJumpDevice(c *Side, actions json.RawMessage) (any, error) {
	_, page, err := c.line.Desktop()
	if err != nil {
		return nil, err
	}
	events, err := viewing.Events(actions)
	if err != nil {
		return nil, wire.RefusedBy(err)
	}
	if len(events) == 0 {
		return nil, wire.RefusedBy(wire.Required("nothing_to_do", "actions"))
	}
	if err := page.Pointer().Inject(events); err != nil {
		return nil, wire.RefusedBy(err)
	}
	return map[string]any{"ok": true}, nil
}

// jumpDeviceClipboard is an agent's clipboard on a Web Jump Device's page or
// an RDP Jump Device's desktop, as a person's is: text pasted by typing it, or
// with none, what is selected on the page or the last text the host copied.
func (d *Daemon) jumpDeviceClipboard(c *Side, text *string) (any, error) {
	_, page, err := c.line.Desktop()
	if err != nil {
		return nil, err
	}
	if text != nil {
		page.Paste(*text)
		return map[string]any{"typed": true}, nil
	}
	copied, err := page.Selected()
	if err != nil {
		return nil, wire.RefusedBy(err)
	}
	return map[string]any{"text": copied}, nil
}

// How long a look at a Jump Device's desktop waits for its first picture, and
// how often it checks.
const (
	lookWait = 15 * time.Second
	lookStep = 100 * time.Millisecond
)

// askMethod is what one of an agent's asks does, and what it answers.
type askMethod func(d *Daemon, c *Side, params json.RawMessage) (any, error)

// onAsk reads what an ask carries into P and hands it on. An ask whose params
// do not read is refused; one with none hands on P empty.
func onAsk[P any](handle func(*Daemon, *Side, P) (any, error)) askMethod {
	return func(d *Daemon, c *Side, params json.RawMessage) (any, error) {
		var p P
		if len(params) > 0 && json.Unmarshal(params, &p) != nil {
			return nil, wire.Refused("unreadable_ask", wire.TextBadParams)
		}
		return handle(d, c, p)
	}
}
