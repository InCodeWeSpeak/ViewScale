package device_test

import (
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/device"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// applianceFile is an Appliance's config.json as it is on disk now.
func applianceFile(dir, id string) (wire.RoutedDevice, error) {
	var held wire.RoutedDevice
	raw, err := os.ReadFile(filepath.Join(dir, "appliances", id, "config.json"))
	if err == nil {
		err = json.Unmarshal(raw, &held)
	}
	return held, err
}

// until waits for ok, a few seconds at most.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal(what)
}

// Each Appliance is kept in a folder of its own, with the Policy held for it,
// and that Policy is taken or kept by the Device's own Policy updates switch:
// with updates off it is kept, while where the Appliance is still changes; Get
// Policy takes the one offered; one no longer carried goes, folder and all.
// What is held for each is said to the app server with the Device's own.
func TestAppliancePoliciesFollowPolicyUpdates(t *testing.T) {
	a := newAppServer(t)
	r := runDaemon(t, a, device.Installed)
	c := a.connection(t)
	a.next(t, "policy.state")
	dir := r.keys.Dir
	carry := func(address, hash string, connect wire.Level) {
		c.notify("routed.set", wire.RoutedSetParams{Devices: []wire.RoutedDevice{{ID: "mch_sw", Name: "switch", Protocol: "ssh",
			Address: address, Port: 22, Hash: hash, Policy: wire.PolicyForDevice{PersonConnect: connect}}}})
	}
	holds := func(address, hash string) func() bool {
		return func() bool {
			held, err := applianceFile(dir, "mch_sw")
			return err == nil && held.Address == address && held.Hash == hash
		}
	}

	carry("10.0.0.5", "a1", wire.LevelAllow)
	var state wire.PolicyStateParams
	json.Unmarshal(a.next(t, "policy.state").Params, &state)
	if state.Appliances["mch_sw"] != "a1" {
		t.Fatalf("said %+v", state)
	}
	until(t, "the Appliance was not kept", holds("10.0.0.5", "a1"))

	store.OpenPolicy(dir).Change(func(f *store.PolicyFile) { f.AcceptsUpdates = false })
	a.next(t, "policy.state")
	carry("10.0.0.6", "a2", wire.LevelOff)
	until(t, "a move was not taken, or a Policy was, with updates off", holds("10.0.0.6", "a1"))
	if held, _ := applianceFile(dir, "mch_sw"); held.Policy.PersonConnect != wire.LevelAllow {
		t.Fatalf("holds %+v", held.Policy)
	}

	store.OpenPolicy(dir).Change(func(f *store.PolicyFile) { f.GetPolicy = true })
	carry("10.0.0.6", "a2", wire.LevelOff)
	until(t, "Get Policy did not take the Appliance's", holds("10.0.0.6", "a2"))

	c.notify("routed.set", wire.RoutedSetParams{Devices: []wire.RoutedDevice{}})
	until(t, "the Appliance's folder stayed", func() bool {
		_, err := os.Stat(filepath.Join(dir, "appliances", "mch_sw"))
		return os.IsNotExist(err)
	})
}
