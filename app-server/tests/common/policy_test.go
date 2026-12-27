package common_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"testing"
)

// What a Policy hashes to: a change here means every Device holding
// one reads as out of date until it is offered again.
func TestHashIsPinned(t *testing.T) {
	row := &common.Row{
		Cols: []string{"id", "name", "person_connect", "agent_connect", "person_commands", "agent_commands", "person_screen_view",
			"agent_screen_view", "person_screen_control", "agent_screen_control", "person_files", "agent_files", "person_elevate", "agent_elevate"},
		Vals: []any{"pol_abc", "Default Policy", "allow", "prompt", "prompt", "disabled", "allow", "prompt", "prompt", "disabled", "prompt", "disabled", "prompt", "disabled"},
	}
	p := common.PolicyOf(row)
	if got := common.PolicyHash(p); got != "MJfcCqvtr7ERTQ0-Uf5tLfj3xwTfV36sBat5f0NL9CE" {
		t.Errorf("rules alone: %s", got)
	}
}

func TestUnknownLevelIsOff(t *testing.T) {
	p := common.PolicyOf(&common.Row{Cols: []string{"id", "agent_elevate"}, Vals: []any{"pol_1", "always"}})
	if p.Levels["agent_elevate"] != "disabled" || p.Levels["person_connect"] != "disabled" {
		t.Fatalf("%v", p.Levels)
	}
}
