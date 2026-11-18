package lanes_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/seal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/direct"
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/tests/viewer"
)

// An app server that lets bulk through only when told to, and records what went in
// the order it went.
type gatedAppServer struct {
	mu   sync.Mutex
	got  [][]byte
	gate chan struct{}
}

func (g *gatedAppServer) send(sealed []byte, bulk bool) error {
	if bulk {
		<-g.gate
	}
	g.mu.Lock()
	g.got = append(g.got, append([]byte(nil), sealed...))
	g.mu.Unlock()
	return nil
}

func (g *gatedAppServer) sent() [][]byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([][]byte(nil), g.got...)
}

func noDirect() *direct.Direct { return nil }

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out")
}

// An interactive frame offered while bulk is waiting goes first, and a message
// sent after bulk by the same sender follows it.
func TestLanesInteractiveFirst(t *testing.T) {
	g := &gatedAppServer{gate: make(chan struct{})}
	l := lanes.NewLanes(nil, g.send, noDirect, lanes.NewAllowance())
	defer l.Close()

	done := make(chan struct{})
	go func() {
		l.Bulk([]byte("bulk-1"))
		l.Bulk([]byte("bulk-2"))
		l.SayAfter("files.sent", struct{}{})
		close(done)
	}()
	// bulk-1 is held at the gate; meanwhile something interactive arrives.
	time.Sleep(20 * time.Millisecond)
	l.Send([]byte("key"))
	waitFor(t, func() bool { return len(g.sent()) == 1 })
	if string(g.sent()[0]) != "key" {
		t.Fatalf("first out was %q", g.sent()[0])
	}
	for range 3 {
		g.gate <- struct{}{}
	}
	<-done
	waitFor(t, func() bool { return len(g.sent()) == 4 })
	got := g.sent()
	if string(got[1]) != "bulk-1" || string(got[2]) != "bulk-2" || !bytes.Contains(got[3], []byte("files.sent")) {
		t.Fatalf("order: %q", got)
	}
}

// The highest priority waiting is taken first, and those of one priority in
// the order they were put.
func TestQueueHighestFirstTiesInOrder(t *testing.T) {
	q := lanes.NewQueue[string]()
	for _, put := range []struct {
		priority int
		v        string
	}{{1, "bulk-a"}, {2, "key-a"}, {3, "ask-a"}, {1, "bulk-b"}, {2, "key-b"}, {3, "ask-b"}, {0, "low"}} {
		q.PutAt(put.priority, put.v)
	}
	if v, ok := q.GetFrom(2); !ok || v != "ask-a" {
		t.Fatalf("from 2 up: %q", v)
	}
	var got []string
	for {
		v, ok := q.Get()
		if !ok {
			break
		}
		got = append(got, v)
	}
	want := []string{"ask-b", "key-a", "key-b", "bulk-a", "bulk-b", "low"}
	if !slices.Equal(got, want) {
		t.Fatalf("taken %q, not %q", got, want)
	}
}

// Bulk waits once bulkQueue of it waits, and holds none of the allowance
// back from what goes ahead of it.
func TestLanesBulkHeldToItsShare(t *testing.T) {
	g := &gatedAppServer{gate: make(chan struct{})}
	l := lanes.NewLanes(nil, g.send, noDirect, lanes.NewAllowance())
	defer l.Close()
	var handed atomic.Int32
	go func() {
		for range 3 {
			if l.Bulk(make([]byte, 600<<10)) != nil {
				return
			}
			handed.Add(1)
		}
	}()
	time.Sleep(50 * time.Millisecond)
	if n := handed.Load(); n != 1 {
		t.Fatalf("%d bulk frames of 600 KiB handed over, past a share of 1 MiB", n)
	}
	l.Send([]byte("key"))
	waitFor(t, func() bool { return len(g.sent()) == 1 })
	for range 3 {
		g.gate <- struct{}{}
	}
	waitFor(t, func() bool { return len(g.sent()) == 4 })
}

