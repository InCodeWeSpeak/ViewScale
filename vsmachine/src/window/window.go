package window

import (
	"context"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
)

// ---- the window on the computer ---- One window holds the conversation and
// the questions put to whoever is at the computer, on Windows and on Linux
// alike. From the top: who is connected, a question as a card while one
// waits, the conversation, a line saying something stands allowed for the session, and the
// box to type in. What it shows is kept here; each system draws it its own way
// (chat_windows.go, chat_linux.go), as TheChatWindow, to the same design.

const chatPollEvery = 2 * time.Second

// WatchChat is the loop in the copy drawing the window, until ctx ends: ask,
// and hand the window what came back.
func WatchChat(ctx context.Context) {
	every := time.NewTicker(chatPollEvery)
	defer every.Stop()
	for {
		if reply, ok := chatAsk(bridge.AskChatPoll, bridge.ChatPollAsk{}); ok {
			TheChatWindow.took(reply)
		}
		select {
		case <-ctx.Done():
			return
		case <-every.C:
		}
	}
}

// lineKind is what a line in the window is drawn as.
type lineKind int

const (
	// Said by somebody else, on the left with their name over it.
	lineTheirs lineKind = iota
	// Said at this computer, on the right in the accent colour.
	lineMine
	// ViewScale's own, centred and grey: who joined, a file put here.
	lineSystem
	// What was decided about a command, in a box with a mark.
	lineOutcome
	// The day the lines under it were said, where they cross a day.
	lineDay
)

// chatLine is one line as the window draws it.
type chatLine struct {
	kind lineKind
	at   time.Time
	// who said it, over a line somebody else said; agent draws the name in the
	// agent's colour.
	who   string
	agent bool
	text  string
	// An outcome: ok for one that let the command run, and the command.
	ok      bool
	command string
	// A join line: everybody it is about, one line for people who arrived
	// together.
	joined []string
}

// The most lines the window keeps; the oldest go first.
const chatKept = 500

// People who join this close together share one line.
const joinTogether = 30 * time.Second

// conversation is what the window shows: what was said since it was last
// closed, oldest first, who is on the Device, and whether an Allow for
// session stands. version counts the changes to the lines, so a window
// redraws them only when they changed.
type conversation struct {
	mu      sync.Mutex
	lines   []chatLine
	people  []wire.PresentOn
	allowed bool
	version int
}

// news is what one answer from the service brought: changed is anything to
// draw, spoken a line somebody said, and chime a line said by somebody else
// or somebody joining, which the window sounds for.
type news struct{ changed, spoken, chime bool }

// take is one answer from the service: what has been said since the last ask,
// and nothing before it.
func (c *conversation) take(reply bridge.ChatReply) news {
	c.mu.Lock()
	defer c.mu.Unlock()
	var n news
	for _, m := range reply.Messages {
		switch {
		case m.Side == chat.FromPerson || m.Side == chat.FromAgent:
			n.spoken, n.chime = true, true
		case m.Side == chat.FromDevice:
			n.spoken = true
		case m.Joined != "":
			n.chime = true
		}
		c.add(m)
	}
	n.changed = len(reply.Messages) > 0 || reply.Allowed != c.allowed || !slices.Equal(reply.People, c.people)
	c.people, c.allowed = reply.People, reply.Allowed
	if len(reply.Messages) > 0 {
		if len(c.lines) > chatKept {
			c.lines = c.lines[len(c.lines)-chatKept:]
		}
		c.version++
	}
	return n
}

// add is one message as a line. The lock is held.
func (c *conversation) add(m wire.ChatMessage) {
	at := time.Unix(m.At, 0)
	switch {
	case m.Joined != "":
		c.joined(m.Joined, at)
	case m.Outcome != "":
		c.lines = append(c.lines, chatLine{kind: lineOutcome, at: at, text: outcomeLabel(m), ok: m.Outcome == "ok", command: m.Command})
	case m.Side == chat.FromSystem:
		c.lines = append(c.lines, chatLine{kind: lineSystem, at: at, text: m.Text})
	case m.Side == chat.FromDevice:
		c.lines = append(c.lines, chatLine{kind: lineMine, at: at, text: m.Text})
	default:
		c.lines = append(c.lines, chatLine{kind: lineTheirs, at: at, who: chatName(m), agent: m.Side == chat.FromAgent, text: m.Text})
	}
}

