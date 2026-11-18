package lanes_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/direct"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

// A .local name is asked for only once the process says so, as the computer's
// service does: a temporary session never listens on 5353.
func TestLocalNamesOnlyWhenAsked(t *testing.T) {
	if mode := direct.MulticastDNS(); mode != ice.MulticastDNSModeDisabled {
		t.Fatalf("unasked, mDNS is %v", mode)
	}
	direct.AskLocalNames()
	defer direct.LocalNames.Store(false)
	if mode := direct.MulticastDNS(); mode != ice.MulticastDNSModeQueryOnly {
		t.Fatalf("asked, mDNS is %v", mode)
	}
}

// Each end's peer uses the list the app server handed it, as it arrives on the wire,
// and nothing else.
func TestPeerUsesItsList(t *testing.T) {
	for _, raw := range []string{
		`[{"urls":["stun:stun.cloudflare.com:3478"]}]`,
		`[]`,
	} {
		var given []wire.ICEServer
		if err := json.Unmarshal([]byte(raw), &given); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		pc, err := direct.NewPeer(given)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		got := pc.GetConfiguration().ICEServers
		pc.Close()
		if !reflect.DeepEqual(got, given) {
			t.Fatalf("given %s, the peer uses %v", raw, got)
		}
	}
}

// joined hands the answer to the viewer and each end's candidates straight to
// the other as they are found, as the app server path would carry them sealed.
func joined(t *testing.T, viewer, device *direct.Direct, answer string) {
	t.Helper()
	viewer.Trickle(device.Candidate)
	device.Trickle(viewer.Candidate)
	if err := viewer.Answered(answer); err != nil {
		t.Fatal(err)
	}
}

// opens waits for each of these to be told its end opened.
func opens(t *testing.T, wait time.Duration, open ...chan struct{}) {
	t.Helper()
	for _, o := range open {
		select {
		case <-o:
		case <-time.After(wait):
			t.Fatal("the direct path did not open")
		}
	}
}

// heard collects the candidates an end trickles.
type heard struct {
	mu   sync.Mutex
	said []string
}

func (h *heard) add(candidate string) {
	h.mu.Lock()
	h.said = append(h.said, candidate)
	h.mu.Unlock()
}

func (h *heard) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.said)
}

