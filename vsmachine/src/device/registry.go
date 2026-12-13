package device

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"sync"
)

// ---- the channels on this Device ----

// registry is every channel open on this Device, those waiting to be let in,
// who was last written as here, and the wait that ends a temporary session
// nobody is connected to, under its own lock. Nothing else is done under it:
// what a change means to the gate or to a feature is told after it is let go.
type registry struct {
	mu   sync.Mutex
	open map[string]*Channel
	// Channels waiting to be let in, by id, so one the app server closes
	// before it is answered stops waiting.
	pending map[string]*Channel
	// present is who was last written as here, so the log says who joined and
	// left rather than each channel.
	present map[string]string
	// sessions is how many times the channels have gone from none to some:
	// the number of the session now, which the gate keeps its Allows for.
	sessions uint64
}

// How many channels a Device holds at once, of every kind together.
const MaxChannels = 16

// AddChannel takes a place for a channel, if one is free.
func (d *Daemon) AddChannel(c *Channel) bool {
	r := &d.reg
	r.mu.Lock()
	if _, again := r.open[c.ChannelID]; !again && len(r.open) >= MaxChannels {
		r.mu.Unlock()
		return false
	}
	if len(r.open) == 0 {
		r.sessions++
	}
	r.open[c.ChannelID] = c
	session := r.sessions
	r.mu.Unlock()
	d.gate.Opened(session)
	// Let in by the person at the computer: later channels of its audience
	// join without asking, for the session.
	if c.admitted {
		d.gate.KeepIn(session, c.OpenedAs, wire.KindConnect)
	}
	return true
}

func (d *Daemon) Channel(id string) *Channel {
	d.reg.mu.Lock()
	defer d.reg.mu.Unlock()
	return d.reg.open[id]
}

// OpenCount is how many channels are open, of every kind together.
func (d *Daemon) OpenCount() int {
	d.reg.mu.Lock()
	defer d.reg.mu.Unlock()
	return len(d.reg.open)
}

// channels is every channel open now.
func (d *Daemon) channels() []*Channel {
	d.reg.mu.Lock()
	defer d.reg.mu.Unlock()
	out := make([]*Channel, 0, len(d.reg.open))
	for _, c := range d.reg.open {
		out = append(out, c)
	}
	return out
}

// chatChannels is every client connected to this Device, not a Jump Device,
// so a line said at this computer reaches all of them and a line said by one
// reaches the others.
func (d *Daemon) chatChannels() []*Channel {
	open := d.channels()
	out := open[:0]
	for _, c := range open {
		if c.JumpDevice == nil {
			out = append(out, c)
		}
	}
	return out
}

// chatParties is the same channels as the chat holds them.
func (d *Daemon) chatParties() []*chat.Party {
	open := d.chatChannels()
	out := make([]*chat.Party, 0, len(open))
	for _, c := range open {
		for _, s := range c.allSides() {
			out = append(out, s.party)
		}
	}
	return out
}

// waiting is a channel waiting to be let in, until done is called.
func (d *Daemon) waiting(c *Channel) (done func()) {
	r := &d.reg
	r.mu.Lock()
	r.pending[c.ChannelID] = c
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		if r.pending[c.ChannelID] == c {
			delete(r.pending, c.ChannelID)
		}
		r.mu.Unlock()
	}
}

// CloseChannel ends a client's channel: everything it was doing ends with it,
// and the client is told why. One still waiting to be let in stops waiting.
// The last channel closing ends the session: everything the person at the
// computer allowed for it is forgotten, for people and agents, and the next
// channel is asked about again where the Policy says to ask.
func (d *Daemon) CloseChannel(id string, why error) {
	r := &d.reg
	r.mu.Lock()
	c, ok := r.open[id]
	delete(r.open, id)
	none, session := len(r.open) == 0, r.sessions
	waiting := r.pending[id]
	r.mu.Unlock()
	// The last channel closing ends the session, and what was allowed for it.
	if none {
		d.gate.Closed(session)
	}
	if waiting != nil {
		waiting.Stop()
	}
	if !ok {
		return
	}
	// Its pointer and keyboard are let go of, it watches and hears nothing
	// more, and it leaves its session.
	sides := c.allSides()
	for _, s := range sides {
		d.screen.Close(s.seat)
		s.line.Close()
	}
	c.Stop()
	c.Lanes.Close()
	c.Paths.Close()
	// An upload cut off part way is closed and removed with its channel, or its
	// file stays open in this process until it restarts.
	// The chat kept for it has nobody to read it.
	for _, s := range sides {
		s.Files.Close()
		d.talk.Leave(s.party)
	}
	d.send(wire.Notify("channel.close", wire.ChannelCloseParams{ChannelID: id, Why: wire.WhyOf(why)}))
	d.peopleChanged()
}

// CloseChannels closes every channel, telling each why.
func (d *Daemon) CloseChannels(why error) {
	for _, c := range d.channels() {
		d.CloseChannel(c.ChannelID, why)
	}
}

// What every open channel is allowed now, asked again rather than remembered:
// a screen switched off stops, driving withdrawn leaves the picture, and
// sound switched off stops. Only off takes away what is open: a setting
// turned to prompt asks at the next use that needs it, and what was given
// before stays given.
func (d *Daemon) enforceCaps() {
	for _, c := range d.channels() {
		for _, s := range c.allSides() {
			d.screen.Enforce(s.seat)
		}
	}
}