// joined keeps one line for each person who joined, the latest: an earlier
// one is taken out, and somebody arriving just after the last line, itself a
// join, goes on that line. The lock is held.
func (c *conversation) joined(who string, at time.Time) {
	for i := len(c.lines) - 1; i >= 0; i-- {
		l := &c.lines[i]
		if l.kind != lineSystem || !slices.Contains(l.joined, who) {
			continue
		}
		l.joined = slices.DeleteFunc(l.joined, func(name string) bool { return name == who })
		if len(l.joined) == 0 {
			c.lines = slices.Delete(c.lines, i, i+1)
		} else {
			l.text = joinedLine(l.joined)
		}
	}
	if n := len(c.lines); n > 0 {
		last := &c.lines[n-1]
		if last.kind == lineSystem && len(last.joined) > 0 && at.Sub(last.at) <= joinTogether {
			last.joined = append(last.joined, who)
			last.text, last.at = joinedLine(last.joined), at
			return
		}
	}
	c.lines = append(c.lines, chatLine{kind: lineSystem, at: at, joined: []string{who}, text: joinedLine([]string{who})})
}

// clear is the window closed: closing it ends the conversation.
func (c *conversation) clear() {
	c.mu.Lock()
	c.lines = nil
	c.version++
	c.mu.Unlock()
}

// now is what there is to draw: the lines with a line for each day they cross,
// who is on the Device, whether anything allowed for the session stands, and the version.
func (c *conversation) now() (lines []chatLine, people []wire.PresentOn, allowed bool, version int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	day := ""
	for _, l := range c.lines {
		if d := dayOf(l.at); d != day {
			day = d
			lines = append(lines, chatLine{kind: lineDay, at: l.at, text: d})
		}
		lines = append(lines, l)
	}
	return lines, slices.Clone(c.people), c.allowed, c.version
}

// present is who is on the Device, as the service last said.
func (c *conversation) present() []wire.PresentOn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.people)
}

// anybody is whether anybody is on the Device to be said anything to.
func (c *conversation) anybody() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.people) > 0
}

// dayOf names the day a line was said, as the line over it says it.
func dayOf(at time.Time) string {
	now := time.Now()
	y1, m1, d1 := at.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return "Today"
	case at.AddDate(0, 0, 1).Format("2006-01-02") == now.Format("2006-01-02"):
		return "Yesterday"
	}
	return at.Format("Monday 2 January")
}

// clock is a line's time, small under it.
func clock(at time.Time) string { return at.Format("3:04 PM") }

// joinedLine is one line for everybody it names: "Ana Ruiz, Sam Lee and Priya
// Shah joined."
func joinedLine(names []string) string { return listed(names) + " joined." }

