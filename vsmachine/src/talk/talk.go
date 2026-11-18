// Package talk is chat on this Device: a line said on a channel, typed at
// this computer, or said by ViewScale itself, kept in the chat log and sent
// on to every person connected. Every channel hears it. Talking to whoever is
// at a computer is a smaller thing than watching them work, and needs no
// permission beyond reaching the Device.
package talk

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
)

// Talk is the chat on this Device.
type Talk struct {
	log *chat.Log
	// everyone is every party a line goes on to now, and chatting whether a
	// window's chat link is open, so a line need not be raised as a desktop
	// notification too.
	everyone func() []*Party
	chatting func() bool
}

func New(log *chat.Log, everyone func() []*Party, chatting func() bool) *Talk {
	return &Talk{log: log, everyone: everyone, chatting: chatting}
}

// Who is a party as the chat names it: its account's name and id, how the
// log names it, and whether it is an agent.
type Who struct {
	Name, UserID, Log string
	Agent             bool
}

// Party is one channel in the chat: who is on it, its queue of what was said
// since it came, and when it last said a line, in Unix milliseconds.
type Party struct {
	client wire.Client
	allow  *lanes.Allowance
	who    Who
	// sealed is a channel a line may be pushed to; an agent's is not. queue
	// is its queue in the log, -1 until it joins.
	sealed bool
	queue  int
	at     atomic.Int64
}

// Party is a channel's place in the chat, hearing nothing until it joins. Its
// lines are held to its allowance.
func (t *Talk) Party(client wire.Client, allow *lanes.Allowance, who Who, sealed bool) *Party {
	return &Party{client: client, allow: allow, who: who, sealed: sealed, queue: -1}
}

// Join is the party starting to listen, before anything can say a line to
// it. It hears what is said from now.
func (t *Talk) Join(p *Party) { p.queue = t.log.Listen(p.allow) }

// Leave is a channel gone, and what was kept for it nobody to read. One that
// never joined had nothing kept.
func (t *Talk) Leave(p *Party) { t.log.Unsubscribe(p.queue) }

// Read is what has been said since the party last read, kept for an agent's
// channel from the moment it opened, then cleared.
func (t *Talk) Read(p *Party) []wire.ChatMessage { return t.log.Drain(p.queue) }

// out sends a person's channel what is waiting in its queue. An agent's
// channel is sent nothing: it has no seal, so a line pushed to it would cross
// the app server in the clear, and it takes its queue when it reads the chat.
func (t *Talk) out(p *Party) {
	if !p.sealed {
		return
	}
	for _, m := range t.log.Drain(p.queue) {
		m := m
		p.client.SayNow("chat.said", wire.ChatSaidParams{Message: &m})
	}
}

// everywhere is a line, already queued for every listener, going out to the
// people connected; agents and the window on this computer collect theirs
// when they ask.
func (t *Talk) everywhere() {
	for _, p := range t.everyone() {
		t.out(p)
	}
}

// Say is a line said by whoever is on a channel: kept, sent to everybody, and
// raised at this computer. A refusal answers why: a line with nothing in it,
// one over MaxText, or one sooner than Every after the channel's last.
func (t *Talk) Say(p *Party, said string) (wire.ChatMessage, error) {
	switch line := strings.TrimSpace(said); {
	case line == "":
		return wire.ChatMessage{}, errNothingToSay
	case len(line) > chat.MaxText:
		return wire.ChatMessage{}, wire.Exceeds("line_too_long", "text", wire.Size(chat.MaxText))
	}
	now := time.Now().UnixMilli()
	last := p.at.Load()
	if now-last < chat.Every.Milliseconds() || !p.at.CompareAndSwap(last, now) {
		return wire.ChatMessage{}, wire.RateLimited("too_fast", chat.Every)
	}
	side := chat.FromPerson
	if p.who.Agent {
		side = chat.FromAgent
	}
	m, ok := t.log.Add(side, p.who.Name, p.who.UserID, said)
	if !ok {
		return m, errNothingToSay
	}
	audit.Line(p.who.Log, "Chat: "+audit.OneLine(m.Text, 500))
	t.everywhere()
	// Surface it to the person at the computer. On a Linux desktop no window could
	// be drawn on, this is a desktop notification, which takes a second to raise,
	// so it is raised aside rather than holding up the next line; elsewhere the
	// window shows it and this is a no-op.
	go window.NotifyDesktop(whoSaid(m), said, t.chatting())
	return m, nil
}

var errNothingToSay = wire.Required("nothing_to_say", "text")

// whoSaid is the name to show a chat line under: the sender's, or the side
// when it has none.
func whoSaid(m wire.ChatMessage) string {
	if m.Who != "" {
		return m.Who
	}
	if m.Side == chat.FromAgent {
		return "ViewScale agent"
	}
	return "ViewScale"
}

// Here is a line typed at this computer.
func (t *Talk) Here(text string) {
	if m, ok := t.log.Add(chat.FromDevice, "", "", text); ok {
		audit.Line(audit.HostName(), "Chat: "+audit.OneLine(m.Text, 500))
		t.everywhere()
	}
}

// Landed tells whoever is at this computer where a file went. Said by
// ViewScale, not by whoever is sitting here: a notice under their own name
// read as a line they had typed.
func (t *Talk) Landed(path string) {
	if _, ok := t.log.Add(chat.FromSystem, "", "", "A file was put on this computer: "+path); ok {
		t.everywhere()
	}
}

// Joined is ViewScale saying somebody arrived, to everybody.
func (t *Talk) Joined(m wire.ChatMessage) {
	m.Side = chat.FromSystem
	if _, ok := t.log.Record(m, false); ok {
		t.everywhere()
	}
}
