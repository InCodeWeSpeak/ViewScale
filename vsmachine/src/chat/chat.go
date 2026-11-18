package chat

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"strings"
	"sync"
	"time"

)

// ---- the chat ---- A line typed by whoever is sitting at this computer, and
// the answer from whoever is working on it.

const (
	// Bytes of lines the window on this computer may have waiting; the oldest
	// go first. A connection's lines count against its outgoing allowance
	// instead.
	chatPending = 64 << 10
	MaxText     = 8 << 10 // one line
	// The least time between two lines from one channel. A faster line is
	// refused, not queued.
	Every = 500 * time.Millisecond
)

const (
	FromDevice = "device"
	FromPerson = "person"
	FromAgent  = "agent"
	// FromSystem is ViewScale's own line -- who joined, a file put here --
	// said by nobody. It is drawn apart from what people say, and neither puts
	// the window up nor flashes it.
	FromSystem = "system"
)

// Log keeps no thread. It keeps a queue for each listener -- every
// channel, person or agent, and the window on this computer -- holding what
// was said since that listener came, until it is delivered: a person's
// channel is sent each line as it is said, an agent takes its queue when it
// reads the chat, and the window when it asks. A listener that goes takes its
// queue with it. Nobody hears what was said before they came.
type Log struct {
	mu     sync.Mutex
	queues map[int]*listener
	next   int
}

// listener is one queue, and the connection's outgoing allowance it counts
// against; nil for the window on this computer, which keeps chatPending.
type listener struct {
	lines []wire.ChatMessage
	allow *lanes.Allowance
}

func New() *Log { return &Log{queues: map[int]*listener{}} }

// Subscribe is a window starting to listen. It hears what is said from now.
func (l *Log) Subscribe() int { return l.Listen(nil) }

// Listen is a connection starting to listen, its lines held to its allowance.
func (l *Log) Listen(allow *lanes.Allowance) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	id := l.next
	l.next++
	l.queues[id] = &listener{allow: allow}
	return id
}

// Unsubscribe is a window or a channel gone, and whatever was waiting for it
// goes with it.
func (l *Log) Unsubscribe(id int) {
	l.mu.Lock()
	q := l.queues[id]
	delete(l.queues, id)
	l.mu.Unlock()
	if q != nil && q.allow != nil {
		q.allow.GiveOut(queued(q.lines))
	}
}

// Add records one line, whichever end it came from, and tells the window.
func (l *Log) Add(side, who, userID, text string) (wire.ChatMessage, bool) {
	return l.Record(wire.ChatMessage{Side: side, Who: who, UserID: userID, Text: text}, false)
}

// Note is ViewScale's own line for the window on this computer alone -- what
// was decided about a command, somebody not let in, an agent arriving -- which
// no channel is sent.
func (l *Log) Note(m wire.ChatMessage) {
	if l == nil {
		return
	}
	m.Side = FromSystem
	l.Record(m, true)
}

// Record puts one line in every listener's queue, or in the windows' alone.
func (l *Log) Record(m wire.ChatMessage, windowOnly bool) (wire.ChatMessage, bool) {
	text := strings.TrimSpace(m.Text)
	if text == "" {
		return wire.ChatMessage{}, false
	}
	if len(text) > MaxText {
		text = text[:MaxText]
	}
	// A copy, so a line cut short does not keep the whole of what was sent alive.
	m.Text = strings.Clone(text)
	if len(m.Command) > MaxText {
		m.Command = strings.Clone(m.Command[:MaxText])
	}
	m.At = time.Now().Unix()
	m.Who = strings.TrimSpace(m.Who)

	l.mu.Lock()
	for _, q := range l.queues {
		if windowOnly && q.allow != nil {
			continue
		}
		q.put(m)
	}
	l.mu.Unlock()
	return m, true
}

// put adds a line to one listener's queue. When it has no room, its oldest
// unread lines go first, and nothing waits.
func (q *listener) put(m wire.ChatMessage) {
	size := lineSize(m)
	if q.allow == nil {
		q.lines = append(q.lines, m)
		for total := queued(q.lines); total > chatPending && len(q.lines) > 1; {
			total -= lineSize(q.lines[0])
			q.lines = q.lines[1:]
		}
		return
	}
	for !q.allow.TryOut(size) {
		if len(q.lines) == 0 {
			return
		}
		q.allow.GiveOut(lineSize(q.lines[0]))
		q.lines = q.lines[1:]
	}
	q.lines = append(q.lines, m)
}

func lineSize(m wire.ChatMessage) int { return len(m.Who) + len(m.Text) + len(m.Command) }

// queued is how many bytes of lines a queue holds.
func queued(q []wire.ChatMessage) int {
	n := 0
	for _, m := range q {
		n += lineSize(m)
	}
	return n
}

// Drain is what has been said since this listener last asked, oldest first,
// and empties its queue as it is read.
func (l *Log) Drain(id int) []wire.ChatMessage {
	l.mu.Lock()
	var out []wire.ChatMessage
	q := l.queues[id]
	if q != nil {
		out, q.lines = q.lines, nil
	}
	l.mu.Unlock()
	if q != nil && q.allow != nil {
		q.allow.GiveOut(queued(out))
	}
	if out == nil {
		out = []wire.ChatMessage{}
	}
	return out
}
