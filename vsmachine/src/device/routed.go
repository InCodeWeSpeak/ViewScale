package device

import (
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// ---- Appliances ----
//
// An Appliance runs no software, so this Device speaks for it: a channel
// opened for one lands here, held to the Appliance's own Policy, and does
// nothing but carry a connection there. Nothing on such a channel reaches this
// computer: Heard lets through only what the one table marks an Appliance's.

// routedSet is the app server saying what this Device carries now. Each
// Appliance's Policy is taken as this Device's own is: with Policy updates on,
// or once Get Policy is pressed. With updates off, an Appliance keeps the
// Policy it holds. Where each is, and which are carried, is always taken.
func (d *Daemon) routedSet(params json.RawMessage) {
	var p wire.RoutedSetParams
	if json.Unmarshal(params, &p) != nil {
		return
	}
	switches := d.policy.Get()
	held, changed, forgotten := d.appliances.Set(p.Devices, switches.AcceptsUpdates || switches.GetPolicy)
	// An Appliance gone, or moved, takes its channels with it, and so does a
	// Policy taken for it: what a channel may do was settled as it opened,
	// under the Policy held then.
	for _, c := range d.channels() {
		if c.Routed != nil {
			if now, ok := held[c.Routed.ID]; !ok || now.Address != c.Routed.Address || now.Port != c.Routed.Port || now.Hash != c.Routed.Hash {
				d.CloseChannel(c.ChannelID, wire.ErrDisconnected)
			}
		}
	}
	// Its shared session goes with it, and what its page signed in with, and
	// then its folder.
	for _, id := range forgotten {
		d.terminal.Forget(id)
	}
	d.appliances.Prune()
	d.appliances.Watch(d.runContext(), changed)
	d.reportPolicy()
}
