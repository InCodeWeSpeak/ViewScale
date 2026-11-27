// Package gate is where the Policy is checked before anything runs: its
// levels, what the person at the computer allowed for the session, and the one
// way they are asked. A setting at prompt asks before it is used, and an Allow
// is kept for the session -- while anybody is still connected, for that
// audience alone. A person's Allow never covers an agent, and an agent's never
// covers a person. It is forgotten when the last channel closes, and by Stop
// allowing in the window. A Deny is never kept: the next use asks again.
//
// Every question goes through one turn, one at a time, so a question waiting
// behind another is not asked at all when the answer before it covers it, and
// each waits AskWait from when it was asked, the wait behind another included.
package gate

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
)

// Asker puts a question to the person at the computer, and answers what was
// said and the account that said it.
type Asker interface {
	Ask(q wire.Question, wait time.Duration, gone <-chan struct{}) (wire.Choice, string)
}

// Caller is who asks: its audience, how the person at the computer reads it
// (Who, with its address; Name, its name alone), how the log names it, the
// Jump Device it is for, and when it has gone.
type Caller struct {
	Audience       wire.Audience
	Who, Name, Log string
	JumpDevice     string
	Gone           <-chan struct{}
}

// Gate is one Device's Policy checks and its one turn at asking.
type Gate struct {
	policy *store.Policy
	ask    Asker

	mu       sync.Mutex
	approved map[wire.Audience]map[wire.Kind]bool
	// The session the Allows are kept for, numbered by whoever counts the
	// channels: whether any channel is open in it, and the newest session
	// known to be over. An Allow is kept only while a channel is open.
	session, over uint64
	open          bool
	turn          chan struct{}
}

func New(p *store.Policy, ask Asker) *Gate {
	return &Gate{policy: p, ask: ask, turn: make(chan struct{}, 1)}
}

// Standing is how this audience stands for kind now: the Policy's level, a
// prompt already allowed this session read as allow.
func (g *Gate) Standing(a wire.Audience, k wire.Kind) wire.Level {
	l := g.policy.Get().Level(a, k)
	if l == wire.LevelPrompt && g.ApprovedFor(a, k) {
		return wire.LevelAllow
	}
	return l
}

// Level is the Policy's level alone, for what is held to it as it is used
// rather than asked about: a session's Allow does not raise it.
func (g *Gate) Level(a wire.Audience, k wire.Kind) wire.Level {
	return g.policy.Get().Level(a, k)
}

// ApprovedFor is whether the person at the computer allowed this audience
// kind for the session.
func (g *Gate) ApprovedFor(a wire.Audience, k wire.Kind) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.approved[a][k]
}

// A session is the time from the first channel opening to the last one
// closing, numbered from 1 by whoever counts the channels. The gate is told
// of each after the count has changed, so news of a session may arrive after
// news of a later one, and is then ignored: what the count said last is what
// holds.

// Opened is a channel open in session s. A session newer than the one the
// Allows were kept for forgets them.
func (g *Gate) Opened(s uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if s <= g.over || s < g.session {
		return
	}
	if s > g.session {
		g.session, g.approved = s, nil
	}
	g.open = true
}

// Closed is the last channel of session s closed: everything allowed for it
// is forgotten.
func (g *Gate) Closed(s uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.over = max(g.over, s)
	if s >= g.session {
		g.session, g.open, g.approved = s, false, nil
	}
}

// Keep keeps an Allow for the session, while any channel is open: one given
// as the last channel closed is not carried into the next session.
func (g *Gate) Keep(a wire.Audience, kinds ...wire.Kind) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.keep(a, kinds)
}

// KeepIn is Keep for session s alone: an Allow for a session already over
// is not carried into the next.
func (g *Gate) KeepIn(s uint64, a wire.Audience, kinds ...wire.Kind) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if s == g.session {
		g.keep(a, kinds)
	}
}

func (g *Gate) keep(a wire.Audience, kinds []wire.Kind) {
	if !g.open {
		return
	}
	if g.approved == nil {
		g.approved = map[wire.Audience]map[wire.Kind]bool{}
	}
	if g.approved[a] == nil {
		g.approved[a] = map[wire.Kind]bool{}
	}
	for _, k := range kinds {
		g.approved[a][k] = true
	}
}

// AnyApproved is whether anything stands allowed for the session, which the
// window says above its conversation, with Stop allowing beside it.
func (g *Gate) AnyApproved() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, kinds := range g.approved {
		for _, on := range kinds {
			if on {
				return true
			}
		}
	}
	return false
}

// StopAllowing takes back every Allow kept for the session, for people and
// agents, Connect included, and answers whether there was any.
func (g *Gate) StopAllowing() bool {
	was := g.AnyApproved()
	g.mu.Lock()
	g.approved = nil
	g.mu.Unlock()
	return was
}

// Offers is what the screen's one question offers this audience for kind,
// which is only what the Policy can grant. Asked to see the screen, it offers
// View, and View and Control where Control may be asked for too; asked for
// Control once the screen may be seen, View and Control alone.
func (g *Gate) Offers(a wire.Audience, k wire.Kind) []wire.Choice {
	offers := []wire.Choice{wire.ChoiceDeny}
	if k == wire.KindScreenView || g.Standing(a, wire.KindScreenView) != wire.LevelAllow {
		offers = append(offers, wire.ChoiceView)
	}
	if g.policy.Get().Level(a, wire.KindScreenControl) != wire.LevelOff {
		offers = append(offers, wire.ChoiceControl)
	}
	return offers
}

