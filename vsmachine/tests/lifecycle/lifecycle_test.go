package lifecycle_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lifecycle"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
)

// steps is everything an ending did, in order, to the Device, the service
// manager, the children and the key.
type steps struct {
	keys      host.Store
	did       []string
	connected bool
}

func (s *steps) note(what string) {
	if s.keys.Dir != "" && !s.keys.Installed() && !slices.Contains(s.did, "key gone") {
		s.did = append(s.did, "key gone")
	}
	s.did = append(s.did, what)
}

func (s *steps) CloseChannels(why error) { s.note("close: " + string(wire.CodeOf(why))) }
func (s *steps) SayEnding(reason string) bool {
	if !s.connected {
		return false
	}
	s.note("say: " + reason)
	return true
}
func (s *steps) Drop()                                    { s.note("drop") }
func (s *steps) Stop()                                    { s.note("children stop") }
func (s *steps) Uninstall() error                         { s.note("uninstall"); return nil }
func (s *steps) UninstallSelf()                           { s.note("uninstall self") }
func (s *steps) KeepService() error                       { return nil }
func (s *steps) UpdateTo(string, string, string) bool       { return false }
func (s *steps) Restart() int                             { s.note("restart"); return 1 }
func (s *steps) Elevate(_, _, _, _ string) error          { return nil }
func (s *steps) Elevated(_, _ string) error               { return nil }

// ending runs one Reason on a Device holding its key, and answers what it did
// and the code it ended with.
func ending(t *testing.T, r lifecycle.Reason, kind role.Kind, session, installed bool) ([]string, int) {
	t.Helper()
	dir := t.TempDir()
	keys := host.Store{Dir: dir}
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &steps{keys: keys, connected: true}
	l := lifecycle.New(lifecycle.Config{Device: s, Keys: keys, Services: s, Children: s,
		Role: role.Role{Kind: kind}, Session: session, Installed: installed})
	if !l.End(r) {
		t.Fatal("the first ending did not run")
	}
	if l.End(lifecycle.Stopped) {
		t.Fatal("a second ending ran")
	}
	<-l.Ended()
	if l.Reason() != r {
		t.Fatalf("ended %v, not %v", l.Reason(), r)
	}
	s.note("end")
	return s.did, l.Code()
}

// Each way a Device ends does its steps, in its order, once.
func TestEachEndingInItsOrder(t *testing.T) {
	cases := []struct {
		name               string
		reason             lifecycle.Reason
		kind               role.Kind
		session, installed bool
		want               []string
		code               int
	}{
		// An install stopped by its service manager says nothing and keeps its key.
		{"install stopped", lifecycle.Stopped, role.Service, false, true,
			[]string{"drop", "end"}, 0},
		// A session stopped says its window closed, which archives it.
		{"session closed", lifecycle.Stopped, role.Session, true, false,
			[]string{"say: window-closed", "key gone", "drop", "end"}, 0},
		{"uninstalled", lifecycle.Uninstalled, role.CLI, false, true,
			[]string{"say: uninstalled", "key gone", "drop", "end"}, 0},
		// Archived, the service's key goes before the service, after its copies.
		{"service archived", lifecycle.Archived, role.Service, false, true,
			[]string{"close: removed", "key gone", "children stop", "uninstall self", "drop", "end"}, 0},
		{"install run by hand archived", lifecycle.Archived, role.CLI, false, true,
			[]string{"close: removed", "key gone", "uninstall", "drop", "end"}, 0},
		{"session archived", lifecycle.Archived, role.Session, true, false,
			[]string{"close: removed", "key gone", "drop", "end"}, 0},
		// Handed to the service, a session says nothing: the service is the same
		// Device, and a session ending would archive it.
		{"session handed off", lifecycle.HandedOff, role.Session, true, false,
			[]string{"key gone", "drop", "end"}, 0},
		{"elevated session ended", lifecycle.SessionEnded, role.Service, false, true,
			[]string{"close: session_ended", "say: window-closed", "key gone", "children stop", "uninstall self", "drop", "end"}, 0},
		{"updated", lifecycle.Updating, role.Service, false, true,
			[]string{"restart", "drop", "end"}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			did, code := ending(t, c.reason, c.kind, c.session, c.installed)
			if !slices.Equal(did, c.want) {
				t.Fatalf("did\n  %s\nwanted\n  %s", strings.Join(did, ", "), strings.Join(c.want, ", "))
			}
			if code != c.code {
				t.Fatalf("ended %d, wanted %d", code, c.code)
			}
		})
	}
}
