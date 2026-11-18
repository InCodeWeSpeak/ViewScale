package device

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"encoding/json"

)

// ---- Appliances (routes) ----
//
// An Appliance runs no software, so this Device speaks for it: a channel
// opened for one lands here, held to the Appliance's own Policy, and does
// nothing but carry a connection there. Nothing on such a channel reaches this
// computer: Heard lets through only what the one table marks an Appliance's.

// routedSet is the app server saying what this Device carries now.
func (d *Daemon) routedSet(params json.RawMessage) {
	var p wire.RoutedSetParams
	if json.Unmarshal(params, &p) != nil {
		return
	}
	held, changed, forgotten := d.routes.Set(p.Devices)
	// An Appliance gone, or moved, takes its channels with it.
	for _, c := range d.channels() {
		if c.Routed != nil {
			if now, ok := held[c.Routed.ID]; !ok || now.Address != c.Routed.Address || now.Port != c.Routed.Port {
				d.CloseChannel(c.ChannelID, wire.ErrDisconnected)
			}
		}
	}
	// Its shared session goes with it, and what its page signed in with.
	for _, id := range forgotten {
		d.terminal.Forget(id)
	}
	d.routes.Watch(d.runContext(), changed)
}
