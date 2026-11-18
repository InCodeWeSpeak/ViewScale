package direct

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

// ---- a channel's direct path ----
//
// Every channel opens through the app server: a socket to the Device's durable
// object, which passes sealed frames along without reading them. Once it is
// open, the two ends try a second path straight between them, a WebRTC data
// channel, and move their frames onto it when it opens. The same sealed frames
// travel either way, so the direct path carries nothing the app server path would
// not, and adds nothing the app server could read: the offer, the answer and every
// candidate travel sealed on the channel itself.
//
// Neither end waits to gather its candidates. The offer and the answer go at
// once, and each candidate an end finds follows on its own as "p2p.candidate"
// as soon as it is found: a STUN answer that takes seconds holds nothing up,
// and its candidate joins the pairs ICE is checking when it arrives. Each
// offer is a setup with a number of its own on the channel, which the answer
// and every candidate carry, so a candidate left over from a setup since
// replaced is dropped rather than added to the next.
//
// The ICE servers are the ones the app server handed each end when the channel
// opened: STUN, the same for both. A network that lets no pair through keeps
// the channel on the app server path, which is where it already was. If the direct
// path fails later, each end goes back to the app server path on its own.
//
// Order is kept across the move. An end that starts sending directly first says
// so on the app server path ("p2p.switched"), and the far end holds whatever arrives
// directly until that word does. Nothing sent before the word is overtaken by
// anything sent after it.
//
// Order is not kept across a loss. Frames sent on a path in the seconds before
// it is seen to be gone are lost with it, so an end is told when the path it
// was using drops, and whatever cannot carry on with a hole in it stops there.


const (
	// A data channel message is at most this, with a byte in front saying
	// whether more of the same frame follows. Small enough for every browser's
	// limit, large enough that a file chunk is four of them.
	directPiece = 16 << 10
	// What may be held while waiting for the far end's word, before the direct
	// path is given up as one that is not working.
	directHold = 8 << 20
	// How many of the far end's candidates a setup takes, in its description
	// and trickled after it together. A browser finds a handful; thousands of
	// made-up ones would keep this end busy for minutes.
	MaxCandidates = 32
)

// Direct is one channel's direct path.
type Direct struct {
	PC    *webrtc.PeerConnection
	route DirectRoute
	// The number of the setup this is on its channel, which the offer went
	// with and the far end's answer and candidates carry back. The viewer's
	// end keeps it here; the Device's keeps its own.
	deliver func([]byte)
	opened  func()
	dropped func()

	// Held while frames are handed over, so the ones held for the switch and
	// the ones arriving after it reach deliver in the order they were sent.
	order sync.Mutex

	Mu       sync.Mutex
	DC       *webrtc.DataChannel
	sending  bool
	Held     [][]byte
	heldSize int
	piece    []byte
	skip     bool // the rest of a frame past ws.MaxMessage is being dropped
	open     bool
	gone     bool
	// The far end's word has arrived, and then what was held for it has been
	// taken.
	switching, switched bool
	// This end's candidates, once its description has gone: handed to trickle
	// as they are found, and held until it is set.
	trickle func(candidate string)
	mine    []string
	// The far end's candidates: how many have been taken, and those that
	// arrived before its description, held until that is set.
	far       int
	Early     []string
	described bool
}

// LocalNames is whether this process asks for the .local name a browser gives
// its own address as on the local network. Without the address a browser on
// the same network as a Device cannot be reached first, which a phone needs.
// Asking means listening on UDP 5353, and a program that listens is what
// Windows Firewall stops to ask about the first time it runs, so only a
// Device running as the computer's service asks: its firewall rule already
// lets the answers in, and a service is never stopped to ask. A temporary
// session does not.
var LocalNames atomic.Bool

// AskLocalNames is this process asking for those names on every direct path it
// opens from here on.
func AskLocalNames() { LocalNames.Store(true) }

// MulticastDNS is what pion is told about .local names. It asks unless told
// not to.
func MulticastDNS() ice.MulticastDNSMode {
	if LocalNames.Load() {
		return ice.MulticastDNSModeQueryOnly
	}
	return ice.MulticastDNSModeDisabled
}

// DirectRoute narrows the pairs a viewer's direct path may use, so that each
// route can be measured alone. Smoke sets it; nothing else does, and the
// Device's side is the same whichever it is.
type DirectRoute int