func listed(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// outcomeLabel is an outcome line's words before its command: the line as the
// service wrote it, less the command.
func outcomeLabel(m wire.ChatMessage) string {
	label, _, _ := strings.Cut(m.Text, ":")
	return label + ":"
}

// transcript is the conversation as text, for Copy: the time, then who, then
// what, one line each. newline is the clipboard's own.
func transcript(lines []chatLine, newline string) string {
	var b strings.Builder
	for _, l := range lines {
		if l.kind == lineDay {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(newline)
		}
		b.WriteString(clock(l.at))
		b.WriteString("  ")
		switch l.kind {
		case lineTheirs:
			b.WriteString(l.who + ": ")
		case lineMine:
			b.WriteString("You: ")
		case lineOutcome:
			b.WriteString(l.text + " ")
			b.WriteString(audit.OneLine(l.command, 1<<20))
			continue
		}
		b.WriteString(l.text)
	}
	return b.String()
}

// chatName is who said it, from the point of view of the desk it is drawn on.
// An agent's line is its person's agent's.
func chatName(m wire.ChatMessage) string {
	switch {
	case m.Side == chat.FromDevice && m.Who == "":
		return "You"
	case m.Side == chat.FromAgent && m.Who != "":
		return m.Who + "'s agent"
	case m.Who != "":
		return m.Who
	case m.Side == chat.FromAgent:
		return "An agent"
	}
	return "Somebody"
}

// ---- who is connected ---- The strip across the window's top.

// presentName is one entry's name: the person's, or their agent's when only
// the agent is here.
func presentName(p wire.PresentOn) string {
	if p.Person || !p.Agent {
		return p.Name
	}
	return p.Name + "'s agent"
}

// stripName is the strip's line in bold: the one person, or the first and a
// count of the rest.
func stripName(people []wire.PresentOn) string {
	switch len(people) {
	case 0:
		return "Nobody connected."
	case 1:
		return presentName(people[0])
	case 2:
		return presentName(people[0]) + " and 1 other"
	}
	return presentName(people[0]) + " and " + strconv.Itoa(len(people)-1) + " others"
}

// connectedLine is the state under a name.
const connectedLine = "Connected."

// nobodyLine is the grey line under "Nobody connected.": who can connect, and
// for how long.
func nobodyLine(temporary bool) string {
	if temporary {
		return "ViewScale can connect while this window is open."
	}
	return "ViewScale can connect while this computer is on."
}

// trayState is the tray menu's second line.
func trayState(people []wire.PresentOn) string {
	switch len(people) {
	case 0:
		return "Nobody connected."
	case 1:
		return presentName(people[0]) + " is connected."
	}
	return stripName(people) + " are connected."
}

// initials are the letters on a face: the first of the first and last words,
// or the first two of one word.
func initials(name string) string {
	name, _, _ = strings.Cut(name, "@")
	words := strings.FieldsFunc(name, func(r rune) bool { return r == ' ' || r == '.' || r == '_' || r == '-' })
	var letters []rune
	switch {
	case len(words) == 0:
		return "?"
	case len(words) == 1:
		letters = []rune(words[0])
		if len(letters) > 2 {
			letters = letters[:2]
		}
	default:
		letters = []rune{[]rune(words[0])[0], []rune(words[len(words)-1])[0]}
	}
	return strings.ToUpper(string(letters))
}

// agentFace is the letters on an agent's face.
const agentFace = "AI"

// ---- the question card ---- The questions put to the window and not yet
// answered, oldest first. The card shows the first, with the time it has
// left and its buttons -- the answers it offers, Deny first: a connection's
// and the files' Allow, a command's Allow and Always Allow, the screen's View
// and View and Control -- and the next when that one is answered, withdrawn
// or runs out. Closing the window answers the one shown Deny.

// How long a question takes no click after it comes up, so a double click on
// one answer, or a click aimed at the question before it, does not answer it.
const barSettle = 500 * time.Millisecond

// BarAsk is one question in line. Nothing in it changes once it is put, but
// upAt, which only the line touches, under its lock.
type BarAsk struct {
	// The service's id for it; empty for one asked in this process.
	id   string
	q    wire.Question
	wait time.Duration
	// When it runs out: fixed when it is asked, since whoever asked waits no
	// longer. The Device asks one question at a time, so it is shown at once.
	deadline time.Time
	// When it came to the front of the line, which is when the card shows it.
	UpAt time.Time
	// Closed as it comes to the front.
	shown chan struct{}
	// The one answer, sent once.
	Said chan wire.Choice
}

type QuestionBar struct {
	mu   sync.Mutex
	line []*BarAsk
	// notify tells the window the line changed: arrived is a question that was
	// not shown before coming to the front, which brings the window forward.
	Notify func(arrived bool)
}

var theBar = &QuestionBar{}

// The window is told from init, since drawing the card reads theBar.
func init() { theBar.Notify = func(arrived bool) { TheChatWindow.questioned(arrived) } }

// change makes one edit to the line, and tells the window when it changed
// anything.
func (b *QuestionBar) change(edit func() bool) {
	b.mu.Lock()
	before := b.front()
	changed := edit()
	after := b.front()
	arrived := after != nil && after != before
	if arrived {
		after.UpAt = time.Now()
		close(after.shown)
	}
	b.mu.Unlock()
	if changed && b.Notify != nil {
		b.Notify(arrived)
	}
}

// front is the question shown, nil for none. The lock is held.
func (b *QuestionBar) front() *BarAsk {
	if len(b.line) == 0 {
		return nil
	}
	return b.line[0]
}

// First is the question the card shows now, nil for none, with when it runs
// out and how many wait behind it.
func (b *QuestionBar) First() (a *BarAsk, deadline time.Time, behind int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a = b.front()
	if a == nil {
		return nil, time.Time{}, 0
	}
	return a, a.deadline, len(b.line) - 1
}

func (b *QuestionBar) deadlineOf(a *BarAsk) time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return a.deadline
}

