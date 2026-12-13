package device

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"context"
	"sort"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
)

// ---- who is on this Device ----

// people is everybody with a channel open here, one entry a channel; the page
// puts one account's channels together.
func (d *Daemon) people(on *wire.JumpDevice) []wire.PersonOn {
	open := d.channels()
	out := make([]wire.PersonOn, 0, len(open))
	for _, c := range open {
		if sameSpot(c.JumpDevice, on) {
			out = append(out, wire.PersonOn{UserID: c.userID, Who: c.who, Client: c.client})
		}
	}
	return out
}

// sameSpot is whether two channels are on the same thing: this Device, or
// the same one of its Jump Devices.
func sameSpot(a, b *wire.JumpDevice) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.ID == b.ID
}

// onDevice is who the window says is here: each account once, however many
// channels it holds and whatever they came in on, in the order of their names.
func (d *Daemon) onDevice() []wire.PresentOn {
	at := map[string]int{}
	out := []wire.PresentOn{}
	for _, c := range d.channels() {
		key := c.userID
		if key == "" {
			key = c.who
		}
		i, seen := at[key]
		if !seen {
			i = len(out)
			at[key] = i
			out = append(out, wire.PresentOn{Name: c.shown()})
		}
		for _, s := range c.allSides() {
			if s.Audience == wire.AudienceAgent {
				out[i].Agent = true
			} else {
				out[i].Person = true
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// windowName is a channel's name in the window on the computer, for audience
// a: an agent is its person's.
func windowName(c *Channel, a wire.Audience) string {
	if a == wire.AudienceAgent {
		return c.shown() + "'s agent"
	}
	return c.shown()
}

// arrivals writes who joined and who left: an account once however many tabs
// it holds here, and its agent apart from it, whichever channel it is on. A person joining is
// said in the chat as well, so whoever is at this computer and everybody else
// on it sees who has arrived; an agent is said in the window on the computer
// alone, since its every ask holds a channel of its own.
func (d *Daemon) arrivals() {
	d.reg.mu.Lock()
	here := map[string]string{}
	person := map[string]bool{}
	name := map[string]string{}
	for _, c := range d.reg.open {
		for _, s := range c.allSides() {
			key := c.userID + "/" + s.Who()
			here[key] = s.Who()
			person[key] = s.Audience == wire.AudiencePerson
			name[key] = windowName(c, s.Audience)
		}
	}
	before := d.reg.present
	d.reg.present = here
	d.reg.mu.Unlock()
	for key, who := range here {
		if _, was := before[key]; !was {
			audit.Line(who, "Joined.")
			if !person[key] {
				d.chatLog.Note(wire.ChatMessage{Text: name[key] + " joined.", Joined: name[key]})
				continue
			}
			d.talk.Joined(wire.ChatMessage{Text: who + " joined.", Joined: name[key]})
		}
	}
	for key, who := range before {
		if _, is := here[key]; !is {
			audit.Line(who, "Left.")
		}
	}
}

// peopleChanged tells every client who is on what it is on now -- this
// Device, or one of its Jump Devices -- and writes who joined or left. An
// agent's held channel has nobody at the other end to tell.
func (d *Daemon) peopleChanged() {
	d.arrivals()
	for _, c := range d.channels() {
		if c.Keys != nil {
			d.sayNow(c, "people.list", wire.ChannelPeopleParams{People: d.people(c.JumpDevice)})
		}
	}
}

// ---- quiet channels ----

// How long a channel may go without a word from its client before it is
// closed. The page says "channel.heartbeat" every minute, so
// only one that has gone -- a laptop shut, a network lost -- goes quiet. An
// agent's asks are its only words, so its channel closes when its hold
// would lapse.
const channelIdle = 10 * time.Minute

// touch notes that the client said something.
func (c *Channel) touch() { c.heardAt.Store(time.Now().Unix()) }

// closeIdle closes, once a minute, every channel that has gone quiet.
func (d *Daemon) closeIdle(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		cutoff := time.Now().Add(-channelIdle).Unix()
		for _, c := range d.chatChannels() {
			if c.heardAt.Load() < cutoff {
				d.CloseChannel(c.ChannelID, wire.InState("idle", "Channel", "idle"))
			}
		}
	}
}