// TrySend never waits: past the allowance the frame is not sent, and room
// given back lets the next one go. SayNow goes whatever the room.
func TestLanesTrySendNeverWaits(t *testing.T) {
	g := &gatedAppServer{gate: make(chan struct{})}
	allow := lanes.NewAllowance()
	l := lanes.NewLanes(nil, g.send, noDirect, allow)
	defer l.Close()
	allow.ForceOut(lanes.AllowanceBytes)
	if l.TrySend([]byte("picture")) {
		t.Fatal("a picture went past the allowance")
	}
	if err := l.SayNow("screen.started", struct{}{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(g.sent()) == 1 })
	allow.GiveOut(lanes.AllowanceBytes)
	if !l.TrySend([]byte("picture")) {
		t.Fatal("a picture with room was not sent")
	}
	waitFor(t, func() bool { return len(g.sent()) == 2 })
}

// The move onto a direct path keeps order: frames before the word go on the
// app server, the word follows them, and what comes after goes direct and is held
// at the far end until the word arrives.
func TestLanesSwitchKeepsOrder(t *testing.T) {
	toDevice := make(chan []byte, 64)
	viewerOpen, deviceOpen := make(chan struct{}, 1), make(chan struct{}, 1)
	viewer, offer, err := direct.OfferDirectOn(nil, direct.RouteAny, func([]byte) {}, func() { viewerOpen <- struct{}{} }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	device, answer, err := direct.AnswerDirect(offer, nil, func(f []byte) { toDevice <- f }, func() { deviceOpen <- struct{}{} }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	joined(t, viewer, device, answer)
	<-viewerOpen
	<-deviceOpen

	// The app server path is the device end's own delivery; the word, when it comes
	// through, is handed to Switched as the device would.
	var viaServer [][]byte
	var mu sync.Mutex
	appServer := func(sealed []byte, bulk bool) error {
		mu.Lock()
		viaServer = append(viaServer, sealed)
		mu.Unlock()
		if bytes.Contains(sealed, []byte("p2p.switched")) {
			device.Switched()
		}
		return nil
	}
	l := lanes.NewLanes(nil, appServer, func() *direct.Direct { return viewer }, lanes.NewAllowance())
	defer l.Close()
	l.Bulk([]byte("before"))
	if err := l.Switch(viewer); err != nil {
		t.Fatal(err)
	}
	waitFor(t, viewer.Sending)
	l.Bulk([]byte("after"))
	select {
	case f := <-toDevice:
		if string(f) != "after" {
			t.Fatalf("got %q direct", f)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("nothing arrived direct")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(viaServer) != 2 || string(viaServer[0]) != "before" || !bytes.Contains(viaServer[1], []byte("p2p.switched")) {
		t.Fatalf("app server path carried %q", viaServer)
	}
}

// DropBulk takes out the bulk still waiting that matches, gives its bytes back
// to the allowance, and leaves the rest to go in order.
func TestLanesDropBulk(t *testing.T) {
	g := &gatedAppServer{gate: make(chan struct{})}
	allow := lanes.NewAllowance()
	l := lanes.NewLanes(nil, g.send, noDirect, allow)
	defer l.Close()
	// The first is held at the gate; the rest wait in the queue behind it.
	l.Bulk(wire.Framed(wire.FrameFile, []byte("held")))
	waitFor(t, func() bool {
		l.Q.Mu.Lock()
		defer l.Q.Mu.Unlock()
		return len(l.Q.Items) <= lanes.PriorityBulk || len(l.Q.Items[lanes.PriorityBulk]) == 0
	})
	l.Bulk(wire.Framed(wire.FrameFile, []byte("one")))
	l.Bulk(wire.Framed(wire.FrameMessage, []byte("kept")))
	l.Bulk(wire.Framed(wire.FrameFile, []byte("two")))
	if n := l.DropBulk(func(p []byte) bool { return p[0] == wire.FrameFile }); n != 2 {
		t.Fatalf("dropped %d, want 2", n)
	}
	for range 2 {
		g.gate <- struct{}{}
	}
	waitFor(t, func() bool { return len(g.sent()) == 2 })
	if got := g.sent(); string(got[0][1:]) != "held" || string(got[1][1:]) != "kept" {
		t.Fatalf("sent %q", got)
	}
	waitFor(t, func() bool {
		allow.Mu.Lock()
		defer allow.Mu.Unlock()
		return allow.Out == 0
	})
}

// A call is numbered by the channel that makes it, and the Device's reply,
// opened by Receive, carries the same number with its result or its error.
// What the Device says unasked is a notification: a method and no number.
func TestCallAndReply(t *testing.T) {
	viewerKey, _ := ecdh.X25519().GenerateKey(rand.Reader)
	deviceKey, _ := ecdh.X25519().GenerateKey(rand.Reader)
	viewerKeys, err := seal.ChannelKeysFor(viewerKey, deviceKey.PublicKey().Bytes(), "c")
	if err != nil {
		t.Fatal(err)
	}
	deviceKeys, err := seal.ChannelKeysFor(deviceKey, viewerKey.PublicKey().Bytes(), "c")
	if err != nil {
		t.Fatal(err)
	}
	toDevice, toViewer := make(chan []byte, 8), make(chan []byte, 8)
	ch := &viewer.Channel{Keys: viewerKeys}
	ch.Lanes = lanes.NewLanes(viewerKeys.SealToDeviceBytes, func(sealed []byte, _ bool) error { toDevice <- sealed; return nil }, noDirect, lanes.NewAllowance())
	defer ch.Lanes.Close()
	device := lanes.NewLanes(deviceKeys.SealToViewerBytes, func(sealed []byte, _ bool) error { toViewer <- sealed; return nil }, noDirect, lanes.NewAllowance())
	defer device.Close()

	arrived := func() wire.Envelope {
		t.Helper()
		select {
		case sealed := <-toDevice:
			plain, err := deviceKeys.OpenFromViewerBytes(sealed)
			if err != nil || plain[0] != wire.FrameMessage {
				t.Fatalf("%q: %v", plain, err)
			}
			var e wire.Envelope
			if err := json.Unmarshal(plain[1:], &e); err != nil {
				t.Fatal(err)
			}
			return e
		case <-time.After(2 * time.Second):
			t.Fatal("nothing arrived")
		}
		return wire.Envelope{}
	}
	received := func() viewer.Incoming {
		t.Helper()
		select {
		case sealed := <-toViewer:
			in, err := ch.Receive(sealed)
			if err != nil {
				t.Fatal(err)
			}
			return in
		case <-time.After(2 * time.Second):
			t.Fatal("nothing came back")
		}
		return viewer.Incoming{}
	}

	for want := int64(1); want <= 2; want++ {
		id, err := ch.Call("files.list", wire.FilesListParams{Path: "C:\\"})
		if err != nil || id != want {
			t.Fatalf("call %d numbered %d: %v", want, id, err)
		}
		e := arrived()
		if e.JSONRPC != "2.0" || string(e.ID) != fmt.Sprint(want) || e.Method != "files.list" || !strings.Contains(string(e.Params), `"path":"C:\\"`) {
			t.Fatalf("arrived %+v", e)
		}
	}

	device.Answer(json.RawMessage(`1`), nil, nil)
	if in := received(); in.ID != 1 || in.Method != "" || string(in.Result) != `{}` || in.Error != nil {
		t.Fatalf("replied %+v", in)
	}
	device.Answer(json.RawMessage(`2`), nil, wire.RefusedBy(wire.Forbidden(wire.AudiencePerson, wire.KindFiles, wire.LevelOff)))
	if in := received(); in.ID != 2 || in.Result != nil || in.Error == nil || in.Error.Code != wire.CodeRefused || in.Error.Reason != wire.CodeNotAllowed || in.Error.Message != "Not allowed by Policy: person_files is off." {
		t.Fatalf("refused %+v", in)
	}
	device.Say("chat.said", map[string]string{"text": "hi"})
	if in := received(); in.ID != 0 || in.Method != "chat.said" || string(in.Params) != `{"text":"hi"}` || in.Result != nil || in.Error != nil {
		t.Fatalf("said %+v", in)
	}
}