// Put adds a question at the back of the line, to wait as long as wait from
// now.
func (b *QuestionBar) Put(id string, q wire.Question, wait time.Duration) *BarAsk {
	a := &BarAsk{id: id, q: q, wait: wait, deadline: time.Now().Add(wait), shown: make(chan struct{}), Said: make(chan wire.Choice, 1)}
	b.change(func() bool {
		b.line = append(b.line, a)
		return true
	})
	return a
}

// settle takes a question out of line with its answer, and answers whether it
// was still waiting for one.
func (b *QuestionBar) settle(a *BarAsk, said wire.Choice) bool {
	found := false
	b.change(func() bool {
		if i := slices.Index(b.line, a); i >= 0 {
			b.line = slices.Delete(b.line, i, i+1)
			found = true
		}
		return found
	})
	if found {
		a.Said <- said
	}
	return found
}

// Answer is a button on the card, for the question it showed: taken while that
// question is still the one shown and has been up long enough to be read.
func (b *QuestionBar) Answer(a *BarAsk, said wire.Choice) bool {
	b.mu.Lock()
	ready := a != nil && b.front() == a && time.Since(a.UpAt) >= barSettle
	b.mu.Unlock()
	return ready && b.settle(a, said)
}

// Closed is the window closed while it showed a: Deny, as the close box on
// the prompt it replaced was.
func (b *QuestionBar) Closed(a *BarAsk) {
	if a != nil {
		b.settle(a, wire.ChoiceDeny)
	}
}

// Withdraw takes out the question the service has had an answer to from
// somewhere else, or has stopped waiting on.
func (b *QuestionBar) Withdraw(id string) {
	for _, a := range b.matching(func(a *BarAsk) bool { return a.id == id }) {
		b.settle(a, wire.ChoiceNone)
	}
}

// withdrawAll takes every question out, unanswered.
func (b *QuestionBar) withdrawAll() {
	for _, a := range b.matching(func(*BarAsk) bool { return true }) {
		b.settle(a, wire.ChoiceNone)
	}
}

// Expire takes out every question whose wait has run out, unanswered. The
// window calls it as its countdown ticks.
func (b *QuestionBar) Expire() {
	now := time.Now()
	for _, a := range b.matching(func(a *BarAsk) bool { return !a.deadline.IsZero() && !now.Before(a.deadline) }) {
		b.settle(a, wire.ChoiceNone)
	}
}

// matching is every question match picks; it is handed each under the lock.
func (b *QuestionBar) matching(match func(*BarAsk) bool) []*BarAsk {
	b.mu.Lock()
	defer b.mu.Unlock()
	var found []*BarAsk
	for _, a := range b.line {
		if match(a) {
			found = append(found, a)
		}
	}
	return found
}

