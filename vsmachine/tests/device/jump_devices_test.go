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

// jumpDeviceFile is a Jump Device's config.json as it is on disk now.
func jumpDeviceFile(dir, id string) (wire.JumpDevice, error) {
	var held wire.JumpDevice
	raw, err := os.ReadFile(filepath.Join(dir, "jump-devices", id, "config.json"))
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

// Each Jump Device is kept in a folder of its own, with the Policy held for it,
// and that Policy is taken or kept by the Device's own Policy updates switch:
// with updates off it is kept, while where the Jump Device is still changes; Get
// Policy takes the one offered; one no longer carried goes, folder and all.
// What is held for each is said to the app server with the Device's own.
func TestJumpDevicePoliciesFollowPolicyUpdates(t *testing.T) {
	a := newAppServer(t)
	r := runDaemon(t, a, device.Installed)
	c := a.connection(t)
	a.next(t, "policy.state")
	dir := r.keys.Dir
	carry := func(address, hash string, connect wire.Level) {
		c.notify("jump_devices.set", wire.JumpDevicesSetParams{Devices: []wire.JumpDevice{{ID: "mch_sw", Name: "switch", Protocol: "ssh",
			Address: address, Port: 22, Hash: hash, Policy: wire.PolicyForDevice{PersonConnect: connect}}}})
	}
	holds := func(address, hash string) func() bool {
		return func() bool {
			held, err := jumpDeviceFile(dir, "mch_sw")
			return err == nil && held.Address == address && held.Hash == hash
		}
	}

	carry("10.0.0.5", "a1", wire.LevelAllow)
	var state wire.PolicyStateParams
	json.Unmarshal(a.next(t, "policy.state").Params, &state)
	if state.JumpDevices["mch_sw"] != "a1" {
		t.Fatalf("said %+v", state)
	}
	until(t, "the Jump Device was not kept", holds("10.0.0.5", "a1"))

	store.OpenPolicy(dir).Change(func(f *store.PolicyFile) { f.AcceptsUpdates = false })
	a.next(t, "policy.state")
	carry("10.0.0.6", "a2", wire.LevelOff)
	until(t, "a move was not taken, or a Policy was, with updates off", holds("10.0.0.6", "a1"))
	if held, _ := jumpDeviceFile(dir, "mch_sw"); held.Policy.PersonConnect != wire.LevelAllow {
		t.Fatalf("holds %+v", held.Policy)
	}

	store.OpenPolicy(dir).Change(func(f *store.PolicyFile) { f.GetPolicy = true })
	carry("10.0.0.6", "a2", wire.LevelOff)
	until(t, "Get Policy did not take the Jump Device's", holds("10.0.0.6", "a2"))

	c.notify("jump_devices.set", wire.JumpDevicesSetParams{Devices: []wire.JumpDevice{}})
	until(t, "the Jump Device's folder stayed", func() bool {
		_, err := os.Stat(filepath.Join(dir, "jump-devices", "mch_sw"))
		return os.IsNotExist(err)
	})
}
