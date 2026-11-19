package direct

import (
	"slices"
	"sync"
	"sync/atomic"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// ---- setting a direct path up ---- A client offers a direct path, and keeps
// offering after one drops. One is set up at a time on a channel: an offer
// arriving meanwhile waits, replacing any that already waits, and the setup it
// overtakes is closed rather than answered. The client's candidates are taken
// for the latest offer alone. A waiting offer, and the candidates held for it,
// count against the channel's allowance.

// Setups is one channel's offers and the path they came to. What it needs of
// the channel is lent to it.
type Setups struct {
	// Sealed is a channel with keys: only one goes direct, since the path
	// carries the same sealed frames. Ice is the ICE servers each offer is
	// answered with.
	Sealed bool
	Ice    []wire.ICEServer
	// Take and Give are the channel's incoming allowance.
	Take func(n int) bool
	Give func(n int)
	// Heard is a frame that arrived on the path, Switch the path opened, and
	// Dropped the path lost after it carried the channel.
	Heard   func(frame []byte)
	Switch  func(*Direct)
	Dropped func()
	// Say says the answer and this end's candidates to the client.
	Say func(method string, params any)
	// Safely runs work under the channel: a fault ends it, not the process.
	Safely func(work func())

	mu     sync.Mutex
	latest *Setup
	path   *Direct
	closed bool
	// waiting is an offer waiting to be set up, and Offering whether one is
	// being set up now.
	waiting  atomic.Pointer[Setup]
	Offering atomic.Bool
}

// Setup is one offer of a direct path, and the client's candidates for it:
// held while the offer waits to be answered, and handed to its path once it
// has been.
type Setup struct {
	id  int64
	sdp string

	mu     sync.Mutex
	held   []string
	taken  int
	direct *Direct
	over   bool
}

// ID is the setup's number, as the client gave it.
func (s *Setup) ID() int64 { return s.id }

// Held is the client's candidates held for the setup, waiting for its path.
func (s *Setup) Held() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.held)
}

// Path is the setup's direct path, once it has been answered.
func (s *Setup) Path() *Direct {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.direct
}

// add is one of the client's candidates for this setup. It answers the path
// to add it to, once there is one; until then it is held, and held says so.
// Past MaxCandidates, or once the setup is over, it is dropped.
func (s *Setup) add(candidate string) (to *Direct, held bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.over || s.taken >= MaxCandidates {
		return nil, false
	}
	s.taken++
	if s.direct != nil {
		return s.direct, false
	}
	s.held = append(s.held, candidate)
	return nil, true
}

// answered gives the setup its path, and answers what was held for it.
func (s *Setup) answered(direct *Direct) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.held
	s.held, s.direct = nil, direct
	return held
}

// end is the setup closed unanswered, or overtaken while it waited: nothing
// more is held for it, and it answers what was.
func (s *Setup) end() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.held
	s.held, s.over = nil, true
	return held
}

// Path is the direct path to the client, nil for none.
func (p *Setups) Path() *Direct {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.path
}

// Offered is the latest offer the client made, waiting or not, which its
// candidates are taken for; nil for none.
func (p *Setups) Offered() *Setup {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.latest
}

// Close is the channel closed: its path closes, and none is taken after.
func (p *Setups) Close() {
	p.mu.Lock()
	path := p.path
	p.closed = true
	p.mu.Unlock()
	path.Close()
}

// Offer takes a client's offer of a direct path.
func (p *Setups) Offer(o wire.DirectParams) {
	if !p.Take(len(o.SDP)) {
		return
	}
	s := &Setup{id: o.Setup, sdp: o.SDP}
	p.mu.Lock()
	p.latest = s
	p.mu.Unlock()
	if old := p.waiting.Swap(s); old != nil {
		p.Give(len(old.sdp))
		p.giveBack(old.end())
	}
	if p.Offering.CompareAndSwap(false, true) {
		go p.Safely(p.Offers)
	}
}

// Candidate is one of the client's candidates, sent as it found it after its
// offer. One for any setup but the latest offered is dropped.
func (p *Setups) Candidate(c wire.CandidateParams) {
	s := p.Offered()
	if s == nil || s.id != c.Setup || !p.Take(len(c.Candidate)) {
		return
	}
	to, held := s.add(c.Candidate)
	if !held {
		p.Give(len(c.Candidate))
	}
	to.Candidate(c.Candidate)
}

// giveBack is candidates no longer held, given back to the allowance.
func (p *Setups) giveBack(held []string) {
	for _, candidate := range held {
		p.Give(len(candidate))
	}
}

// Offers sets up the waiting offers, one after another, until none waits.
func (p *Setups) Offers() {
	for {
		s := p.waiting.Swap(nil)
		if s == nil {
			p.Offering.Store(false)
			// One may have arrived between the two.
			if p.waiting.Load() == nil || !p.Offering.CompareAndSwap(false, true) {
				return
			}
			continue
		}
		p.offer(s)
		p.Give(len(s.sdp))
	}
}

// offer answers one setup, and hands its path the candidates the client sent
// while it waited; a setup not answered drops them.
func (p *Setups) offer(s *Setup) {
	path := p.answer(s)
	if path == nil {
		p.giveBack(s.end())
		return
	}
	held := s.answered(path)
	for _, candidate := range held {
		path.Candidate(candidate)
	}
	p.giveBack(held)
}

// answer answers a client's offer, and answers the path, or nil when it was
// not answered. The answer goes at once, and this end's candidates follow it
// as they are found. Once the data channel opens, the word that this end has
// switched goes on the app server path after everything sent before it, and
// then frames go direct. A new path replaces the old.
func (p *Setups) answer(s *Setup) *Direct {
	if !p.Sealed || s.sdp == "" {
		return nil
	}
	var path *Direct
	path, answer, err := AnswerDirect(s.sdp, p.Ice,
		func(frame []byte) { p.Safely(func() { p.Heard(frame) }) },
		func() { go p.Safely(func() { p.Switch(path) }) },
		func() { p.Safely(p.Dropped) })
	if err != nil {
		return nil
	}
	// A newer offer arrived while this one was set up: this one is closed, and
	// that one answered instead.
	if p.waiting.Load() != nil {
		path.Close()
		return nil
	}
	p.mu.Lock()
	old, live := p.path, !p.closed
	if live {
		p.path = path
	}
	p.mu.Unlock()
	old.Close()
	if !live {
		path.Close()
		return nil
	}
	p.Say("p2p.answer", wire.DirectParams{Setup: s.id, SDP: answer})
	path.Trickle(func(candidate string) {
		p.Say("p2p.candidate", wire.CandidateParams{Setup: s.id, Candidate: candidate})
	})
	return path
}
