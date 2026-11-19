package bridge

import (
	"bufio"
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"net"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// ---- asking every window, and taking the first answer ---- A question from
// the computer's service goes to every window linked to it on the approve
// link: on Windows the console's helper and a tray's copy in every other
// session somebody is signed in to, on Linux the copy for whoever is signed in
// on the seat. Whoever answers first answers for the computer, and the
// question is taken out of every other window.

type Approver struct {
	conn    net.Conn
	writing sync.Mutex
	// who is the account that answers from this window, as the log names it.
	who string
	// Whether somebody is signed in to the session, rather than its sign-in
	// screen being up: a connection is asked of nobody else.
	signedIn bool
}

type Given struct {
	said wire.Choice
	by   string
}

type ApprovalDesk struct {
	mu    sync.Mutex
	Links map[*Approver]struct{}
	// Every question out, by id: where its answer goes, and the question, whose
	// offers are the only answers taken for it.
	Waiting map[string]chan Given
	Asked   map[string]wire.Question
}

var Desk = ApprovalDesk{Links: map[*Approver]struct{}{}, Waiting: map[string]chan Given{}, Asked: map[string]wire.Question{}}

// Join takes a window's approve link, and reads its answers until it goes.
func (d *ApprovalDesk) Join(conn net.Conn, who string, signedIn bool) {
	link := &Approver{conn: conn, who: who, signedIn: signedIn}
	d.mu.Lock()
	d.Links[link] = struct{}{}
	d.mu.Unlock()
	go d.read(link)
}

func (d *ApprovalDesk) read(link *Approver) {
	defer func() {
		d.mu.Lock()
		delete(d.Links, link)
		d.mu.Unlock()
	}()
	reader := bufio.NewReader(link.conn)
	for {
		kind, body, err := ReadMessage(reader)
		if err != nil {
			return
		}
		if kind != ReplyOK {
			continue
		}
		var answer ApproveReply
		if json.Unmarshal(body, &answer) != nil {
			continue
		}
		d.mu.Lock()
		waiting, q := d.Waiting[answer.ID], d.Asked[answer.ID]
		d.mu.Unlock()
		// Answered by somebody else already, or answered after the wait ran out,
		// or with an answer the question did not offer. None is a window saying
		// the question ran out there.
		switch {
		case waiting == nil:
			continue
		case answer.Choice != wire.ChoiceNone && !q.Takes(answer.Choice):
			continue
		}
		select {
		case waiting <- Given{said: answer.Choice, by: link.who}:
		default:
		}
	}
}

func (d *ApprovalDesk) everybody() []*Approver {
	d.mu.Lock()
	defer d.mu.Unlock()
	all := make([]*Approver, 0, len(d.Links))
	for link := range d.Links {
		all = append(all, link)
	}
	return all
}

func (link *Approver) say(kind byte, body []byte) {
	link.writing.Lock()
	defer link.writing.Unlock()
	// A window that stopped reading holds this write LinkLimit at most, and
	// every write queued behind it no longer.
	link.conn.SetWriteDeadline(time.Now().Add(LinkLimit))
	defer link.conn.SetWriteDeadline(time.Time{})
	WriteMessage(link.conn, kind, body)
}

// Ask puts one question to every window that can be asked, and answers with
// the first answer given and who gave it. A connection is asked only of
// sessions somebody is signed in to. With no window to ask, asked is false and
// the answer is that nobody is there to give one. Its wait is fixed when it is
// asked, since whoever asked waits for it no longer; the windows run out with
// it, and this a moment after, for a window's word that it ran out to arrive.
// questions numbers each question, so an answer is matched to its own.
var questions atomic.Uint64

func (d *ApprovalDesk) Ask(q wire.Question, wait time.Duration, gone <-chan struct{}) (said wire.Choice, by string, asked bool) {
	everybody := d.everybody()
	if q.Connecting() {
		everybody = slices.DeleteFunc(everybody, func(link *Approver) bool { return !link.signedIn })
	}
	if len(everybody) == 0 {
		return wire.ChoiceNobody, "", false
	}
	id := strconv.FormatUint(questions.Add(1), 10)
	body, err := json.Marshal(ApproveAsk{ID: id, Question: q, WaitMS: int(wait / time.Millisecond)})
	if err != nil {
		return wire.ChoiceNone, "", true
	}

	answers := make(chan Given, len(everybody))
	limit := wait + deskSlack
	d.mu.Lock()
	d.Waiting[id] = answers
	d.Asked[id] = q
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.Waiting, id)
		delete(d.Asked, id)
		d.mu.Unlock()
		// Whatever the answer was, every other window can put the question away.
		if gone, err := json.Marshal(ApproveWithdraw{ID: id}); err == nil {
			for _, link := range everybody {
				go link.say(AskWithdraw, gone)
			}
		}
	}()

	for _, link := range everybody {
		go link.say(AskApprove, body)
	}
	// The windows run out with the wait and answer nothing, so the wait running
	// out here is no answer, as it is there; and whoever asked going first puts
	// the question away everywhere.
	select {
	case answer := <-answers:
		return answer.said, answer.by, true
	case <-gone:
		return wire.ChoiceNone, "", true
	case <-time.After(limit):
		return wire.ChoiceNone, "", true
	}
}

// deskSlack is time on top of a question's wait, for a
// window's word that it ran out to cross the link.
const deskSlack = 5 * time.Second
