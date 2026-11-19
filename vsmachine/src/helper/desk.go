package helper

import (
	"encoding/json"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// ---- asking every window, and taking the first answer ---- A question from
// the computer's service goes to every window linked to it: on Windows the
// console's helper and a tray's copy in every other session somebody is signed
// in to, on Linux the copy for whoever is signed in on the seat. Whoever
// answers first answers for the computer, and the question is taken out of
// every other window.

// Approver is one window linked to the desk.
type Approver struct {
	conn *Conn
	// who is the account that answers from this window, as the log names it.
	who string
	// Whether somebody is signed in to the session, rather than its sign-in
	// screen being up: a connection is asked of nobody else.
	signedIn bool
}

type given struct {
	said wire.Choice
	by   string
}

type ApprovalDesk struct {
	mu    sync.Mutex
	links map[*Approver]struct{}
	// Every question out, by id: where its answer goes, and the question, whose
	// offers are the only answers taken for it.
	waiting map[string]chan given
	asked   map[string]wire.Question
}

var Desk = ApprovalDesk{links: map[*Approver]struct{}{}, waiting: map[string]chan given{}, asked: map[string]wire.Question{}}

// join takes a window until its connection closes.
func (d *ApprovalDesk) join(link *Approver) {
	d.mu.Lock()
	d.links[link] = struct{}{}
	d.mu.Unlock()
	go func() {
		<-link.conn.Done()
		d.mu.Lock()
		delete(d.links, link)
		d.mu.Unlock()
	}()
}

// answered is a window's answer. Answered by somebody else already, or after
// the wait ran out, or with an answer the question did not offer, it counts
// for nothing. None is a window saying the question ran out there.
func (d *ApprovalDesk) answered(link *Approver, answer ApproveReply) {
	d.mu.Lock()
	waiting, q := d.waiting[answer.ID], d.asked[answer.ID]
	d.mu.Unlock()
	if waiting == nil || answer.Choice != wire.ChoiceNone && !q.Takes(answer.Choice) {
		return
	}
	select {
	case waiting <- given{said: answer.Choice, by: link.who}:
	default:
	}
}

func (d *ApprovalDesk) everybody() []*Approver {
	d.mu.Lock()
	defer d.mu.Unlock()
	all := make([]*Approver, 0, len(d.links))
	for link := range d.links {
		all = append(all, link)
	}
	return all
}

// questions numbers each question, so an answer is matched to its own.
var questions atomic.Uint64

// Ask puts one question to every window that can be asked, and answers with
// the first answer given and who gave it. A connection is asked only of
// sessions somebody is signed in to. With no window to ask, asked is false and
// the answer is that nobody is there to give one. Its wait is fixed when it is
// asked, since whoever asked waits for it no longer; the windows run out with
// it, and this a moment after, for a window's word that it ran out to arrive.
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

	answers := make(chan given, len(everybody))
	d.mu.Lock()
	d.waiting[id] = answers
	d.asked[id] = q
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.waiting, id)
		delete(d.asked, id)
		d.mu.Unlock()
		// Whatever the answer was, every other window can put the question away.
		if gone, err := json.Marshal(ApproveWithdraw{ID: id}); err == nil {
			for _, link := range everybody {
				go link.conn.tell(tellWithdraw, gone)
			}
		}
	}()

	for _, link := range everybody {
		go link.conn.tell(tellApprove, body)
	}
	// The windows run out with the wait and answer nothing, so the wait running
	// out here is no answer, as it is there; and whoever asked going first puts
	// the question away everywhere.
	select {
	case answer := <-answers:
		return answer.said, answer.by, true
	case <-gone:
		return wire.ChoiceNone, "", true
	case <-time.After(wait + deskSlack):
		return wire.ChoiceNone, "", true
	}
}

// deskSlack is time on top of a question's wait, for a window's word that it
// ran out to cross.
const deskSlack = 5 * time.Second
