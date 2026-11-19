package common_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"strings"
	"testing"
)

func TestPayloadOf(t *testing.T) {
	agent := []string{"api", "mcp"}
	other := []string{"api", "members"}
	for _, c := range []struct {
		name  string
		parts []string
		body  string
		want  string // "" for no payload
		keep  bool
	}{
		{"no body", other, "", "", true},
		{"kept as sent", other, `{"name":"x","b":1}`, `{"name":"x","b":1}`, true},
		{"a secret withheld", other, `{"token":"abc","n":12345678901234567890}`, `{"n":12345678901234567890,"token":"withheld"}`, true},
		{"not JSON", other, "a=b", "a=b", true},
		{"cut", other, strings.Repeat("é", 2001), strings.Repeat("é", 2000), true},
		{"a tool call", agent, `{"method":"tools/call","params":{"name":"type","arguments":{"device":"m","text":"rm -rf /","Bad Name":1}}}`,
			`{"arguments":["device","text"],"tool":"type"}`, true},
		{"a tool named strangely", agent, `{"method":"tools/call","params":{"name":"<x>","arguments":[]}}`, `{"arguments":[],"tool":null}`, true},
		{"the handshake", agent, `{"method":"initialize"}`, "", false},
		{"not JSON to an agent", agent, "secret words", "", true},
	} {
		got, keep := common.PayloadOf(&common.Call{Parts: c.parts, Body: c.body})
		s := ""
		if got != nil {
			s = *got
		}
		if s != c.want || keep != c.keep {
			t.Errorf("%s: %q %v, want %q %v", c.name, s, keep, c.want, c.keep)
		}
	}
}

func TestDeviceIn(t *testing.T) {
	for path, want := range map[string]string{
		"/api/devices/mch_abc/connect": "mch_abc",
		"/api/devices/mch_abc":         "mch_abc",
		"/api/devices/other":           "",
		"/api/members":                 "",
	} {
		if got := common.DeviceIn(path); got != want {
			t.Errorf("%s: %q", path, got)
		}
	}
}
