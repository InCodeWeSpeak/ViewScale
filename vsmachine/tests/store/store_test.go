package store_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
)

// installed is a Device's folder as install leaves it: its config.json, with
// who it is in it.
func installed(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"device_id":"dev_a","device_private_key":"a2V5"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The daemon, the tray and the command line each hold config.json open as a
// store of their own and write it. A change one made a moment ago is never
// undone by another's: each write reads the file again first.
func TestChangeNeverUndoesAnother(t *testing.T) {
	dir := installed(t)
	daemon, tray := store.OpenPolicy(dir), store.OpenPolicy(dir)
	daemon.Get()
	tray.Change(func(f *store.PolicyFile) { f.AcceptsUpdates = false })
	daemon.Change(func(f *store.PolicyFile) { f.Offered = "h2" })
	held := store.OpenPolicy(dir).Get()
	if held.AcceptsUpdates {
		t.Fatal("the daemon's write undid the tray's Updates off")
	}
	if held.Offered != "h2" {
		t.Fatalf("the daemon's own change was lost: offered %q", held.Offered)
	}
}

// The Policy is written into the Device's config.json beside who the Device
// is, which it leaves as it is; and never into a folder with no config.json,
// as a Device being uninstalled is.
func TestPolicySharesConfigWithTheKey(t *testing.T) {
	dir := installed(t)
	policies := store.OpenPolicy(dir)
	policies.Change(func(f *store.PolicyFile) { f.Hash, f.GetPolicy = "h1", true })
	policies.Change(func(f *store.PolicyFile) { f.GetPolicy = false })
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var held map[string]any
	json.Unmarshal(raw, &held)
	if held["device_id"] != "dev_a" || held["device_private_key"] != "a2V5" || held["hash"] != "h1" {
		t.Fatalf("config.json holds %s", raw)
	}
	if _, ok := held["get_policy"]; ok {
		t.Fatalf("get_policy off is still written: %s", raw)
	}

	empty := t.TempDir()
	store.OpenPolicy(empty).Change(func(f *store.PolicyFile) { f.Hash = "h1" })
	if _, err := os.Stat(filepath.Join(empty, "config.json")); !os.IsNotExist(err) {
		t.Fatalf("a folder with no config.json was written: %v", err)
	}
}
