package xvfb

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Image is the container image Xvfb runs from where it is not installed, built
// from the Containerfile beside this file on first use.
const Image = "localhost/viewscale-test-x11"

// Engine is podman, or docker where there is no podman, or "".
func Engine() string {
	for _, name := range []string{"podman", "docker"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// Build makes Image from the Containerfile beside this file, unless it is
// there already.
func Build(engine string) error {
	if exec.Command(engine, "image", "exists", Image).Run() == nil {
		return nil
	}
	if out, err := exec.Command(engine, "image", "inspect", Image).CombinedOutput(); err == nil && len(out) > 0 {
		return nil
	}
	_, self, _, _ := runtime.Caller(0)
	dir := filepath.Dir(self)
	out, err := exec.Command(engine, "build", "-q", "-t", Image, "-f", filepath.Join(dir, "Containerfile"), dir).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	return nil
}
