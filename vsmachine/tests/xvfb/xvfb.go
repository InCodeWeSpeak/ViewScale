//go:build linux

// Package xvfb starts an X server of a test's own, so a test that types,
// clicks, sets the clipboard or paints the root window does it there and never
// on the desktop of whoever runs the tests.
package xvfb

import (
	"bufio"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Start runs Xvfb on a free display for the length of the test and points
// DISPLAY at it, with nothing left over from the desktop the test runs in:
// no Wayland, no XAUTHORITY. The test is skipped where Xvfb is not installed.
func Start(t *testing.T) {
	t.Helper()
	bin, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("no Xvfb: these tests run only against an X server of their own")
	}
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
		t.Setenv("DISPLAY", ":"+n)
	case <-time.After(10 * time.Second):
		t.Fatal("Xvfb did not start in 10s")
	}
	for _, name := range []string{"XAUTHORITY", "WAYLAND_DISPLAY", "XDG_SESSION_TYPE"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
}
