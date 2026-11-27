package jumpdevice_test

import (
	"os"
	"path/filepath"
	"testing"
)

// What a Web Jump Device's browser signed in with lasts only as long as this
// Device runs: started again, its profile is gone, as an SSH login is.
func TestARestartSignsTheBrowserOut(t *testing.T) {
	dir := t.TempDir()
	r := carrying(dir, "mch_web")
	profile := r.Browser("mch_web")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	cookies := filepath.Join(profile, "Cookies")
	if err := os.WriteFile(cookies, []byte("signed in"), 0o600); err != nil {
		t.Fatal(err)
	}
	again := carrying(dir, "mch_web")
	if _, err := os.Stat(cookies); !os.IsNotExist(err) {
		t.Fatalf("the profile outlived a restart: %v", err)
	}
	if _, err := again.For("mch_web"); err != nil {
		t.Fatalf("the Jump Device went with it: %v", err)
	}
}
