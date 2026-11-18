package bridge

import "sync"

// ---- the session being drawn, as it changes ----
//
// A sign-out, a switch of user or a seat moving to another session replaces
// the copy the service reaches the session through, and its links with it.
// Whatever reached the old copy must not keep using it: each use looks the
// links up again, and a helper's Changed tells whoever holds something opened
// on the old ones that it is stale.

// moves is a helper's links changing, for everybody waiting on Changed.
type moves struct {
	mu      sync.Mutex
	changed chan struct{}
}

// next is closed the next time the links change.
func (m *moves) next() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.changed == nil {
		m.changed = make(chan struct{})
	}
	return m.changed
}

// say says the links changed.
func (m *moves) say() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.changed != nil {
		close(m.changed)
	}
	m.changed = make(chan struct{})
}
