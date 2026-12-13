package lanes

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/direct"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// ---- one channel's sending ----
//
// One channel carries everything a client does with a Device: pictures,
// sound, keystrokes, chat and requests, and next to them the bulk of a file. Lanes is its one sending queue, in two priorities, each
// taken in the order it arrived: messages, pictures and sound first, and bulk
// only when nothing of those waits and the path it would take has room, so a
// keystroke waits behind at most what is already on its way rather than behind
// a whole file. A frame that has to follow some bulk -- the word that a file
// has all been sent -- is bulk too, so it cannot
// overtake the bytes before it.
//
// What waits, and what has gone onto the direct path and not yet left it,
// counts against the connection's outgoing allowance: a sender past it waits
// for room, and a picture or a block of sound past it is not sent at all. Bulk
// waiting is held to bulkQueue of it, so the rest of the allowance is always
// there for the frames ahead of it.

const (
	// How much may wait to leave on a direct path before bulk holds back. The
	// direct path is one ordered stream, so anything interactive waits behind
	// all of it: 64 KiB is a few milliseconds at the rates it reaches, and
	// still enough to keep it busy.
	bulkRoom = 64 << 10
	// How much bulk may wait in the queue before its senders wait.
	bulkQueue = 1 << 20
)

// The two priorities of what a channel sends.
const (
	PriorityBulk = 1
	priorityNow  = 2
)

// Lanes is one channel's sender.
type Lanes struct {
	// As is the audience a client's messages say they are from; the Device's
	// own say none.
	As wire.Audience
	// seal is the channel's own sealing; nil sends frames as they are, for an
	// agent's unsealed channel.
	seal func([]byte) ([]byte, error)
	// appServer sends one sealed frame on the app server path. bulk says it may wait for
	// room; an app server that has its own priorities waits there.
	appServer func(sealed []byte, bulk bool) error
	// direct is the channel's direct path, when it has one.
	direct func() *direct.Direct
	allow  *Allowance
	// The direct path as this sender last saw it, for the allowance to ask
	// how much waits there without asking the channel's owner.
	seen atomic.Pointer[direct.Direct]

	Q *Queue[outFrame]
	// How much bulk waits in q, and word that some has left.
	mu       sync.Mutex
	bulk     int
	bulkLeft chan struct{}
	quit     chan struct{}
	once     sync.Once
}

type outFrame struct {
	plain    []byte
	priority int
	// Only on the app server path, whatever else is open.
	appServerOnly bool
	// Run once it has gone.
	then func()
}

// ErrClosed is a frame offered to a channel that has ended.
var ErrClosed = errors.New("the channel has closed")

// NewLanes starts one channel's sender, held to the connection's outgoing
// allowance.
func NewLanes(seal func([]byte) ([]byte, error), appServer func(sealed []byte, bulk bool) error, direct func() *direct.Direct, allow *Allowance) *Lanes {
	l := &Lanes{
		seal: seal, appServer: appServer, direct: direct, allow: allow,
		Q:        NewQueue[outFrame](),
		bulkLeft: make(chan struct{}, 1),
		quit:     make(chan struct{}),
	}
	allow.Beyond(func() int { return int(l.seen.Load().Buffered()) })
	go l.run()
	return l
}

// Send is a message, a picture or sound, waiting for room.
func (l *Lanes) Send(plain []byte) error {
	if !l.allow.TakeOut(len(plain), l.quit) {
		return ErrClosed
	}
	return l.put(outFrame{plain: plain, priority: priorityNow})
}

// TrySend is Send that never waits: false is a frame not sent, because the
// channel has no room for it now or has closed.
func (l *Lanes) TrySend(plain []byte) bool {
	if !l.allow.TryOut(len(plain)) {
		return false
	}
	return l.put(outFrame{plain: plain, priority: priorityNow}) == nil
}

// Say is a message, waiting for room.
func (l *Lanes) Say(method string, params any) error {
	frame, err := wire.Message(l.As, method, params)
	if err != nil {
		return err
	}
	return l.Send(frame)
}

// Answer is the reply to one call, waiting for room.
func (l *Lanes) Answer(id json.RawMessage, result any, err error) error {
	frame, e := wire.ReplyMessage(id, result, err)
	if e != nil {
		return e
	}
	return l.Send(frame)
}

// AnswerNow is a small reply queued at once, with or without room, as SayNow is:
// one given from a loop that serves every channel, or under a lock one does.
func (l *Lanes) AnswerNow(id json.RawMessage, result any, err error) error {
	frame, e := wire.ReplyMessage(id, result, err)
	if e != nil {
		return e
	}
	l.allow.ForceOut(len(frame))
	return l.put(outFrame{plain: frame, priority: priorityNow})
}

// Call is a call, numbered so its reply can be matched to it, waiting for room.
func (l *Lanes) Call(id int64, method string, params any) error {
	return l.CallAs(l.As, id, method, params)
}

// CallAs is Call said for audience a: a page's agent calls on the page's own
// channel.
func (l *Lanes) CallAs(a wire.Audience, id int64, method string, params any) error {
	frame, err := wire.CallMessage(a, id, method, params)
	if err != nil {
		return err
	}
	return l.Send(frame)
}

// SayNow is a message queued at once, with or without room: one said from a
// loop that serves every channel, which must not wait on any one of them.
func (l *Lanes) SayNow(method string, params any) error {
	frame, err := wire.Message(l.As, method, params)
	if err != nil {
		return err
	}
	l.allow.ForceOut(len(frame))
	return l.put(outFrame{plain: frame, priority: priorityNow})
}

