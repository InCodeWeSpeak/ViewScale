package terminal_test

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/jumpdevice"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// rdpLine is a sealed person's channel for an RDP Jump Device on port, held
// to policy.
func rdpLine(t *testing.T, port int, policy wire.PolicyForDevice) *terminal.Line {
	jumpDevice := &wire.JumpDevice{ID: "mch_rdp", Name: "Desktop", Protocol: "rdp", Address: "127.0.0.1", Port: port, Policy: policy}
	term := terminal.New(jumpdevice.NewList(t.TempDir(), func() bool { return false }, func(wire.JumpDevicesStateParams) {}), chat.New())
	return term.Line(client{done: make(chan struct{})}, jumpDevice, wire.AudiencePerson, true)
}

func answer(t *testing.T, call func(done func(error))) error {
	t.Helper()
	got := make(chan error, 1)
	call(func(err error) { got <- err })
	select {
	case err := <-got:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("no answer")
		return nil
	}
}

// closedPort is a local port nothing listens on.
func closedPort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return port
}

var screenControl = wire.PolicyForDevice{PersonScreenView: wire.LevelAllow, PersonScreenControl: wire.LevelAllow}

// An RDP Jump Device is shown on the Screen: it is no terminal.
func TestRDPRefusesATerminal(t *testing.T) {
	line := rdpLine(t, closedPort(t), wire.PolicyForDevice{PersonCommands: wire.LevelAllow, PersonScreenView: wire.LevelAllow, PersonScreenControl: wire.LevelAllow})
	err := answer(t, func(done func(error)) {
		line.Open(wire.SessionOpenParams{User: "u", Password: "p"}, func(_ any, err error) bool { done(err); return true })
	})
	if !errors.Is(err, wire.Coded("not_terminal", "")) {
		t.Fatalf("terminal on an RDP Jump Device answered %v", err)
	}
}

// It opens on the Screen once signed in: with no user it asks for one, and
// with one it dials, here a port nothing answers on.
func TestRDPOpensOnTheScreen(t *testing.T) {
	line := rdpLine(t, closedPort(t), screenControl)
	err := answer(t, func(done func(error)) { line.OpenPage(wire.ScreenStartParams{Width: 800, Height: 600}, done) })
	if !errors.Is(err, wire.Coded(wire.CodeSignIn, "")) {
		t.Fatalf("Screen with no user answered %v; want sign_in", err)
	}
	err = answer(t, func(done func(error)) {
		line.OpenPage(wire.ScreenStartParams{Width: 800, Height: 600, User: `CORP\maya`, Password: "p"}, done)
	})
	if !errors.Is(err, wire.Coded("did_not_answer", "")) || err.Error() != "Target did not respond." {
		t.Fatalf("Screen on a closed port answered %v; want did_not_answer", err)
	}
}

// It is held to Screen Control on its own Policy, and Commands do not let it.
func TestRDPHeldToScreenControl(t *testing.T) {
	line := rdpLine(t, closedPort(t), wire.PolicyForDevice{PersonCommands: wire.LevelAllow, PersonScreenView: wire.LevelAllow, PersonScreenControl: wire.LevelOff})
	err := answer(t, func(done func(error)) {
		line.OpenPage(wire.ScreenStartParams{User: "u", Password: "p"}, done)
	})
	if !errors.Is(err, wire.Coded(wire.CodeNotAllowed, "")) || err.Error() != "Not allowed by Policy: person_screen_control is off." {
		t.Fatalf("Screen with Screen Control off answered %v", err)
	}
}

// An SSH Jump Device is not shown on the Screen.
func TestSSHIsNoPage(t *testing.T) {
	jumpDevice := &wire.JumpDevice{ID: "mch_ssh", Protocol: "ssh", Address: "127.0.0.1", Port: 22, Policy: screenControl}
	term := terminal.New(jumpdevice.NewList(t.TempDir(), func() bool { return false }, func(wire.JumpDevicesStateParams) {}), chat.New())
	line := term.Line(client{done: make(chan struct{})}, jumpDevice, wire.AudiencePerson, true)
	err := answer(t, func(done func(error)) { line.OpenPage(wire.ScreenStartParams{}, done) })
	if !errors.Is(err, wire.Coded("not_page", "")) {
		t.Fatalf("Screen on an SSH Jump Device answered %v", err)
	}
}
