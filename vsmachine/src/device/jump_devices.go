package device

import (
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// ---- Jump Devices ----
//
// A Jump Device runs no software, so this Device speaks for it: a channel
// opened for one lands here, held to the Jump Device's own Policy, and does
// nothing but carry a connection there. Nothing on such a channel reaches this
// computer: Heard lets through only what the one table marks a Jump Device's.

// jumpDevicesSet is the app server saying what this Device carries now. Each
// Jump Device's Policy is taken as this Device's own is: with Policy updates on,
// or once Get Policy is pressed. With updates off, a Jump Device keeps the
// Policy it holds. Where each is, and which are carried, is always taken.
func (d *Daemon) jumpDevicesSet(params json.RawMessage) {
	var p wire.JumpDevicesSetParams
	if json.Unmarshal(params, &p) != nil {
		return
	}
	switches := d.policy.Get()
	held, changed, forgotten := d.jumpDevices.Set(p.Devices, switches.AcceptsUpdates || switches.GetPolicy)
	// A Jump Device gone, or moved, takes its channels with it, and so does a
	// Policy taken for it: what a channel may do was settled as it opened,
	// under the Policy held then.
	for _, c := range d.channels() {
		if c.JumpDevice != nil {
			if now, ok := held[c.JumpDevice.ID]; !ok || now.Address != c.JumpDevice.Address || now.Port != c.JumpDevice.Port || now.Hash != c.JumpDevice.Hash {
				d.CloseChannel(c.ChannelID, wire.ErrDisconnected)
			}
		}
	}
	// Its shared session goes with it, and what its page signed in with, and
	// then its folder.
	for _, id := range forgotten {
		d.terminal.Forget(id)
	}
	d.jumpDevices.Prune()
	d.jumpDevices.Watch(d.runContext(), changed)
	d.reportPolicy()
}
