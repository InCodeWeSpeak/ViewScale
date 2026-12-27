package store_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/store"
)

// Every path asks one question of the Policy and gets one level back: no
// Policy, an agent's files and a value with no name are off, and Screen
// Control is never read above Screen View.
func TestLevel(t *testing.T) {
	f := store.DefaultPolicyFile()
	if got := f.Level(wire.AudiencePerson, wire.KindConnect); got != wire.LevelOff {
		t.Errorf("no Policy: %q", got)
	}
	f.Policy = &wire.PolicyForDevice{
		PersonConnect: wire.LevelAllow, AgentConnect: wire.LevelPrompt,
		PersonScreenView: wire.LevelPrompt, PersonScreenControl: wire.LevelAllow,
		AgentScreenView: wire.LevelAllow, AgentScreenControl: wire.LevelPrompt,
		PersonFiles: wire.LevelAllow, AgentFiles: wire.LevelPrompt,
		PersonCommands: "credentials",
		JumpServer:     wire.LevelPrompt,
	}
	cases := []struct {
		who  wire.Audience
		kind wire.Kind
		want wire.Level
	}{
		{wire.AudiencePerson, wire.KindConnect, wire.LevelAllow},
		{wire.AudienceAgent, wire.KindConnect, wire.LevelPrompt},
		{wire.AudiencePerson, wire.KindScreenView, wire.LevelPrompt},
		{wire.AudiencePerson, wire.KindScreenControl, wire.LevelPrompt},
		{wire.AudienceAgent, wire.KindScreenControl, wire.LevelPrompt},
		{wire.AudiencePerson, wire.KindFiles, wire.LevelAllow},
		{wire.AudienceAgent, wire.KindFiles, wire.LevelPrompt},
		{wire.AudiencePerson, wire.KindCommands, wire.LevelOff},
		{wire.AudienceAgent, wire.KindElevate, wire.LevelOff},
		// Jump Server is Off or Allow: a Prompt reads as Off.
		{wire.AudiencePerson, wire.KindJumpServer, wire.LevelOff},
		{wire.AudienceAgent, wire.KindJumpServer, wire.LevelOff},
	}
	for _, c := range cases {
		if got := f.Level(c.who, c.kind); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.who, c.kind, got, c.want)
		}
	}
}