const (
	// Any pair.
	RouteAny DirectRoute = iota
	// Across the internet by STUN alone: this end sends no candidate but its
	// server-reflexive ones, and takes only the far end's server-reflexive
	// candidates.
	RouteSTUN
)

// farKind is the one type of the far end's candidates a route takes, or ""
// for every type.
func (r DirectRoute) farKind() string {
	if r == RouteSTUN {
		return "srflx"
	}
	return ""
}

// NewPeer is a peer connection using servers, the ones the app server handed this
// end for the channel.
func NewPeer(servers []wire.ICEServer) (*webrtc.PeerConnection, error) {
	settings := webrtc.SettingEngine{}
	settings.SetICEMulticastDNSMode(MulticastDNS())
	// A packet lost at the end of a burst is resent when the retransmission
	// timer runs out, and the channel is ordered, so everything behind it --
	// the screen, chat, every answer -- waits that long. SCTP's floor for that
	// timer is a second; capped here, a loss holds the channel up for this at
	// most, which is still well above any round trip a direct path has.
	settings.SetSCTPRTOMax(400 * time.Millisecond)
	api := webrtc.NewAPI(webrtc.WithSettingEngine(settings))
	return api.NewPeerConnection(webrtc.Configuration{ICEServers: servers})
}

// OfferDirectOn starts a direct path, on one route, from the end that opened
// the channel: the viewer's end, which the tests and smoke play. What arrives
// on it is handed to deliver, in order, once the far end has switched; opened
// is called when this end may start sending on it, and dropped if the path is
// lost after that, other than by Close. The offer goes to the Device as
// "p2p.offer", and this end's candidates after it once Trickle is called; its
// answer is given to Answered and its candidates to Candidate. servers are the
// channel's.
func OfferDirectOn(servers []wire.ICEServer, route DirectRoute, deliver func([]byte), opened, dropped func()) (*Direct, string, error) {
	pc, err := NewPeer(servers)
	if err != nil {
		return nil, "", err
	}
	d := &Direct{PC: pc, deliver: deliver, opened: opened, dropped: dropped, route: route}
	dc, err := pc.CreateDataChannel("vs", nil)
	if err != nil {
		pc.Close()
		return nil, "", err
	}
	d.attach(dc)
	d.watch()
	d.gather()
	offer, err := pc.CreateOffer(nil)
	if err == nil {
		err = pc.SetLocalDescription(offer)
	}
	if err != nil {
		pc.Close()
		return nil, "", err
	}
	// The offer as it was made, before gathering began: it goes now, and each
	// candidate follows it.
	return d, offer.SDP, nil
}

// Answered is the Device's answer to an offer. The far end's candidates held
// until now are added after it.
func (d *Direct) Answered(sdp string) error {
	if keep := d.route.farKind(); keep != "" {
		sdp = onlyCandidates(sdp, keep)
	}
	if err := d.PC.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdp}); err != nil {
		return err
	}
	d.Mu.Lock()
	early := d.Early
	d.Early, d.described = nil, true
	d.Mu.Unlock()
	for _, line := range early {
		d.add(line)
	}
	return nil
}

// gather hands each candidate this end finds to trickle, or holds it until
// trickle is set. The end of gathering is not passed on: ICE checks whatever
// has arrived, and a setup that never opens is given up as before.
func (d *Direct) gather() {
	d.PC.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		// On the STUN route, this end is reached at the address STUN found and
		// nowhere else.
		if d.route != RouteAny && c.Typ != webrtc.ICECandidateTypeSrflx {
			return
		}
		line := c.ToJSON().Candidate
		d.Mu.Lock()
		send, gone := d.trickle, d.gone
		if send == nil && !gone {
			d.mine = append(d.mine, line)
		}
		d.Mu.Unlock()
		if send != nil && !gone {
			send(line)
		}
	})
}

// Trickle is called once this end's description has gone: each candidate
// found so far is handed to send, and every one after as it is found, for the
// channel to carry as "p2p.candidate". A candidate sent ahead of its
// description would be one the far end has no setup for.
func (d *Direct) Trickle(send func(candidate string)) {
	d.Mu.Lock()
	mine := d.mine
	d.mine, d.trickle = nil, send
	d.Mu.Unlock()
	for _, line := range mine {
		send(line)
	}
}