// Ask is the one way the person at the computer is asked anything. It waits
// for the turn, until deadline or gone; once it has it, a question covered
// meanwhile -- by the answer before it, or the Policy changing -- is not put
// and answers ChoiceCovered, and otherwise the question made then is put,
// waiting for the answer until deadline. An answer the question did not offer
// is no answer. It answers the turn's release, nil when the wait for the turn
// ran out: whoever asked lets the next question on when it is done with the
// answer.
func (g *Gate) Ask(c Caller, deadline time.Time, covered func() bool, made func() wire.Question) (wire.Choice, string, func()) {
	until := time.NewTimer(time.Until(deadline))
	defer until.Stop()
	select {
	case g.turn <- struct{}{}:
	case <-c.Gone:
		return wire.ChoiceNone, "", nil
	case <-until.C:
		return wire.ChoiceNone, "", nil
	}
	var once sync.Once
	release := func() { once.Do(func() { <-g.turn }) }
	if covered() {
		return wire.ChoiceCovered, "", release
	}
	q := made()
	said, by := g.ask.Ask(q, time.Until(deadline), c.Gone)
	if said != wire.ChoiceNobody && !q.Takes(said) {
		return wire.ChoiceNone, "", release
	}
	return said, by, release
}

// Check asks the person at the computer to allow kind for this caller's
// audience, unless it stands allowed already, and keeps an Allow for the
// session. It answers why not, or nil for allowed. waiting is called once a
// question is to be put, before it is, so whoever asked can say it waits.
//
// The screen is one question for both of its settings, offering only what
// the Policy can grant: View keeps watching, View and Control keeps both.
// Asked for Control and answered View, Control is declined and watching goes
// on.
func (g *Gate) Check(c Caller, k wire.Kind, waiting func()) error {
	switch g.Standing(c.Audience, k) {
	case wire.LevelOff:
		return wire.Forbidden(c.Audience, k, wire.LevelOff)
	case wire.LevelAllow:
		return nil
	}
	waiting()
	said, by, release := g.Ask(c, time.Now().Add(store.AskWait),
		func() bool { return g.Standing(c.Audience, k) != wire.LevelPrompt },
		func() wire.Question {
			q := wire.Question{Kind: k, Audience: c.Audience, Who: c.Who, Name: c.Name, Offers: wire.OffersAllow}
			if k == wire.KindScreenView || k == wire.KindScreenControl {
				q.Offers = g.Offers(c.Audience, k)
			}
			if k == wire.KindJumpServer {
				q.JumpDevice = c.JumpDevice
			}
			return q
		})
	if release != nil {
		release()
	}
	who, named := c.Log, what[k]
	switch said {
	case wire.ChoiceCovered:
		// Settled while it waited: allowed by the answer before it, or the
		// Policy changed under it.
		if g.Standing(c.Audience, k) == wire.LevelOff {
			return wire.Forbidden(c.Audience, k, wire.LevelOff)
		}
		return nil
	case wire.ChoiceAllow:
		audit.Line(by, named+" allowed: "+who)
		g.Keep(c.Audience, k)
		return nil
	case wire.ChoiceView:
		audit.Line(by, "Screen allowed: "+who)
		g.Keep(c.Audience, wire.KindScreenView)
		if k == wire.KindScreenControl {
			audit.Line(by, "Control declined: "+who)
			return wire.ErrDeclined
		}
		return nil
	case wire.ChoiceControl:
		audit.Line(by, "Screen and control allowed: "+who)
		g.Keep(c.Audience, wire.KindScreenView, wire.KindScreenControl)
		return nil
	case wire.ChoiceDeny:
		audit.Line(by, named+" declined: "+who)
		return wire.ErrDeclined
	case wire.ChoiceNobody:
		audit.System(named + " refused: " + who + " (nobody signed in)")
		return wire.NobodySignedIn("Approval")
	}
	// One gone while it waited is nobody's to answer, and says nothing.
	select {
	case <-c.Gone:
	default:
		audit.System(named + " unanswered: " + who)
	}
	return wire.ErrNoAnswer
}

// what is how each kind is named in the log.
var what = map[wire.Kind]string{
	wire.KindConnect:       "Connection",
	wire.KindCommands:      "Commands",
	wire.KindScreenView:    "Screen",
	wire.KindScreenControl: "Control",
	wire.KindFiles:         "Files",
	wire.KindJumpServer:    "Jump Device",
}

// JumpDevice is a level on a Jump Device's own Policy. There is nobody at a
// switch to ask, so what would ask is off.
func JumpDevice(r *wire.JumpDevice, a wire.Audience, k wire.Kind) wire.Level {
	if r.Policy.Level(a, k) == wire.LevelAllow {
		return wire.LevelAllow
	}
	return wire.LevelOff
}

// JumpDeviceKind is the setting a Jump Device's protocol is held to: a page or
// a remote desktop is the screen, driven; anything else is commands.
func JumpDeviceKind(protocol string) wire.Kind {
	if wire.OnScreen(protocol) {
		return wire.KindScreenControl
	}
	return wire.KindCommands
}
