package device_test

import (
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"sync/atomic"
	"testing"
	"time"
)

// countingInjector counts its Closes.
type countingInjector struct{ closed atomic.Int32 }

func (i *countingInjector) Inject([]wire.InputEvent) error { return nil }

func (i *countingInjector) Close() { i.closed.Add(1) }

// A channel's pointer and keyboard are closed when control is withdrawn, and
// when the channel closes, once each.
func TestInjectorClosedWithControlAndChannel(t *testing.T) {
	d, _ := askingDaemon(false, wire.PolicyForDevice{AgentConnect: wire.LevelAllow})
	for _, id := range []string{"a", "b"} {
		if err := opened(t, openAside(d, opening(t, id, wire.AudienceAgent, "usr_maya"))); err != nil {
			t.Fatal(err)
		}
	}
	a, b := &countingInjector{}, &countingInjector{}
	d.Channel("a").Side(wire.AudienceAgent).Seat().Hold(a)
	d.Channel("b").Side(wire.AudienceAgent).Seat().Hold(b)

	d.Viewing().Withdraw(d.Channel("a").Side(wire.AudienceAgent).Seat())
	if a.closed.Load() != 1 {
		t.Fatalf("withdrawn: closed %d times", a.closed.Load())
	}
	d.CloseChannel("a", nil)
	d.CloseChannel("b", nil)
	d.CloseChannel("b", nil)
	waitFor(t, "b closed", func() bool { return b.closed.Load() == 1 })
	time.Sleep(20 * time.Millisecond)
	if a.closed.Load() != 1 || b.closed.Load() != 1 {
		t.Fatalf("closed %d and %d times", a.closed.Load(), b.closed.Load())
	}
}

// A panic in one channel's work closes that channel, and every other channel
// and the Device go on.
func TestPanicClosesOnlyItsChannel(t *testing.T) {
	d, _ := askingDaemon(false, wire.PolicyForDevice{AgentConnect: wire.LevelAllow})
	for _, id := range []string{"a", "b"} {
		if err := opened(t, openAside(d, opening(t, id, wire.AudienceAgent, "usr_maya"))); err != nil {
			t.Fatal(err)
		}
	}
	// a's reply to a ping is sent on a sender it no longer has, which panics
	// in its worker.
	a := d.Channel("a")
	a.Lanes.Close()
	a.Lanes = nil
	raw, err := json.Marshal(wire.ChannelMessage{ID: json.RawMessage(`1`), Method: "channel.ping", Params: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	d.Heard(a, append([]byte{wire.FrameMessage}, raw...))
	waitFor(t, "a closed", func() bool { return d.Channel("a") == nil })
	if d.Channel("b") == nil {
		t.Fatal("b closed with a")
	}
	// The pion callbacks and the readers are held to the same.
	d.Safely(d.Channel("b"), func() { panic("again") })
	waitFor(t, "b closed", func() bool { return d.Channel("b") == nil })
	d.Safely(nil, func() { panic("nobody's") })
}