// Candidate is one of the far end's candidates, trickled after its
// description: added once that description is set, and held until then. Past
// MaxCandidates in all, the rest are dropped. On a narrowed route only the type
// that route takes is added.
func (d *Direct) Candidate(line string) {
	if d == nil {
		return
	}
	typ, _ := CandidateKind(line)
	d.Mu.Lock()
	if d.far >= MaxCandidates {
		d.Mu.Unlock()
		return
	}
	d.far++
	if keep := d.route.farKind(); keep != "" && typ != keep {
		d.Mu.Unlock()
		return
	}
	if !d.described {
		d.Early = append(d.Early, line)
		d.Mu.Unlock()
		return
	}
	d.Mu.Unlock()
	d.add(line)
}

// add hands one of the far end's candidates to ICE. One that does not read is
// dropped, and the rest carry on.
func (d *Direct) add(line string) {
	d.PC.AddICECandidate(webrtc.ICECandidateInit{Candidate: line})
}

// onlyCandidates is a description with only the candidates of this type.
func onlyCandidates(sdp, typ string) string {
	lines := strings.SplitAfter(sdp, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if strings.HasPrefix(line, "a=candidate") && !strings.Contains(strings.TrimRight(line, "\r\n")+" ", " typ "+typ+" ") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "")
}

// CandidateKind is a candidate's type and address, with its port, from its
// line in a description or as it is trickled; nothing for anything else.
func CandidateKind(line string) (typ, address string) {
	f := strings.Fields(strings.TrimPrefix(line, "a="))
	if len(f) >= 8 && strings.HasPrefix(f[0], "candidate") && f[6] == "typ" {
		return f[7], f[4] + ":" + f[5]
	}
	return "", ""
}

// Pair is the candidate pair ICE chose for the direct path, each end's type,
// protocol and address, or "" while there is none.
func (d *Direct) Pair() string {
	if d == nil {
		return ""
	}
	p, err := d.PC.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || p == nil || p.Local == nil || p.Remote == nil {
		return ""
	}
	address := func(c *webrtc.ICECandidate) string { return fmt.Sprintf("%s:%d", c.Address, c.Port) }
	return fmt.Sprintf("%s %s %s to %s %s %s", p.Local.Typ, p.Local.Protocol, address(p.Local), p.Remote.Typ, p.Remote.Protocol, address(p.Remote))
}

// AnswerDirect is the Device's side: an offer in, an answer out at once, and
// the data channel the far end made arriving on its own. Its candidates follow
// the answer once Trickle is called, and the far end's are taken by Candidate.
// servers are the channel's.
func AnswerDirect(offer string, servers []wire.ICEServer, deliver func([]byte), opened, dropped func()) (*Direct, string, error) {
	pc, err := NewPeer(servers)
	if err != nil {
		return nil, "", err
	}
	offer, taken := FewCandidates(offer)
	d := &Direct{PC: pc, deliver: deliver, opened: opened, dropped: dropped, far: taken, described: true}
	pc.OnDataChannel(d.attach)
	d.watch()
	d.gather()
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		pc.Close()
		return nil, "", err
	}
	answer, err := pc.CreateAnswer(nil)
	if err == nil {
		err = pc.SetLocalDescription(answer)
	}
	if err != nil {
		pc.Close()
		return nil, "", err
	}
	return d, answer.SDP, nil
}

// FewCandidates is an offer with only its first MaxCandidates candidate lines,
// and how many it kept.
func FewCandidates(sdp string) (string, int) {
	lines := strings.SplitAfter(sdp, "\n")
	kept, n := lines[:0], 0
	for _, line := range lines {
		if strings.HasPrefix(line, "a=candidate") {
			if n == MaxCandidates {
				continue
			}
			n++
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, ""), n
}

// attach takes the path's one data channel. The far end makes it; any more it
// makes are closed, each one costing this end its buffers and a reader.
func (d *Direct) attach(dc *webrtc.DataChannel) {
	d.Mu.Lock()
	if d.DC != nil {
		d.Mu.Unlock()
		dc.Close()
		return
	}
	d.DC = dc
	d.Mu.Unlock()
	dc.OnOpen(func() {
		d.Mu.Lock()
		d.open = !d.gone
		d.Mu.Unlock()
		if d.opened != nil {
			d.opened()
		}
	})
	dc.OnMessage(func(m webrtc.DataChannelMessage) { d.arrived(m.Data) })
	dc.OnClose(d.lost)
}

// watch gives the path up when the connection under it goes quiet, fails or
// closes. Quiet is enough: WebRTC calls a connection disconnected after a few
// seconds without a word, and failed only some twenty seconds later, and
// frames sent into that gap are lost. A path given up is not taken back.
func (d *Direct) watch() {
	d.PC.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		switch s {
		case webrtc.PeerConnectionStateDisconnected, webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			d.lost()
		}
	})
}

