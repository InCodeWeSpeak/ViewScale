package window_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"slices"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
)

// testBar is a bar with no window behind it, which notes what it would have
// told one: true for a question come to the front.
func testBar() (*window.QuestionBar, *[]bool) {
	told := &[]bool{}
	return &window.QuestionBar{Notify: func(arrived bool) { *told = append(*told, arrived) }}, told
}

// shownOn is the question a bar shows.
func shownOn(b *window.QuestionBar) *window.BarAsk {
	a, _, _ := b.First()
	return a
}

// settled makes a question old enough to take a click.
func settled(a *window.BarAsk) *window.BarAsk {
	a.UpAt = time.Now().Add(-time.Second)
	return a
}

func answerOf(t *testing.T, a *window.BarAsk) wire.Choice {
	t.Helper()
	select {
	case said := <-a.Said:
		return said
	default:
		t.Fatal("no answer")
		return wire.ChoiceNone
	}
}

var (
	command    = wire.Question{Kind: wire.KindCommands, Who: "Maya <maya@example.com>", Offers: wire.OffersAllow}
	connection = wire.Question{Kind: wire.KindConnect, Who: "Maya <maya@example.com>", Offers: wire.OffersAllow}
)

// Several questions at once: the oldest is shown, and the next only once it
// is answered, and it comes forward then as the first one did.
func TestBarShowsTheOldestFirst(t *testing.T) {
	b, told := testBar()
	first := b.Put("1", command, time.Minute)
	second := b.Put("2", connection, time.Minute)
	if shownOn(b) != first {
		t.Fatal("the first question asked is not the one shown")
	}
	if !b.Answer(settled(first), wire.ChoiceAlways) {
		t.Fatal("an answer to the question shown was not taken")
	}
	if said := answerOf(t, first); said != wire.ChoiceAlways {
		t.Fatalf("answered %q", said)
	}
	if shownOn(b) != second {
		t.Fatal("the next question did not come up")
	}
	if want := []bool{true, false, true}; !slices.Equal(*told, want) {
		t.Fatalf("the window was told %v, want %v", *told, want)
	}
	// A button for a question no longer shown answers nothing.
	if b.Answer(first, wire.ChoiceAllow) {
		t.Fatal("an answered question took a second answer")
	}
}

// A question answered somewhere else, or no longer waited on, leaves the bar
// unanswered, whether it is shown or still in line.
func TestBarWithdraw(t *testing.T) {
	b, _ := testBar()
	first := b.Put("1", command, time.Minute)
	second := b.Put("2", command, time.Minute)
	third := b.Put("3", command, time.Minute)
	b.Withdraw("2")
	if said := answerOf(t, second); said != wire.ChoiceNone {
		t.Fatalf("withdrawn, it answered %q", said)
	}
	b.Withdraw("1")
	if said := answerOf(t, first); said != wire.ChoiceNone {
		t.Fatalf("withdrawn, it answered %q", said)
	}
	if shownOn(b) != third {
		t.Fatal("the last question left is not shown")
	}
	b.Withdraw("unknown")
	if shownOn(b) != third {
		t.Fatal("withdrawing nothing took a question")
	}
}

// Closing the window answers the question shown Deny, at once, and leaves the
// next one to come up.
func TestBarClosedIsDeny(t *testing.T) {
	b, _ := testBar()
	first := b.Put("1", command, time.Minute)
	second := b.Put("2", command, time.Minute)
	b.Closed(first)
	if said := answerOf(t, first); said != wire.ChoiceDeny {
		t.Fatalf("closed, it answered %q", said)
	}
	if shownOn(b) != second {
		t.Fatal("the next question did not come up")
	}
	b.Closed(nil)
}

// A click as a question comes up is not an answer to it: it was aimed at what
// was there before.
func TestBarTakesNoHastyClick(t *testing.T) {
	b, _ := testBar()
	a := b.Put("1", command, time.Minute)
	if b.Answer(a, wire.ChoiceAllow) {
		t.Fatal("a click as the question came up answered it")
	}
	if shownOn(b) != a {
		t.Fatal("the question went")
	}
}

// A question that runs out leaves the bar with no answer, and the one waiting
// on it hears none.
func TestBarRunsOut(t *testing.T) {
	b, _ := testBar()
	a := b.Put("1", command, 10*time.Millisecond)
	if said := b.Wait(a, nil); said != wire.ChoiceNone {
		t.Fatalf("ran out, it answered %q", said)
	}
	if shownOn(b) != nil {
		t.Fatal("a question that ran out is still shown")
	}
	queued := b.Put("2", command, time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	b.Expire()
	if said := answerOf(t, queued); said != wire.ChoiceNone {
		t.Fatalf("expired, it answered %q", said)
	}
}

// Every question's wait runs from when it was asked, shown or not: whoever
// asked waits no longer.
func TestBarWaitRunsFromAsking(t *testing.T) {
	b, _ := testBar()
	first := b.Put("1", command, time.Minute)
	queued := b.Put("2", command, 20*time.Millisecond)
	door := b.Put("3", connection, 20*time.Millisecond)
	time.Sleep(40 * time.Millisecond)
	b.Expire()
	for _, a := range []*window.BarAsk{queued, door} {
		if said := answerOf(t, a); said != wire.ChoiceNone {
			t.Fatalf("a question that ran out in line answered %q", said)
		}
	}
	if shownOn(b) != first {
		t.Fatal("the question still waiting is not shown")
	}
}

// A card's buttons are the answers its question offers, Deny first, and each
// button gives the answer under it.
func TestCardButtonsAreTheOffers(t *testing.T) {
	screen := wire.Question{Kind: wire.KindScreenView, Offers: []wire.Choice{wire.ChoiceDeny, wire.ChoiceView, wire.ChoiceControl}}
	if got := window.CardButtons(screen); !slices.Equal(got, []string{"Deny", "View", "View and Control"}) {
		t.Fatalf("buttons %v", got)
	}
	if got := window.CardButtons(command); !slices.Equal(got, []string{"Deny", "Allow"}) {
		t.Fatalf("buttons %v", got)
	}
	if window.CardAnswer(connection, 1) != wire.ChoiceAllow || window.CardAnswer(connection, 2) != wire.ChoiceNone {
		t.Fatal("a connection's second button is not Allow, or it has a third")
	}
}

// The countdown says minutes and seconds, the whole wait at first.
func TestRemaining(t *testing.T) {
	if got := window.Remaining(time.Now().Add(30 * time.Second)); got != "0:30" {
		t.Fatalf("got %q", got)
	}
	if got := window.Remaining(time.Now().Add(-time.Second)); got != "0:00" {
		t.Fatalf("got %q", got)
	}
}
