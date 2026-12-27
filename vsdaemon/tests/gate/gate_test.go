package gate_test

import (
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/gate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/store"
)

// person is somebody at the computer who answers each question with the next
// answer they are given, and counts the questions.
type person struct {
	answers chan wire.Choice
	asked   chan wire.Question
}

func (p *person) Ask(q wire.Question, wait time.Duration, gone <-chan struct{}) (wire.Choice, string) {
	p.asked <- q
	select {
	case said := <-p.answers:
		return said, "tester"
	case <-time.After(wait):
	case <-gone:
	}
	return wire.ChoiceNone, ""
}

func gateWith(t *testing.T, held wire.PolicyForDevice) (*gate.Gate, *person) {
	t.Helper()
	policies := store.OpenPolicy("")
	policies.Change(func(f *store.PolicyFile) { f.Policy = &held })
	p := &person{answers: make(chan wire.Choice, 8), asked: make(chan wire.Question, 8)}
	return gate.New(policies, p), p
}

var maya = gate.Caller{Audience: wire.AudiencePerson, Who: "Maya Lin <maya@example.com>", Name: "Maya Lin", Log: "maya@example.com"}

// Off refuses, allow lets through, and neither asks anybody.
func TestCheckOffAndAllowAskNobody(t *testing.T) {
	g, p := gateWith(t, wire.PolicyForDevice{PersonFiles: wire.LevelOff, PersonCommands: wire.LevelAllow})
	if why := g.Check(maya, wire.KindFiles, func() {}); wire.CodeOf(why) != wire.CodeNotAllowed || why.Error() != "Not allowed by Policy: person_files is disabled." {
		t.Fatalf("off: %q", why)
	}
	if why := g.Check(maya, wire.KindCommands, func() {}); why != nil {
		t.Fatalf("allow: %q", why)
	}
	if len(p.asked) != 0 {
		t.Fatal("somebody was asked")
	}
}

// Prompt asks once; the Allow is kept for the session, for that audience
// alone, until the last channel closes.
func TestAllowKeptForTheSession(t *testing.T) {
	g, p := gateWith(t, wire.PolicyForDevice{PersonCommands: wire.LevelPrompt, AgentCommands: wire.LevelPrompt})
	g.Opened(1)
	p.answers <- wire.ChoiceAllow
	if why := g.Check(maya, wire.KindCommands, func() {}); why != nil {
		t.Fatalf("allowed: %q", why)
	}
	<-p.asked
	if why := g.Check(maya, wire.KindCommands, func() {}); why != nil || len(p.asked) != 0 {
		t.Fatalf("asked again, or refused %q", why)
	}
	if g.Standing(wire.AudienceAgent, wire.KindCommands) != wire.LevelPrompt {
		t.Fatal("a person's Allow covered an agent")
	}
	g.Closed(1)
	if g.Standing(wire.AudiencePerson, wire.KindCommands) != wire.LevelPrompt {
		t.Fatal("the Allow outlived the session")
	}
}

// An Allow given as the last channel closed is not carried into the next
// session.
func TestNoAllowKeptWithNothingOpen(t *testing.T) {
	g, _ := gateWith(t, wire.PolicyForDevice{PersonFiles: wire.LevelPrompt})
	g.Keep(wire.AudiencePerson, wire.KindFiles)
	if g.AnyApproved() {
		t.Fatal("an Allow was kept with no channel open")
	}
}

// The gate is told of a session after the count of channels changed, so
// news of one may arrive after news of a later one: the later holds. A new
// session forgets what the one before allowed, news of the one before
// arriving late undoes nothing, and an Allow for a session over is not kept.
func TestSessionNewsOutOfOrder(t *testing.T) {
	g, _ := gateWith(t, wire.PolicyForDevice{PersonFiles: wire.LevelPrompt})
	g.Opened(1)
	g.Keep(wire.AudiencePerson, wire.KindFiles)
	g.Opened(2)
	if g.AnyApproved() {
		t.Fatal("an Allow outlived its session")
	}
	g.Keep(wire.AudiencePerson, wire.KindFiles)
	g.Closed(1)
	g.KeepIn(1, wire.AudiencePerson, wire.KindCommands)
	if !g.ApprovedFor(wire.AudiencePerson, wire.KindFiles) || g.ApprovedFor(wire.AudiencePerson, wire.KindCommands) {
		t.Fatal("late news of a session over changed the next")
	}
	g.Closed(2)
	g.Opened(2)
	g.Keep(wire.AudiencePerson, wire.KindFiles)
	if g.AnyApproved() {
		t.Fatal("an Allow was kept for a session over")
	}
}

