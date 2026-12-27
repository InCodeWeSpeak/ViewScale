package device_test

import (
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/device"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
)

// Every call on a channel says its audience, and one that says neither is
// refused in words.
func TestCallWithNoAudienceRefused(t *testing.T) {
	d, _ := askingDaemon(false, wire.PolicyForDevice{PersonConnect: wire.LevelAllow})
	c := &device.Channel{ChannelID: "c", OpenedAs: wire.AudiencePerson}
	sent := replyingChannel(t, d, c)
	for i, a := range []wire.Audience{"", "admin"} {
		m := callAs[struct{}](t, d, c, sent, a, int64(i+1), "channel.ping", struct{}{})
		if m.Error == nil || m.Error.Message != "audience must be person or agent." {
			t.Fatalf("audience %q answered %+v", a, m)
		}
	}
}

// One channel carries both audiences, each held to its own levels: a person's
// page asks for the Shell as a person and its agent as an agent, and the
// agent is let in at its first call as Connect says for agents.
func TestEachCallHeldToItsAudience(t *testing.T) {
	d, _ := askingDaemon(false, wire.PolicyForDevice{
		PersonConnect: wire.LevelAllow, AgentConnect: wire.LevelAllow,
		PersonCommands: wire.LevelAllow, AgentCommands: wire.LevelOff})
	c := &device.Channel{ChannelID: "c", OpenedAs: wire.AudiencePerson}
	sent := replyingChannel(t, d, c)
	if m := callAs[struct{}](t, d, c, sent, wire.AudienceAgent, 1, "terminal.read", struct{}{}); m.Error == nil || m.Error.Message != "Not allowed by Policy: agent_commands is disabled." {
		t.Fatalf("agent answered %+v", m)
	}
	if c.Side(wire.AudienceAgent) == nil {
		t.Fatal("agent not let in")
	}
	// An ask a page makes for its agent is answered as the app server's is.
	m := callAs[map[string]any](t, d, c, sent, wire.AudienceAgent, 2, "chat.list", struct{}{})
	if m.Error != nil || m.Result == nil {
		t.Fatalf("chat.list answered %+v", m)
	}
	if _, ok := (*m.Result)["messages"]; !ok {
		t.Fatalf("chat.list answered %+v", *m.Result)
	}
}

// An agent's first call on a person's channel waits for Connect where the
// Policy says to ask, asked as an agent, and is refused where it is off.
func TestAgentLetInAtItsFirstCall(t *testing.T) {
	d, ui := askingDaemon(false, wire.PolicyForDevice{PersonConnect: wire.LevelAllow, AgentConnect: wire.LevelPrompt})
	c := &device.Channel{ChannelID: "c", OpenedAs: wire.AudiencePerson}
	sent := replyingChannel(t, d, c)
	ui.said <- wire.ChoiceAllow
	m := callAs[wire.ChannelPongParams](t, d, c, sent, wire.AudienceAgent, 1, "channel.ping", struct{}{})
	if q := ui.next(t); !q.Connecting() || q.Audience != wire.AudienceAgent {
		t.Fatalf("asked %+v", q)
	}
	if m.Error != nil || m.Result == nil {
		t.Fatalf("answered %+v", m)
	}

	d, _ = askingDaemon(false, wire.PolicyForDevice{PersonConnect: wire.LevelAllow, AgentConnect: wire.LevelOff})
	c = &device.Channel{ChannelID: "c", OpenedAs: wire.AudiencePerson}
	sent = replyingChannel(t, d, c)
	if m := callAs[struct{}](t, d, c, sent, wire.AudienceAgent, 1, "channel.ping", struct{}{}); m.Error == nil || m.Error.Message != "Not allowed by Policy: agent_connect is disabled." {
		t.Fatalf("answered %+v", m)
	}
	if m := callAs[wire.ChannelPongParams](t, d, c, sent, wire.AudiencePerson, 2, "channel.ping", struct{}{}); m.Error != nil {
		t.Fatalf("person answered %+v", m)
	}
}