// Bulk is one frame of a file, or a message that has to follow
// one. It waits while bulkQueue of bulk waits already, or the allowance is
// full.
func (l *Lanes) Bulk(plain []byte) error {
	return l.offer(outFrame{plain: plain, priority: PriorityBulk})
}

// SayAfter is a message that has to follow the bulk this sender handed over
// before it.
func (l *Lanes) SayAfter(method string, params any) error {
	frame, err := wire.Message(l.As, method, params)
	if err != nil {
		return err
	}
	return l.Bulk(frame)
}

// Switch moves this end onto a direct path that has just opened: the word
// that it has switched goes on the app server path after every bulk frame handed
// over before it, and only then does anything go direct. The far end holds
// what arrives directly until the word does, so nothing is reordered by the
// move.
func (l *Lanes) Switch(d *direct.Direct) error {
	word, err := wire.Message(l.As, "p2p.switched", struct{}{})
	if err != nil {
		return err
	}
	return l.offer(outFrame{plain: word, priority: PriorityBulk, appServerOnly: true, then: d.StartSending})
}

// offer is one bulk frame, once there is room for it.
func (l *Lanes) offer(f outFrame) error {
	n := len(f.plain)
	if !l.bulkRoom(n) {
		return ErrClosed
	}
	if !l.allow.TakeOut(n, l.quit) {
		l.bulkGone(n)
		return ErrClosed
	}
	return l.put(f)
}

// bulkRoom waits until n more bytes of bulk may wait. Nothing waiting always
// has room.
func (l *Lanes) bulkRoom(n int) bool {
	for {
		l.mu.Lock()
		if l.bulk == 0 || l.bulk+n <= bulkQueue {
			l.bulk += n
			l.mu.Unlock()
			return true
		}
		l.mu.Unlock()
		select {
		case <-l.bulkLeft:
		case <-time.After(10 * time.Millisecond):
		case <-l.quit:
			return false
		}
	}
}

// bulkGone is n bytes of bulk leaving the queue.
func (l *Lanes) bulkGone(n int) {
	l.mu.Lock()
	l.bulk -= n
	l.mu.Unlock()
	select {
	case l.bulkLeft <- struct{}{}:
	default:
	}
}

// put queues a frame already counted against the allowance.
func (l *Lanes) put(f outFrame) error {
	if !l.Q.PutAt(f.priority, f) {
		l.gone(f)
		return ErrClosed
	}
	return nil
}

// gone is a frame that has left the queue, sent or dropped.
func (l *Lanes) gone(f outFrame) {
	l.allow.GiveOut(len(f.plain))
	if f.priority == PriorityBulk {
		l.bulkGone(len(f.plain))
	}
}

// DropBulk takes out the bulk frames still waiting that match, and answers
// how many it took: what a transfer that has failed queued and nobody will
// read, which would otherwise arrive after the failure and be taken for part
// of whatever is asked for next. A frame already on its way is not called
// back.
func (l *Lanes) DropBulk(match func(plain []byte) bool) int {
	dropped := l.Q.DropWhere(PriorityBulk, func(f outFrame) bool { return f.then == nil && match(f.plain) })
	for _, f := range dropped {
		l.gone(f)
	}
	return len(dropped)
}

// Close ends the sender; frames still waiting are dropped with the channel.
func (l *Lanes) Close() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		close(l.quit)
		l.Q.Close()
		for _, f := range l.Q.Drop() {
			l.gone(f)
		}
	})
}

func (l *Lanes) run() {
	// Bulk on the app server path is handed over by a pusher of its own, one frame at
	// a time, so while the app server holds a bulk frame back the loop goes on sending
	// whatever is ahead of it.
	push := make(chan outFrame)
	pushed := make(chan struct{})
	go func() {
		for f := range push {
			l.out(f.plain, true, f.appServerOnly)
			l.gone(f)
			if f.then != nil {
				f.then()
			}
			select {
			case pushed <- struct{}{}:
			case <-l.quit:
				return
			}
		}
	}()
	defer close(push)
	pushing := false
	for {
		select {
		case <-pushed:
			pushing = false
		case <-l.quit:
			return
		default:
		}
		// Bulk only when the last bulk frame has gone and the path the next would
		// take has room; until then only what is ahead of it goes, and the room
		// is looked at again shortly.
		least, full := PriorityBulk, false
		if pushing {
			least = priorityNow
		} else if !l.room() {
			least, full = priorityNow, true
		}
		if f, ok := l.Q.GetFrom(least); ok {
			switch {
			case f.priority == priorityNow:
				l.out(f.plain, false, false)
				l.gone(f)
			case !f.appServerOnly && l.direct().Sending():
				l.out(f.plain, true, false)
				l.gone(f)
				if f.then != nil {
					f.then()
				}
			default:
				pushing = true
				push <- f
			}
			continue
		}
		var again <-chan time.Time
		if full {
			again = time.After(5 * time.Millisecond)
		}
		select {
		case <-l.Q.Ready():
		case <-pushed:
			pushing = false
		case <-again:
		case <-l.quit:
			return
		}
	}
}

// room is whether bulk may go now. The app server path answers for itself, by
// holding a bulk frame until it has room for it.
func (l *Lanes) room() bool {
	d := l.direct()
	l.seen.Store(d)
	if d.Sending() {
		return d.Buffered() < bulkRoom
	}
	return true
}

func (l *Lanes) out(plain []byte, bulk, appServerOnly bool) {
	sealed := plain
	if l.seal != nil {
		var err error
		if sealed, err = l.seal(plain); err != nil {
			return
		}
	}
	if !appServerOnly {
		d := l.direct()
		l.seen.Store(d)
		if d.Sending() && d.Send(sealed) == nil {
			return
		}
	}
	l.appServer(sealed, bulk)
}
