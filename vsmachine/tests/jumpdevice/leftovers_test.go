package jumpdevice_test

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/jumpdevice"
)

// A browser an earlier build left running holds its Jump Device's profile, and
// every browser started on it after hands its page over and exits. Before a
// launch, whatever still names the profile is ended.
func TestLeftoverHoldingTheProfileIsEnded(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "mch_leftover", "browser")
	var left *exec.Cmd
	if runtime.GOOS == "windows" {
		left = exec.Command("powershell", "-NoProfile", "-Command", "Start-Sleep 60 # --user-data-dir="+profile)
	} else {
		left = exec.Command("sh", "-c", "sleep 60", "--user-data-dir="+profile)
	}
	if err := left.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		left.Wait()
		close(ended)
	}()
	t.Cleanup(func() { left.Process.Kill() })
	jumpdevice.EndLeftovers(profile)
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the process holding the profile is still running")
	}
}
