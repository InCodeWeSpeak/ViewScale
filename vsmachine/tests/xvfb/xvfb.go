//go:build linux

// Package xvfb starts an X server of a test's own, so a test that types,
// clicks, sets the clipboard or paints the root window does it there and never
// on the desktop of whoever runs the tests.
package xvfb

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Image is the container image Xvfb runs from where it is not installed, built
// from the Containerfile beside this file on first use.
const Image = "localhost/viewscale-test-x11"

// container is the running container's name while a test holds one, for
// Command; "" when Xvfb runs here.
var container string

// Start runs Xvfb on a free display for the length of the test and points
// DISPLAY at it, with nothing left over from the desktop the test runs in:
// no Wayland, no XAUTHORITY. Where Xvfb is not installed it runs in a
// container, with no network, its socket in a folder of the test's own that
// DISPLAY names by path. The test is skipped where neither is possible.
func Start(t *testing.T) {
	t.Helper()
	display := ""
	if bin, err := exec.LookPath("Xvfb"); err == nil {
		display = local(t, bin)
	} else {
		display = contained(t)
	}
	// Set before anything else is cleared, so DISPLAY never names the desktop
	// the test runs in, not even for a moment.
	t.Setenv("DISPLAY", display)
	for _, name := range []string{"XAUTHORITY", "WAYLAND_DISPLAY", "XDG_SESSION_TYPE"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
}

// local runs the Xvfb installed here and answers its display.
func local(t *testing.T, bin string) string {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	// -displayfd has Xvfb choose a free display and write its number to fd 3.
	cmd := exec.Command(bin, "-displayfd", "3", "-nolisten", "tcp", "-screen", "0", "1280x800x24")
	cmd.ExtraFiles = []*os.File{write}
	if err := cmd.Start(); err != nil {
		write.Close()
		t.Fatalf("starting Xvfb: %v", err)
	}
	write.Close()
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	number := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(read).ReadString('\n')
		number <- strings.TrimSpace(line)
	}()
	select {
	case n := <-number:
		if n == "" {
			t.Fatal("Xvfb named no display")
		}
		container = ""
		return ":" + n
	case <-time.After(10 * time.Second):
		t.Fatal("Xvfb did not start in 10s")
	}
	return ""
}

// contained runs Xvfb in a container and answers DISPLAY as a socket path:
// "<folder>/x:99" is dialed as the file of that name, a link to the socket.
func contained(t *testing.T) string {
	t.Helper()
	engine := Engine()
	if engine == "" {
		t.Skip("no Xvfb, and no podman or docker to run it in: these tests run only against an X server of their own")
	}
	if err := Build(engine); err != nil {
		t.Skipf("no Xvfb, and its image did not build: %v", err)
	}
	dir, err := os.MkdirTemp("", "xvfb-")
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o700)
	name := fmt.Sprintf("viewscale-xvfb-%d-%d", os.Getpid(), time.Now().UnixNano())
	const n = "99"
	out, err := exec.Command(engine, "run", "-d", "--rm", "--name", name, "--network", "none",
		"-v", dir+":/tmp/.X11-unix", Image,
		"Xvfb", ":"+n, "-nolisten", "tcp", "-ac", "-screen", "0", "1280x800x24").CombinedOutput()
	if err != nil {
		os.RemoveAll(dir)
		t.Fatalf("starting Xvfb in a container: %v: %s", err, out)
	}
	t.Cleanup(func() {
		exec.Command(engine, "rm", "-f", name).Run()
		container = ""
		os.RemoveAll(dir)
	})
	socket := filepath.Join(dir, "X"+n)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			logs, _ := exec.Command(engine, "logs", name).CombinedOutput()
			t.Fatalf("Xvfb in its container made no socket in 20s: %s", logs)
		}
	}
	if err := os.Symlink("X"+n, filepath.Join(dir, "x:"+n)); err != nil {
		t.Fatal(err)
	}
	container = engine + " " + name
	return filepath.Join(dir, "x") + ":" + n
}

// Command is an X client run against the test's X server: here, where Xvfb is
// installed, and in its container otherwise, where every client the tests use
// is installed and DISPLAY needs no reading.
func Command(name string, args ...string) *exec.Cmd {
	if container == "" {
		return exec.Command(name, args...)
	}
	engine, ctr, _ := strings.Cut(container, " ")
	return exec.Command(engine, append([]string{"exec", "-e", "DISPLAY=:99", ctr, name}, args...)...)
}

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