// One turn at asking: a question held -- a connection let in waits to take
// its place -- holds the next behind it, and a question the one before it
// settled is never put.
func TestOneTurnAndCoveredQuestions(t *testing.T) {
	g, p := gateWith(t, wire.PolicyForDevice{PersonConnect: wire.LevelPrompt})
	g.Opened(1)
	deadline := time.Now().Add(5 * time.Second)
	covered := func() bool { return g.Standing(maya.Audience, wire.KindConnect) != wire.LevelPrompt }
	made := func() wire.Question {
		return wire.Question{Kind: wire.KindConnect, Audience: maya.Audience, Offers: wire.OffersAllow}
	}
	p.answers <- wire.ChoiceAllow
	said, _, release := g.Ask(maya, deadline, covered, made)
	if said != wire.ChoiceAllow || release == nil {
		t.Fatalf("first: %q", said)
	}
	<-p.asked
	second := make(chan wire.Choice, 1)
	go func() {
		said, _, release := g.Ask(maya, deadline, covered, made)
		if release != nil {
			release()
		}
		second <- said
	}()
	select {
	case said := <-second:
		t.Fatalf("asked behind a held turn: %q", said)
	case <-time.After(200 * time.Millisecond):
	}
	g.Keep(maya.Audience, wire.KindConnect)
	release()
	if said := <-second; said != wire.ChoiceCovered {
		t.Fatalf("the second was %q, not covered by the first", said)
	}
	if len(p.asked) != 0 {
		t.Fatal("the covered question was put")
	}
}

// An answer the question did not offer is no answer; nobody signed in is
// said as itself.
func TestOnlyOfferedAnswersCount(t *testing.T) {
	g, p := gateWith(t, wire.PolicyForDevice{PersonFiles: wire.LevelPrompt})
	g.Opened(1)
	p.answers <- wire.ChoiceControl
	if why := g.Check(maya, wire.KindFiles, func() {}); why != wire.ErrNoAnswer {
		t.Fatalf("an answer not offered: %q", why)
	}
	p.answers <- wire.ChoiceNobody
	if why := g.Check(maya, wire.KindFiles, func() {}); !errors.Is(why, wire.ErrNobodySignedIn) {
		t.Fatalf("nobody signed in: %q", why)
	}
}

// A Web page and an RDP desktop are the screen, driven, on the Jump Device's
// own Policy; an SSH login is commands.
func TestJumpDeviceKind(t *testing.T) {
	for protocol, want := range map[string]wire.Kind{"http": wire.KindScreenControl, "https": wire.KindScreenControl, "rdp": wire.KindScreenControl, "ssh": wire.KindCommands} {
		if got := gate.JumpDeviceKind(protocol); got != want {
			t.Errorf("JumpDeviceKind(%q) = %v; want %v", protocol, got, want)
		}
		if got := wire.OnScreen(protocol); got != (want == wire.KindScreenControl) {
			t.Errorf("OnScreen(%q) = %v", protocol, got)
		}
	}
	rdp := &wire.JumpDevice{Protocol: "rdp", Policy: wire.PolicyForDevice{PersonCommands: wire.LevelAllow, PersonScreenView: wire.LevelAllow}}
	if got := gate.JumpDevice(rdp, wire.AudiencePerson, gate.JumpDeviceKind("rdp")); got != wire.LevelOff {
		t.Errorf("RDP Jump Device with Screen Control off is %v", got)
	}
}