// Wait blocks for a question's answer: none when its wait runs out or gone
// closes first, and the question leaves the line either way.
func (b *QuestionBar) Wait(a *BarAsk, gone <-chan struct{}) wire.Choice {
	timer := time.NewTimer(time.Until(b.deadlineOf(a)))
	defer timer.Stop()
	select {
	case said := <-a.Said:
		return said
	case <-timer.C:
	case <-gone:
	}
	b.settle(a, wire.ChoiceNone)
	// The question's one answer: none, or a button pressed as the wait ran out.
	return <-a.Said
}

// askHere is a question put to the window this process draws, for a Device
// running in somebody's own session.
func askHere(q wire.Question, wait time.Duration, gone <-chan struct{}) wire.Choice {
	return theBar.Wait(theBar.Put("", q, wait), gone)
}

// Remaining is the time a question has left, as the card says it: "0:23".
func Remaining(deadline time.Time) string {
	seconds := max(0, int((time.Until(deadline)+time.Second-1)/time.Second))
	pad := ""
	if seconds%60 < 10 {
		pad = "0"
	}
	return strconv.Itoa(seconds/60) + ":" + pad + strconv.Itoa(seconds%60)
}

// left is how much of a question's wait is left, from 1 down to 0, for the
// bar that drains with it.
func left(a *BarAsk, deadline time.Time) float64 {
	total := a.wait
	if total <= 0 {
		return 0
	}
	return min(1, max(0, float64(time.Until(deadline))/float64(total)))
}

// Under ten seconds the bar turns the attention colour.
const barLow = 10 * time.Second

// The card's words.

// cardTitle is the question in three words.
func cardTitle(q wire.Question) string {
	switch q.Kind {
	case wire.KindConnect:
		return "Let someone connect?"
	case wire.KindCommands:
		return "Use the Terminal?"
	case wire.KindScreenView:
		return "Share the screen?"
	case wire.KindScreenControl:
		return "Allow remote control?"
	case wire.KindFiles:
		return "Share files?"
	case wire.KindRoute:
		return "Connect through here?"
	}
	return "Allow this?"
}

// cardAsker is who is asking, by name and address, since a name is anybody's
// to change: an agent as its person's.
func cardAsker(q wire.Question) string {
	name := q.Who
	if name == "" {
		name = q.Name
	}
	switch {
	case q.Audience == wire.AudienceAgent && name != "":
		return name + "'s agent"
	case q.Audience == wire.AudienceAgent:
		return "An agent"
	case name != "":
		return name
	}
	return "Somebody"
}

// cardWants is the rest of the line after who is asking.
func cardWants(q wire.Question) string { return wants(q) }

// waitingBehind is the chip on a card with questions in line after it.
func waitingBehind(n int) string { return strconv.Itoa(n) + " more waiting" }

// The buttons, in the order they are drawn: the answers the question offers,
// Deny first. A card has room for three.
func CardButtons(q wire.Question) []string {
	labels := make([]string, 0, len(q.Offers))
	for _, offer := range q.Offers {
		labels = append(labels, offer.Label())
	}
	return labels
}

// CardAnswer is the answer the button at index i gives, none for a button the
// question has no answer for.
func CardAnswer(q wire.Question, i int) wire.Choice {
	if i < 0 || i >= len(q.Offers) {
		return wire.ChoiceNone
	}
	return q.Offers[i]
}

// The words of the rest of the window.
const (
	allowedBarLine = "Allowed for this session."
	stopAllowing   = "Stop allowing"
	noMessages     = "No messages."
	messageHint    = "Message"
	temporaryBadge = "Temporary session"
	endTitle       = "End the session?"
	consentTitle   = "Allow remote control?"
	consentFine    = "Closing the window ends it."
)

// consentBody is what the consent screen says is being allowed.
func consentBody() string {
	return "ViewScale can control this computer while this window is open."
}
