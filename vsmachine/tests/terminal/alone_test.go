package terminal_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
)

// fakeSession counts how often it was closed.
type fakeSession struct{ closed *atomic.Int32 }

func (f fakeSession) Write([]byte) error { return nil }
func (f fakeSession) Resize(int, int)    {}
func (f fakeSession) Close()             { f.closed.Add(1) }

// A session with Alone set ends that long after the last one leaves, never
// while somebody is on it, and somebody joining in time stops the wait.
func TestSessionAloneEnds(t *testing.T) {
	var closed atomic.Int32
	h := &terminal.Hub{Pictures: true, Alone: 100 * time.Millisecond}
	start := func(func([]byte), func(error)) (terminal.Session, error) { return fakeSession{&closed}, nil }
	nothing := func([]byte) error { return nil }

	if err := h.Join("a", nothing, func(error) {}, start); err != nil {
		t.Fatal(err)
	}
	time.Sleep(250 * time.Millisecond)
	if closed.Load() != 0 || !h.Live() {
		t.Fatal("ended with somebody on it")
	}

	h.Leave("a")
	time.Sleep(50 * time.Millisecond)
	if err := h.Join("b", nothing, func(error) {}, start); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if closed.Load() != 0 || !h.Live() {
		t.Fatal("a join in time did not stop the wait")
	}

	h.Leave("b")
	time.Sleep(250 * time.Millisecond)
	if closed.Load() != 1 || h.Live() {
		t.Fatalf("closed %d times, live %v, after being alone; want once, not live", closed.Load(), h.Live())
	}
}

// Without Alone, a session goes on with nobody on it.
func TestSessionKeptWithoutAlone(t *testing.T) {
	var closed atomic.Int32
	h := &terminal.Hub{Pictures: true}
	start := func(func([]byte), func(error)) (terminal.Session, error) { return fakeSession{&closed}, nil }
	if err := h.Join("a", func([]byte) error { return nil }, func(error) {}, start); err != nil {
		t.Fatal(err)
	}
	h.Leave("a")
	time.Sleep(200 * time.Millisecond)
	if closed.Load() != 0 || !h.Live() {
		t.Fatal("ended with nobody on it, Alone unset")
	}
}
