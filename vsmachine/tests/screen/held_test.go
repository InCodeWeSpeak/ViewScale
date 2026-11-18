package screen_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
)

// stuckCapture is a capture whose Next waits until it is let go, and which
// says whether it was closed while a Next was still going.
type stuckCapture struct {
	release chan struct{}
	mu      sync.Mutex
	inNext  bool
	closed  bool
	raced   bool
}

func (s *stuckCapture) Open(int) (int, int, error) { return 1, 1, nil }
func (s *stuckCapture) Picture([]int, bool) ([]byte, error) {
	return nil, nil
}

func (s *stuckCapture) Next() ([]int, bool, error) {
	s.mu.Lock()
	s.inNext = true
	s.mu.Unlock()
	<-s.release
	s.mu.Lock()
	s.inNext = false
	s.mu.Unlock()
	return nil, false, nil
}

func (s *stuckCapture) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raced = s.raced || s.inNext
	s.closed = true
}

// A grab past its limit is left behind: the capture answers at once that it is
// stuck until the grab comes back, and a Close waits for it, never running
// alongside it.
func TestHeldCaptureNeverClosesUnderANext(t *testing.T) {
	inner := &stuckCapture{release: make(chan struct{})}
	h := &screen.HeldCapture{Inner: inner, Limit: 50 * time.Millisecond}
	if _, _, err := h.Next(); !errors.Is(err, screen.ErrGrabStuck) {
		t.Fatalf("first: %v", err)
	}
	began := time.Now()
	if _, err := h.Picture(nil, true); !errors.Is(err, screen.ErrGrabStuck) || time.Since(began) > 25*time.Millisecond {
		t.Fatalf("behind a stuck grab: %v after %v", err, time.Since(began))
	}
	h.Close()
	inner.mu.Lock()
	closed := inner.closed
	inner.mu.Unlock()
	if closed {
		t.Fatal("closed under a Next still going")
	}
	close(inner.release)
	waitForScreen(t, "the close", func() bool {
		inner.mu.Lock()
		defer inner.mu.Unlock()
		return inner.closed
	})
	if inner.raced {
		t.Fatal("Close ran alongside Next")
	}
	// The grab that came back lets the capture go a moment after the close,
	// and from then on it is closed.
	var err error
	waitForScreen(t, "the capture closed", func() bool {
		_, _, err = h.Next()
		return !errors.Is(err, screen.ErrGrabStuck)
	})
	if !errors.Is(err, bridge.ErrAccessLost) {
		t.Fatalf("after Close: %v", err)
	}
}

// panickyCapture panics in Next.
type panickyCapture struct{ stuckCapture }

func (*panickyCapture) Next() ([]int, bool, error) { panic("nil source") }

// A capture that panics fails; the Device does not.
func TestHeldCapturePanicIsAFailure(t *testing.T) {
	h := &screen.HeldCapture{Inner: &panickyCapture{}, Limit: time.Second}
	if _, _, err := h.Next(); !errors.Is(err, screen.ErrCaptureFault) {
		t.Fatalf("%v", err)
	}
}

// waitForScreen waits up to five seconds for done.
func waitForScreen(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s", what)
		}
	}
}