// arrived is one piece: a whole frame once its last piece is in.
func (d *Direct) arrived(raw []byte) {
	if len(raw) == 0 {
		return
	}
	d.Mu.Lock()
	// A frame larger than the app server path takes is given up: what came of it
	// is dropped, and so is the rest of it, up to its last piece.
	if d.skip || len(d.piece)+len(raw)-1 > ws.MaxMessage {
		d.piece, d.skip = nil, raw[0] == 1
		d.Mu.Unlock()
		return
	}
	d.piece = append(d.piece, raw[1:]...)
	if raw[0] == 1 {
		d.Mu.Unlock()
		return
	}
	frame := d.piece
	d.piece = nil
	if !d.switched {
		d.Held = append(d.Held, frame)
		d.heldSize += len(frame)
		over := d.heldSize > directHold
		d.Mu.Unlock()
		// What was held is dropped with the path, and the far end sent it.
		if over {
			d.lost()
			d.PC.Close()
		}
		return
	}
	d.Mu.Unlock()
	d.order.Lock()
	d.deliver(frame)
	d.order.Unlock()
}

// Switched is the far end's word, on the app server path, that it is sending here
// now: what it sent here before the word is handed over, in order, and
// everything after goes straight through. Only the first word counts: another,
// even one inside a frame being handed over, is nothing.
func (d *Direct) Switched() {
	if d == nil {
		return
	}
	d.Mu.Lock()
	if d.switching {
		d.Mu.Unlock()
		return
	}
	d.switching = true
	d.Mu.Unlock()
	d.order.Lock()
	defer d.order.Unlock()
	d.Mu.Lock()
	held := d.Held
	d.Held, d.heldSize, d.switched = nil, 0, true
	d.Mu.Unlock()
	for _, frame := range held {
		d.deliver(frame)
	}
}

// StartSending is called once this end has said "p2p.switched" on the app server
// path: from then on Send goes here.
func (d *Direct) StartSending() {
	d.Mu.Lock()
	d.sending = !d.gone
	d.Mu.Unlock()
}

// Sending says whether frames go here rather than on the app server path.
func (d *Direct) Sending() bool {
	if d == nil {
		return false
	}
	d.Mu.Lock()
	defer d.Mu.Unlock()
	return d.sending && !d.gone && d.DC != nil && d.DC.ReadyState() == webrtc.DataChannelStateOpen
}

// Buffered is how much is waiting to leave on the direct path, while it is in
// use.
func (d *Direct) Buffered() uint64 {
	if d == nil {
		return 0
	}
	d.Mu.Lock()
	dc, gone := d.DC, d.gone
	d.Mu.Unlock()
	// What waits on a path given up never leaves, and is nobody's to wait for.
	if dc == nil || gone {
		return 0
	}
	return dc.BufferedAmount()
}

var errNotDirect = errors.New("the direct path is closed")

// Send is one frame, in pieces. A failure gives the path up, and the caller
// sends that frame on the app server path instead.
func (d *Direct) Send(frame []byte) error {
	d.Mu.Lock()
	dc := d.DC
	d.Mu.Unlock()
	if dc == nil {
		return errNotDirect
	}
	for at := 0; ; at += directPiece {
		end := min(at+directPiece, len(frame))
		piece := make([]byte, 1+end-at)
		if end < len(frame) {
			piece[0] = 1
		}
		copy(piece[1:], frame[at:end])
		if err := dc.Send(piece); err != nil {
			d.lost()
			return err
		}
		if end == len(frame) {
			return nil
		}
	}
}

// lost is the path going on its own: the end using it is told, once, and not
// from inside the WebRTC callback that noticed.
func (d *Direct) lost() {
	if d.give() && d.dropped != nil {
		go d.dropped()
	}
}

// give stops this end sending here, and says whether the path had opened and
// had not already been given up.
func (d *Direct) give() bool {
	d.Mu.Lock()
	defer d.Mu.Unlock()
	was := d.open && !d.gone
	d.gone, d.sending = true, false
	return was
}

// Close ends the direct path. The app server path is untouched.
func (d *Direct) Close() {
	if d == nil {
		return
	}
	d.give()
	d.PC.Close()
}
