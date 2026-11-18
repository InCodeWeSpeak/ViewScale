package host_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// An ID is kept to what a folder and a service name both take.
func TestCleanInstance(t *testing.T) {
	for in, want := range map[string]string{"mch_ab12": "mch_ab12", "lab-vm-02": "lab-vm-02", `..\evil`: "evil", "a b/c": "abc"} {
		if got := host.CleanInstance(in); got != want {
			t.Errorf("cleanInstance(%q) = %q, want %q", in, got, want)
		}
	}
}

// Every Device with credentials under the root, or a service of its own, is
// installed, once; a folder without credentials is not.
func TestInstalledDevices(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the root here is read from the environment on Windows only")
	}
	system := t.TempDir()
	defer func(was func() []string) { host.InstalledServices = was }(host.InstalledServices)
	host.InstalledServices = func() []string { return []string{"mch_three", "mch_one"} }
	t.Setenv("ProgramData", system)
	for _, id := range []string{"mch_one", "mch_two"} {
		dir := filepath.Join(system, "ViewScale", id)
		os.MkdirAll(dir, 0o700)
		os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(`{"name":"One"}`), 0o600)
	}
	os.MkdirAll(filepath.Join(system, "ViewScale", "desktop"), 0o700)

	got := host.InstalledDevices()
	if !slices.Equal(got, []string{"mch_one", "mch_three", "mch_two"}) {
		t.Fatalf("installedDevices() = %v", got)
	}
	defer host.SetInstance("")
	host.SetInstance("mch_one")
	if host.SystemDir() != filepath.Join(system, "ViewScale", "mch_one") {
		t.Fatalf("systemDir %q", host.SystemDir())
	}
}
