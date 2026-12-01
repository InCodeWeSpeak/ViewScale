package terminal_test

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/jumpdevice"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// A run's output is what the command printed, with neither marker line nor
// the command as the shell echoed it, and its exit code.
func TestRunWrapsAndReads(t *testing.T) {
	cases := []struct {
		cmd  string
		out  string
		code int
	}{
		{"echo one; echo two", "one\ntwo", 0},
		{"printf partial; (exit 3)", "partial", 3},
		{"true", "", 0},
		{"sleep 0 &", "", 0},
	}
	for _, c := range cases {
		wrapped := terminal.Wrap(c.cmd, "a1b2c3d4", false)
		raw, err := exec.Command("sh", "-c", wrapped).Output()
		if err != nil {
			t.Fatalf("%q: %v", c.cmd, err)
		}
		// The terminal echoes the line typed first, with \r\n endings.
		shown := "$ " + wrapped + "\r\n" + strings.ReplaceAll(string(raw), "\n", "\r\n") + "$ "
		out, code, ended := terminal.Ran(shown, "a1b2c3d4")
		if !ended || out != c.out || code != c.code {
			t.Errorf("%q: got %q %d %v", c.cmd, out, code, ended)
		}
	}
}

// A run not ended yet reads as everything after the first marker.
func TestRunStillRunning(t *testing.T) {
	wrapped := terminal.Wrap("sleep 99", "ffff0000", false)
	out, _, ended := terminal.Ran("$ "+wrapped+"\r\nVSffff0000S\r\nhalf\r\n", "ffff0000")
	if ended || out != "half" {
		t.Errorf("got %q %v", out, ended)
	}
}

// PowerShell's wrapping never spells a marker whole either.
func TestRunPowerShellEcho(t *testing.T) {
	wrapped := terminal.Wrap("Get-Date", "12345678", true)
	if strings.Contains(wrapped, "VS12345678") {
		t.Errorf("marker spelled whole: %s", wrapped)
	}
}

// Run on this Device's own shell answers the output and exit code, without
// the prompt or the echoed line, and a second run finds the first's cd.
func TestRunOnTheShell(t *testing.T) {
	term := terminal.New(jumpdevice.NewList(t.TempDir(), func() bool { return false }, func(wire.JumpDevicesStateParams) {}), chat.New())
	run := func(cmd string) wire.TerminalRunResult {
		got, err := term.Run("agent", nil, wire.TerminalRunParams{Command: cmd})
		if err != nil {
			t.Fatalf("%q: %v", cmd, err)
		}
		return got.(wire.TerminalRunResult)
	}
	if got := run("echo hello; (exit 4)"); got.Output != "hello" || got.ExitCode == nil || *got.ExitCode != 4 {
		t.Fatalf("first: %+v", got)
	}
	run("cd /")
	if got := run("pwd"); got.Output != "/" || got.ExitCode == nil || *got.ExitCode != 0 {
		t.Fatalf("pwd: %+v", got)
	}
}
