package bridge_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
)

// What the desk is asked.
var (
	deskCommand    = wire.Question{Kind: wire.KindCommands, Who: "Maya <maya@example.com>", Offers: wire.OffersAllow}
	deskConnection = wire.Question{Kind: wire.KindConnect, Who: "Maya <maya@example.com>", Offers: wire.OffersAllow}
)

// A window linked to the desk, as a pipe: what the service writes to it and
// what it answers.
func deskWindow(t *testing.T, d *bridge.ApprovalDesk, who string, signedIn bool) net.Conn {
	t.Helper()
	service, window := net.Pipe()
	t.Cleanup(func() { service.Close(); window.Close() })
	d.Join(service, who, signedIn)
	return window
}

func readAsk(t *testing.T, window net.Conn, want byte) []byte {
	t.Helper()
	window.SetReadDeadline(time.Now().Add(5 * time.Second))
	kind, body, err := bridge.ReadMessage(window)
	if err != nil || kind != want {
		t.Fatalf("read %d, %v; want %d", kind, err, want)
	}
	return body
}

// Every window is asked, the first answer is the computer's, and every window
// is told to put the question away -- the late answer counting for nothing.
func TestDeskTakesTheFirstAnswer(t *testing.T) {
	d := &bridge.ApprovalDesk{Links: map[*bridge.Approver]struct{}{}, Waiting: map[string]chan bridge.Given{}, Asked: map[string]wire.Question{}}
	amy := deskWindow(t, d, "amy", true)
	bo := deskWindow(t, d, "bo", true)
	type result struct {
		said  wire.Choice
		by    string
		asked bool
	}
	done := make(chan result, 1)
	go func() {
		said, by, asked := d.Ask(deskCommand, 5*time.Second, nil)
		done <- result{said, by, asked}
	}()
	var ids []string
	for _, conn := range []net.Conn{amy, bo} {
		var ask bridge.ApproveAsk
		if err := json.Unmarshal(readAsk(t, conn, bridge.AskApprove), &ask); err != nil {
			t.Fatal(err)
		}
		if ask.Command != deskCommand.Command {
			t.Fatalf("asked %q", ask.Command)
		}
		ids = append(ids, ask.ID)
	}
	if ids[0] != ids[1] {
		t.Fatal("one question went out under two ids")
	}
	reply := func(window net.Conn, said wire.Choice) {
		raw, _ := json.Marshal(bridge.ApproveReply{ID: ids[0], Choice: said})
		go bridge.WriteMessage(window, bridge.ReplyOK, raw)
	}
	reply(bo, wire.ChoiceAllow)
	got := <-done
	if got != (result{wire.ChoiceAllow, "bo", true}) {
		t.Fatalf("got %+v", got)
	}
	reply(amy, wire.ChoiceDeny)
	for _, window := range []net.Conn{amy, bo} {
		var gone bridge.ApproveWithdraw
		if err := json.Unmarshal(readAsk(t, window, bridge.AskWithdraw), &gone); err != nil || gone.ID != ids[0] {
			t.Fatalf("withdrew %q, %v", gone.ID, err)
		}
	}
}

// With no window to ask -- none linked, or only a sign-in screen for a
// connection -- nobody is asked, and Linux asks zenity instead.
func TestDeskWithNobodyLinked(t *testing.T) {
	d := &bridge.ApprovalDesk{Links: map[*bridge.Approver]struct{}{}, Waiting: map[string]chan bridge.Given{}, Asked: map[string]wire.Question{}}
	if said, _, asked := d.Ask(deskCommand, time.Second, nil); asked || said != wire.ChoiceNobody {
		t.Fatalf("with nobody linked: %q, asked %v", said, asked)
	}
	deskWindow(t, d, "session 1", false)
	if said, _, asked := d.Ask(deskConnection, time.Second, nil); asked || said != wire.ChoiceNobody {
		t.Fatalf("a connection at a sign-in screen: %q, asked %v", said, asked)
	}
}
