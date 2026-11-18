package device

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"encoding/json"

)

// ---- an agent's asks ----
//
// An agent holds no socket and no key. Its channel is opened when it connects
// to this Device and stays open while its hold lasts; each tool call is one
// ask on that channel, carried by the app server as one request and answered as
// one, so the app server hands each answer back to the call that asked and has
// nothing else to sort. Every ask is checked against what the Policy lets
// agents do as it stands when the ask arrives, and one the Policy says to ask
// about waits in the call for the person at the computer to answer.

func (d *Daemon) AgentAsk(p wire.AgentAskParams) (any, error) {
	c := d.Channel(p.ChannelID)
	// Only an agent's held channel is asked on this way: anything sealed
	// travels on the channel itself.
	if c == nil || c.Keys != nil {
		return nil, wire.RefusedBy(wire.NotFound(wire.CodeNoSuchChannel, "Channel"))
	}
	c.touch()
	ask := methods()[p.Method].ask
	if ask == nil {
		return nil, wire.RefusedBy(wire.Unknown("no_such_ask", "method", p.Method))
	}
	return ask(d, c, p.Params)
}

// askMethod is what one of an agent's asks does, and what it answers.
type askMethod func(d *Daemon, c *Channel, params json.RawMessage) (any, error)

// onAsk reads what an ask carries into P and hands it on. An ask whose params
// do not read is refused; one with none hands on P empty.
func onAsk[P any](handle func(*Daemon, *Channel, P) (any, error)) askMethod {
	return func(d *Daemon, c *Channel, params json.RawMessage) (any, error) {
		var p P
		if len(params) > 0 && json.Unmarshal(params, &p) != nil {
			return nil, wire.Refused("unreadable_ask", wire.TextBadParams)
		}
		return handle(d, c, p)
	}
}