// Two ends in one process: the offer, the answer and the candidates handed
// across by hand. A frame larger than a piece arrives whole, and nothing sent
// directly is delivered before the far end's word.
func TestDirectCarriesFramesInOrder(t *testing.T) {
	toDevice := make(chan []byte, 16)
	toViewer := make(chan []byte, 16)
	viewerOpen := make(chan struct{}, 1)
	deviceOpen := make(chan struct{}, 1)

	viewer, offer, err := direct.OfferDirectOn(nil, direct.RouteAny, func(f []byte) { toViewer <- f }, func() { viewerOpen <- struct{}{} }, nil)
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
	opens(t, 10*time.Second, viewerOpen, deviceOpen)

	// The viewer sends before the Device has had its word: held, not delivered.
	viewer.StartSending()
	big := bytes.Repeat([]byte("frame"), 40000) // 200 KB, thirteen pieces
	if err := viewer.Send(big); err != nil {
		t.Fatal(err)
	}
	if err := viewer.Send([]byte("second")); err != nil {
		t.Fatal(err)
	}
	select {
	case f := <-toDevice:
		t.Fatalf("delivered %d bytes before the word", len(f))
	case <-time.After(500 * time.Millisecond):
	}
	device.Switched()
	for _, want := range [][]byte{big, []byte("second")} {
		select {
		case got := <-toDevice:
			if !bytes.Equal(got, want) {
				t.Fatalf("got %d bytes, wanted %d", len(got), len(want))
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a held frame was not delivered")
		}
	}

	// The other way, after the viewer has had its word: straight through.
	viewer.Switched()
	device.StartSending()
	if !device.Sending() {
		t.Fatal("the Device's end is not sending directly")
	}
	if err := device.Send([]byte("tile")); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-toViewer:
		if string(got) != "tile" {
			t.Fatalf("got %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing arrived at the viewer")
	}
}

// The offer and the answer go at once, with no candidate in either, and the
// path opens on the candidates that follow them, before gathering is done: a
// STUN server that never answers holds each end's gathering up for five
// seconds, and nothing waits for it.
func TestDescriptionsGoBeforeGathering(t *testing.T) {
	quiet, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer quiet.Close()
	servers := []wire.ICEServer{{URLs: []string{"stun:" + quiet.LocalAddr().String()}}}

	viewerOpen, deviceOpen := make(chan struct{}, 1), make(chan struct{}, 1)
	began := time.Now()
	viewer, offer, err := direct.OfferDirectOn(servers, direct.RouteAny, func([]byte) {}, func() { viewerOpen <- struct{}{} }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	device, answer, err := direct.AnswerDirect(offer, servers, func([]byte) {}, func() { deviceOpen <- struct{}{} }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	if took := time.Since(began); took > time.Second {
		t.Fatalf("the offer and the answer took %s", took)
	}
	if strings.Contains(offer+answer, "a=candidate") {
		t.Fatalf("a description carried a candidate:\n%s\n%s", offer, answer)
	}
	for _, d := range []*direct.Direct{viewer, device} {
		if s := d.PC.ICEGatheringState(); s == webrtc.ICEGatheringStateComplete {
			t.Fatal("gathering was done before the descriptions went")
		}
	}
	joined(t, viewer, device, answer)
	opens(t, 4*time.Second, viewerOpen, deviceOpen)
	for _, d := range []*direct.Direct{viewer, device} {
		if s := d.PC.ICEGatheringState(); s == webrtc.ICEGatheringStateComplete {
			t.Fatal("the path waited for gathering to be done")
		}
	}
}

// The Device's candidates can reach the viewer before its answer does: they
// are held, added once the answer is set, and the path opens on them. The
// Device never hears the viewer's here, so the ones held are the only way
// through.
func TestCandidatesBeforeTheAnswer(t *testing.T) {
	viewerOpen, deviceOpen := make(chan struct{}, 1), make(chan struct{}, 1)
	viewer, offer, err := direct.OfferDirectOn(nil, direct.RouteAny, func([]byte) {}, func() { viewerOpen <- struct{}{} }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	device, answer, err := direct.AnswerDirect(offer, nil, func([]byte) {}, func() { deviceOpen <- struct{}{} }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	var found heard
	device.Trickle(found.add)
	waitFor(t, func() bool { return len(found.all()) > 0 })
	// The rest of its own addresses, found at the same moment.
	time.Sleep(300 * time.Millisecond)
	early := found.all()
	for _, candidate := range early {
		viewer.Candidate(candidate)
	}
	viewer.Mu.Lock()
	held := len(viewer.Early)
	viewer.Mu.Unlock()
	if held != len(early) {
		t.Fatalf("%d of %d candidates held before the answer", held, len(early))
	}
	if err := viewer.Answered(answer); err != nil {
		t.Fatal(err)
	}
	opens(t, 10*time.Second, viewerOpen, deviceOpen)
}

// A candidate that comes late, as a slow STUN answer's can, seconds after the
// answer and past the three seconds a description once waited for gathering,
// is still taken, and the path opens on it. Here the Device's own addresses
// reach the viewer four seconds on, made over as server-reflexive candidates,
// and are the only way through: the Device never hears the viewer's.
func TestLateCandidateConnects(t *testing.T) {
	viewerOpen, deviceOpen := make(chan struct{}, 1), make(chan struct{}, 1)
	viewer, offer, err := direct.OfferDirectOn(nil, direct.RouteAny, func([]byte) {}, func() { viewerOpen <- struct{}{} }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	device, answer, err := direct.AnswerDirect(offer, nil, func([]byte) {}, func() { deviceOpen <- struct{}{} }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	if err := viewer.Answered(answer); err != nil {
		t.Fatal(err)
	}
	var found heard
	device.Trickle(found.add)
	time.Sleep(4 * time.Second)
	select {
	case <-viewerOpen:
		t.Fatal("opened with no candidate from the Device")
	default:
	}
	late := 0
	for _, candidate := range found.all() {
		if typ, _ := direct.CandidateKind(candidate); typ == "host" {
			viewer.Candidate(strings.Replace(candidate, " typ host", " typ srflx raddr 0.0.0.0 rport 0", 1))
			late++
		}
	}
	if late == 0 {
		t.Fatal("the Device found no address of its own")
	}
	opens(t, 10*time.Second, viewerOpen, deviceOpen)
	local, remote, _ := strings.Cut(viewer.Pair(), " to ")
	if !strings.HasPrefix(remote, "srflx ") {
		t.Fatalf("opened on %s to %s, not on the late candidate", local, remote)
	}
}

// Past MaxCandidates a setup takes no more of the far end's candidates, the
// offer's own lines counted with the ones trickled after it.
func TestCandidatesCapped(t *testing.T) {
	line := "candidate:1 1 udp 2130706431 192.0.2.1 %d typ host"
	var offer strings.Builder
	offer.WriteString("v=0\r\n")
	for i := range direct.MaxCandidates + 5 {
		fmt.Fprintf(&offer, "a="+line+"\r\n", 10000+i)
	}
	sdp, kept := direct.FewCandidates(offer.String())
	if kept != direct.MaxCandidates || strings.Count(sdp, "a=candidate") != direct.MaxCandidates {
		t.Fatalf("kept %d of the offer's candidates", kept)
	}
	viewer, _, err := direct.OfferDirectOn(nil, direct.RouteAny, func([]byte) {}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	for i := range direct.MaxCandidates + 5 {
		viewer.Candidate(fmt.Sprintf(line, 20000+i))
	}
	viewer.Mu.Lock()
	held := len(viewer.Early)
	viewer.Mu.Unlock()
	if held != direct.MaxCandidates {
		t.Fatalf("%d trickled candidates held, not %d", held, direct.MaxCandidates)
	}
}

// openPair is two ends in one process with their direct path open: the
// Device's frames are handed to deliver.
func openPair(t *testing.T, deliver func([]byte)) (viewer, device *direct.Direct) {
	t.Helper()
	viewerOpen, deviceOpen := make(chan struct{}, 1), make(chan struct{}, 1)
	viewer, offer, err := direct.OfferDirectOn(nil, direct.RouteAny, func([]byte) {}, func() { viewerOpen <- struct{}{} }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(viewer.Close)
	device, answer, err := direct.AnswerDirect(offer, nil, deliver, func() { deviceOpen <- struct{}{} }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(device.Close)
	joined(t, viewer, device, answer)
	opens(t, 10*time.Second, viewerOpen, deviceOpen)
	return viewer, device
}

// A frame held for the far end's word that is itself that word, handed back
// to Switched as a channel's reader would, is nothing: Switched returns, and so
// does the one that delivered it. The same goes for one after the switch.
func TestSwitchedInsideAHeldFrame(t *testing.T) {
	var device *direct.Direct
	delivered := make(chan string, 8)
	viewer, m := openPair(t, func(f []byte) {
		if string(f) == "switched" {
			device.Switched()
		}
		delivered <- string(f)
	})
	device = m
	viewer.StartSending()
	for _, f := range []string{"before", "switched"} {
		if err := viewer.Send([]byte(f)); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool {
		device.Mu.Lock()
		defer device.Mu.Unlock()
		return len(device.Held) == 2
	})
	done := make(chan struct{})
	go func() {
		device.Switched()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Switched did not return")
	}
	if err := viewer.Send([]byte("switched")); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"before", "switched", "switched"} {
		select {
		case got := <-delivered:
			if got != want {
				t.Fatalf("delivered %q, not %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%q was not delivered", want)
		}
	}
}

// A direct path takes the one data channel the far end makes, and closes any
// more it makes.
func TestSecondDataChannelClosed(t *testing.T) {
	viewer, device := openPair(t, func([]byte) {})
	device.Mu.Lock()
	first := device.DC
	device.Mu.Unlock()
	extra, err := viewer.PC.CreateDataChannel("extra", nil)
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	extra.OnClose(func() { close(closed) })
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the second data channel was not closed")
	}
	device.Mu.Lock()
	kept := device.DC
	device.Mu.Unlock()
	if kept != first || kept.Label() != "vs" {
		t.Fatalf("the path holds %q", kept.Label())
	}
}
