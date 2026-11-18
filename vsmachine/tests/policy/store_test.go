package policy_test

import (
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/policy"
)

// The daemon, the tray and the command line each hold policy.json open as a
// store of their own and write it. A change one made a moment ago is never
// undone by another's: each write reads the file again first.
func TestChangeNeverUndoesAnother(t *testing.T) {
	dir := t.TempDir()
	daemon, tray := policy.Open(dir), policy.Open(dir)
	daemon.Get()
	tray.Change(func(f *policy.File) { f.AcceptsUpdates = false })
	daemon.Change(func(f *policy.File) { f.Offered = "h2" })
	held := policy.Open(dir).Get()
	if held.AcceptsUpdates {
		t.Fatal("the daemon's write undid the tray's Updates off")
	}
	if held.Offered != "h2" {
		t.Fatalf("the daemon's own change was lost: offered %q", held.Offered)
	}
}
