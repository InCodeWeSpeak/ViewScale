package terminal_test

import (
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/jumpdevice"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// client is a channel as the Terminal sees it.
type client struct {
	wire.Client
	done chan struct{}
}

func (c client) ID() string                 { return "c" }
func (c client) Who() string                { return "Maya Lin <maya@example.com>" }
func (c client) Bulk([]byte) error          { return nil }
func (c client) Say(string, any)            {}
func (c client) SayNow(string, any)         {}
func (c client) SayAfter(string, any) error { return nil }
func (c client) Open() bool                 { return true }
func (c client) Done() <-chan struct{}      { return c.done }
func (c client) Safely(work func())         { work() }

// While one open is still dialling, a second is refused, and so is a third:
// the refusal of the second must not clear what the first set. A Terminal
// once let a third open dial beside the first.
func TestOpenWhileOpeningIsRefusedEveryTime(t *testing.T) {
	// An SSH server that takes the connection and never says anything holds
	// the first open in its dial.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var held sync.WaitGroup
	t.Cleanup(func() { listener.Close(); held.Wait() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			held.Add(1)
			go func() {
				defer held.Done()
				time.Sleep(3 * time.Second)
				conn.Close()
			}()
		}
	}()
	port := listener.Addr().(*net.TCPAddr).Port
	jumpDevice := &wire.JumpDevice{ID: "mch_ssh", Name: "Jump Device", Protocol: "ssh", Address: "127.0.0.1", Port: port,
		Policy: wire.PolicyForDevice{PersonCommands: wire.LevelAllow}}
	term := terminal.New(jumpdevice.NewList(t.TempDir(), func() bool { return false }, func(wire.JumpDevicesStateParams) {}), chat.New())
	line := term.Line(client{done: make(chan struct{})}, jumpDevice, wire.AudiencePerson, true)

	answers := make(chan error, 3)
	open := func() {
		line.Open(wire.SessionOpenParams{User: "u", Password: "p", Cols: 80, Rows: 24}, func(_ any, err error) bool { answers <- err; return true })
	}
	open()
	for i := 0; i < 2; i++ {
		open()
		select {
		case err := <-answers:
			if !errors.Is(err, wire.Coded("already_connected", "")) {
				t.Fatalf("open %d while the first dials answered %v", i+2, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("open %d while the first dials was not refused at once", i+2)
		}
	}
}

// Clear session on a Jump Device needs no seat on its session, only what
// opening it needs: a channel its Policy lets open it clears a session it is
// not on, and one it does not is refused. With none running there is nothing
// to clear.
func TestClearNeedsNoSeat(t *testing.T) {
	term := terminal.New(jumpdevice.NewList(t.TempDir(), func() bool { return false }, func(wire.JumpDevicesStateParams) {}), chat.New())
	line := func(level wire.Level) *terminal.Line {
		return term.Line(client{done: make(chan struct{})}, &wire.JumpDevice{ID: "mch_ssh", Name: "switch", Protocol: "ssh",
			Address: "127.0.0.1", Port: 1, Policy: wire.PolicyForDevice{PersonCommands: level}}, wire.AudiencePerson, true)
	}
	if _, err := line(wire.LevelOff).Clear(); !errors.Is(err, wire.Coded(wire.CodeNotAllowed, "")) {
		t.Fatalf("Commands off: %v", err)
	}
	if _, err := line(wire.LevelAllow).Clear(); !errors.Is(err, wire.Coded("not_connected", "")) {
		t.Fatalf("nothing running: %v", err)
	}
}

// The Device's own Shell has no Clear session: nothing is signed in to it,
// and it ends as any shell does.
func TestClearIsAJumpDevicesAlone(t *testing.T) {
	term := terminal.New(jumpdevice.NewList(t.TempDir(), func() bool { return false }, func(wire.JumpDevicesStateParams) {}), chat.New())
	shell := term.Line(client{done: make(chan struct{})}, nil, wire.AudiencePerson, true)
	if _, err := shell.Clear(); !errors.Is(err, wire.Coded("not_jump_device", "")) {
		t.Fatalf("the Shell cleared: %v", err)
	}
}
