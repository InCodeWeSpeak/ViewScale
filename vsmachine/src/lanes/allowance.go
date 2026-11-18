package lanes

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"sync"
	"time"
)

// ---- one connection's byte allowance ----
//
// Every queue a connection has holds bytes: what it said and is waiting to be
// taken, what is waiting to go back to it. Their limit is not how many things
// each holds but how many bytes they hold together, each way: AllowanceBytes
// in, AllowanceBytes out. A queue adds a message's size when it joins and
// takes it off when it leaves. Incoming past the allowance is refused, and
// only that connection hears of it; outgoing past it waits for room.

// AllowanceBytes is what one connection's queues may hold, each way.
const AllowanceBytes = 32 << 20

// ErrTooMuch is bytes arriving past a connection's incoming allowance.
var ErrTooMuch = wire.Exceeds("too_much", "Incoming queue", wire.Size(AllowanceBytes))

// Allowance is one connection's two counters. A nil Allowance allows anything.
type Allowance struct {
	Mu      sync.Mutex
	in, Out int
	// beyond is what has left this connection's queues and is still waiting
	// to leave the computer -- the direct path's own buffer -- and counts
	// against the outgoing allowance until it has.
	beyond func() int
	room   chan struct{}
}

func NewAllowance() *Allowance { return &Allowance{room: make(chan struct{}, 1)} }

// TakeIn counts n bytes joining an incoming queue. False is past the
// allowance, and nothing is counted.
func (a *Allowance) TakeIn(n int) bool {
	if a == nil {
		return true
	}
	a.Mu.Lock()
	defer a.Mu.Unlock()
	if a.in+n > AllowanceBytes {
		return false
	}
	a.in += n
	return true
}

// GiveIn is n bytes leaving an incoming queue.
func (a *Allowance) GiveIn(n int) {
	if a == nil {
		return
	}
	a.Mu.Lock()
	a.in -= n
	a.Mu.Unlock()
}

// TryOut counts n bytes joining an outgoing queue if they fit now. Nothing
// waiting at all always fits, so one message is never too large to send.
func (a *Allowance) TryOut(n int) bool {
	if a == nil {
		return true
	}
	a.Mu.Lock()
	defer a.Mu.Unlock()
	waiting := a.Out
	if a.beyond != nil {
		waiting += a.beyond()
	}
	if waiting > 0 && waiting+n > AllowanceBytes {
		return false
	}
	a.Out += n
	return true
}

// ForceOut counts n bytes joining an outgoing queue whether they fit or not:
// a small message that must not wait. What it puts past the allowance keeps
// everything else waiting until it has gone.
func (a *Allowance) ForceOut(n int) {
	if a == nil {
		return
	}
	a.Mu.Lock()
	a.Out += n
	a.Mu.Unlock()
}

// TakeOut counts n bytes joining an outgoing queue, waiting for room. False
// is quit closing first, and nothing is counted.
func (a *Allowance) TakeOut(n int, quit <-chan struct{}) bool {
	for !a.TryOut(n) {
		// Room is made by a queue giving bytes back, which says so, or by the
		// direct path's buffer draining, which does not: that is looked at again.
		select {
		case <-a.room:
		case <-time.After(10 * time.Millisecond):
		case <-quit:
			return false
		}
	}
	return true
}

// GiveOut is n bytes leaving an outgoing queue.
func (a *Allowance) GiveOut(n int) {
	if a == nil {
		return
	}
	a.Mu.Lock()
	a.Out -= n
	a.Mu.Unlock()
	select {
	case a.room <- struct{}{}:
	default:
	}
}

// Beyond names what waits to leave past this connection's queues.
func (a *Allowance) Beyond(f func() int) {
	if a == nil {
		return
	}
	a.Mu.Lock()
	a.beyond = f
	a.Mu.Unlock()
}

// ---- a queue held by bytes ----

// Queue is first in, first out within each priority, and the highest priority
// is taken first. It holds as many as its caller's allowance lets it: it has
// no count of its own to fill.
type Queue[T any] struct {
	Mu sync.Mutex
	// What waits, by priority.
	Items  [][]T
	ready  chan struct{}
	closed bool
}

func NewQueue[T any]() *Queue[T] { return &Queue[T]{ready: make(chan struct{}, 1)} }

// Put adds one at the lowest priority. False is a queue that has closed.
func (q *Queue[T]) Put(v T) bool { return q.PutAt(0, v) }

// PutAt adds one at this priority, behind any already waiting there.
func (q *Queue[T]) PutAt(priority int, v T) bool {
	q.Mu.Lock()
	defer q.Mu.Unlock()
	if q.closed {
		return false
	}
	for len(q.Items) <= priority {
		q.Items = append(q.Items, nil)
	}
	q.Items[priority] = append(q.Items[priority], v)
	q.wake()
	return true
}

// Get takes the oldest of the highest priority waiting, if there is one,
// without waiting.
func (q *Queue[T]) Get() (T, bool) { return q.GetFrom(0) }

// GetFrom is Get among those of this priority or higher.
func (q *Queue[T]) GetFrom(least int) (T, bool) {
	q.Mu.Lock()
	defer q.Mu.Unlock()
	var none T
	for p := len(q.Items) - 1; p >= least; p-- {
		if len(q.Items[p]) == 0 {
			continue
		}
		v := q.Items[p][0]
		q.Items[p][0] = none
		q.Items[p] = q.Items[p][1:]
		return v, true
	}
	return none, false
}

// Ready is told when something may have been put, or the queue closed.
func (q *Queue[T]) Ready() <-chan struct{} { return q.ready }

// Close takes nothing more; what is in it can still be taken.
func (q *Queue[T]) Close() {
	q.Mu.Lock()
	defer q.Mu.Unlock()
	q.closed = true
	q.wake()
}

// Drop empties it, and answers what it held.
func (q *Queue[T]) Drop() []T {
	q.Mu.Lock()
	defer q.Mu.Unlock()
	var left []T
	for _, items := range q.Items {
		left = append(left, items...)
	}
	q.Items = nil
	return left
}

// DropWhere takes out those of one priority that match, leaving the rest in
// their order, and answers what it took.
func (q *Queue[T]) DropWhere(priority int, match func(T) bool) []T {
	q.Mu.Lock()
	defer q.Mu.Unlock()
	if priority >= len(q.Items) {
		return nil
	}
	var took []T
	kept := q.Items[priority][:0]
	for _, v := range q.Items[priority] {
		if match(v) {
			took = append(took, v)
		} else {
			kept = append(kept, v)
		}
	}
	clear(q.Items[priority][len(kept):])
	q.Items[priority] = kept
	return took
}

func (q *Queue[T]) wake() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}
