package bridge_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// helperAnswers stands in for the helper in a signed-in session: it reads one
// request off the link and gives the reply it is told to.
func helperAnswers(t *testing.T, kind byte, body []byte) net.Conn {
	t.Helper()
	service, helper := net.Pipe()
	go func() {
		defer helper.Close()
		_, id, _, err := bridge.ReadFrame(helper)
		if err != nil {
			return
		}
		bridge.WriteFrame(helper, kind, id, body)
	}()
	t.Cleanup(func() { service.Close() })
	return service
}

// testTurn is the one turn at a link a test holds.
var testTurn sync.Mutex

// An error the helper sends is the same sentinel on the service's side
// whenever the service tells it apart, by its code: the same words without
// the code are not it, and other words with the code are, so rewording one
// changes nothing.
func TestLinkErrorsAreSentinels(t *testing.T) {
	for _, known := range []error{bridge.ErrNotDrawn, bridge.ErrAccessLost, bridge.ErrInputBlocked, bridge.ErrNoSound} {
		_, err := bridge.ExchangeWithin(&testTurn, helperAnswers(t, bridge.ReplyError, bridge.ErrorBody(known)), bridge.AskNext, []byte("{}"), 0)
		if !errors.Is(err, known) {
			t.Fatalf("%q came back as %v, not its sentinel", known.Error(), err)
		}
		if err.Error() != known.Error() {
			t.Fatalf("%q came back saying %q", known.Error(), err.Error())
		}
		reworded := bridge.ErrorBody(wire.Coded(wire.CodeOf(known), "Put another way."))
		if _, err := bridge.ExchangeWithin(&testTurn, helperAnswers(t, bridge.ReplyError, reworded), bridge.AskNext, []byte("{}"), 0); !errors.Is(err, known) {
			t.Fatalf("%q reworded came back as %v, not its sentinel", known.Error(), err)
		}
		if _, err := bridge.ExchangeWithin(&testTurn, helperAnswers(t, bridge.ReplyError, []byte(known.Error())), bridge.AskNext, []byte("{}"), 0); errors.Is(err, known) {
			t.Fatalf("%q without its code was taken for its sentinel", known.Error())
		}
	}
	_, err := bridge.ExchangeWithin(&testTurn, helperAnswers(t, bridge.ReplyError, []byte("Screen capture failed.")), bridge.AskNext, []byte("{}"), 0)
	if err == nil || err.Error() != "Screen capture failed." {
		t.Fatalf("other words came back as %v", err)
	}
}

// The helper's end of a link answers each ask with what its handler said, as
// words when that was an error, and says nothing to an ask the link does not
// take.
func TestServeLinkAnswers(t *testing.T) {
	service, helper := net.Pipe()
	t.Cleanup(func() { service.Close() })
	go bridge.Serve(helper, func(kind byte, body []byte) ([]byte, error) {
		switch kind {
		case bridge.AskOpen:
			return append([]byte("got "), body...), nil
		case bridge.AskNext:
			return nil, bridge.ErrNotDrawn
		}
		return nil, bridge.ErrNotAsked
	})
	if answer, err := bridge.ExchangeWithin(&testTurn, service, bridge.AskOpen, []byte("this"), 0); err != nil || string(answer) != "got this" {
		t.Fatalf("answered %q, %v", answer, err)
	}
	// Nothing comes back to this one, so the next reply is the next ask's. Each
	// carries something: a pipe holds an empty write until it is read, which
	// a link to the helper does not.
	if err := bridge.WriteMessage(service, bridge.AskClose, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.ExchangeWithin(&testTurn, service, bridge.AskNext, []byte("{}"), 0); !errors.Is(err, bridge.ErrNotDrawn) {
		t.Fatalf("an error came back as %v", err)
	}
}

// An exchange the copy does not answer in time fails, and closes the link
// rather than leave the answer to be read as the next ask's.
func TestExchangeLimitedAndLinkClosed(t *testing.T) {
	service, helper := net.Pipe()
	defer helper.Close()
	go io.Copy(io.Discard, helper)
	var turn sync.Mutex
	began := time.Now()
	if _, err := bridge.ExchangeWithin(&turn, service, bridge.AskNext, nil, 100*time.Millisecond-bridge.LinkLimit); err == nil {
		t.Fatal("answered")
	}
	if waited := time.Since(began); waited > 2*time.Second {
		t.Fatalf("waited %v", waited)
	}
	if _, err := service.Write([]byte{0}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("the link is still open: %v", err)
	}
}

// An answer carrying another ask's id is not taken for this ask's: the
// exchange fails and the link closes, rather than every answer after it
// landing on the wrong ask.
func TestCrossedAnswerClosesTheLink(t *testing.T) {
	service, helper := net.Pipe()
	defer helper.Close()
	go func() {
		_, id, _, err := bridge.ReadFrame(helper)
		if err != nil {
			return
		}
		bridge.WriteFrame(helper, bridge.ReplyOK, id+1, []byte("not yours"))
	}()
	if answer, err := bridge.ExchangeWithin(&testTurn, service, bridge.AskNext, nil, 0); err == nil {
		t.Fatalf("a crossed answer was taken: %q", answer)
	}
	if _, err := service.Write([]byte{0}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("the link is still open: %v", err)
	}
}
