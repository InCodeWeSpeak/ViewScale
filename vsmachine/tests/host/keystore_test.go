package host_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/policy"
)

// Who the Device is and the Policy it holds share its config.json, each
// written without undoing the other. Forget takes config.json and every
// Appliance's folder, and leaves the log.
func TestConfigHoldsTheDeviceAndForgetLeavesTheLog(t *testing.T) {
	keys := host.Store{Dir: t.TempDir()}
	key := []byte("0123456789abcdef0123456789abcdef")
	if err := keys.Save(host.Config{DeviceID: "dev_a", AppServer: "https://app", ServerPublicKey: "cHVi"}, key); err != nil {
		t.Fatal(err)
	}
	policy.Open(keys.Dir).Change(func(f *policy.File) { f.Hash = "h1" })
	// Saved again, as when the server's public key is learned: the Policy stays.
	if err := keys.Save(host.Config{DeviceID: "dev_a", AppServer: "https://app", ServerPublicKey: "cHVi"}, key); err != nil {
		t.Fatal(err)
	}
	held, got, err := keys.Load()
	if err != nil || held.DeviceID != "dev_a" || held.ServerPublicKey != "cHVi" || string(got) != string(key) {
		t.Fatalf("loaded %+v %q %v", held, got, err)
	}
	raw, _ := os.ReadFile(keys.Path("config.json"))
	var fields map[string]any
	json.Unmarshal(raw, &fields)
	for _, name := range []string{"device_id", "app_server", "device_private_key", "server_public_key", "hash", "accepts_updates"} {
		if _, ok := fields[name]; !ok {
			t.Errorf("config.json has no %s: %s", name, raw)
		}
	}
	if policy.Open(keys.Dir).Get().Hash != "h1" {
		t.Fatal("saving the Device undid its Policy")
	}

	os.MkdirAll(filepath.Join(keys.Dir, "appliances", "mch_a", "profile"), 0o700)
	os.WriteFile(keys.Path("audit.log"), []byte("Started.\n"), 0o600)
	if err := keys.Forget(); err != nil {
		t.Fatal(err)
	}
	if keys.Installed() {
		t.Error("config.json stayed")
	}
	if _, err := os.Stat(keys.Path("appliances")); !os.IsNotExist(err) {
		t.Error("the appliances folder stayed")
	}
	if _, err := os.Stat(keys.Path("audit.log")); err != nil {
		t.Error("the log went")
	}
}
