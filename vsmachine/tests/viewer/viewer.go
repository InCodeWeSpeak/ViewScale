// Package viewer is a viewer's end of a channel, as the Connect page holds
// it: what tests and smoke open a channel to a Device with. The daemon never
// opens one, so none of it ships in the daemon.
package viewer

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/seal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/direct"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"
)

// ---- a viewer's end of a channel ----
//
// The smoke test holds a channel to a Device the way the Connect page does:
// dialled through the app server, sealed or not used, and read the one way. This is
// that end. What it does with the channel once it is open -- files, the screen
// -- stays its own.

// Channel is one sealed channel to a Device: the socket to the app server, the keys
// derived for it, the lanes everything is sent on, and the direct path once one
// is offered.
type Channel struct {
	Conn  *ws.Conn
	Keys  *seal.ChannelKeys
	Lanes *lanes.Lanes
	// Sealed frames that arrived before the channel's word that it opened, in
	// order, for a caller that reads them.
	Early [][]byte
	// The ICE servers the app server handed this end for the channel, STUN alone,
	// which its direct path is tried with.
	ICEServers []wire.ICEServer
	// How this end may elevate, as the channel's word that it opened said.
	Elevate wire.Level
	// Which pairs the direct path may use; every one unless smoke narrows it
	// to measure a route alone.
	Route  direct.DirectRoute
	direct atomic.Pointer[direct.Direct]
	// How many direct paths have been offered on the channel: each offer's
	// setup is numbered with the count.
	setups atomic.Int64
	// The setup the direct path offered last is, which its answer and
	// candidates carry.
	setup atomic.Int64
	// How many calls have been made on it: each is numbered with the count.
	calls atomic.Int64
}

// Call makes a call on the channel and answers its number, which its reply
// carries as Incoming.ID.
func (c *Channel) Call(method string, params any) (int64, error) {
	return c.CallAs(c.Lanes.As, method, params)
}

// CallAs is Call said for audience a, as a page's agent says it.
func (c *Channel) CallAs(a wire.Audience, method string, params any) (int64, error) {
	id := c.calls.Add(1)
	return id, c.Lanes.CallAs(a, id, method, params)
}

// Refusal is the app server's answer to a channel it would not open: the status and
// the words it said.
type Refusal struct {
	Status int
	Words  string
}

func (r *Refusal) Error() string { return r.Words }

// How long opening a channel may take in all, the dial and the wait for its
// word that it opened together, unless the caller's context says sooner; and,
// once the Device says the channel waits for the person at the computer to let
// it in, how long from then: the minute the Device waits, and a few seconds
// for its answer to arrive.
const (
	openLimit     = 30 * time.Second
	approvalLimit = 65 * time.Second
)

// What is kept of the Device's frames from before the channel's word that it
// opened. Past these they are dropped: nothing is owed a peer that sends and
// sends without saying the channel opened.
const (
	EarlyFrames = 64
	earlyBytes  = 1 << 20
)

// OpenChannel dials a Device's channel at address -- the app server's ws:// or
// wss:// URL of the connect route -- with a fresh viewer key, and waits for the
// app server's word that it opened. Anything that is not sealed is refused, never
// downgraded: the app server carries the answer, so it cannot be the one to say a
// channel runs in the clear. allow is what the lanes are held to.
func OpenChannel(ctx context.Context, address string, header http.Header, allow *lanes.Allowance) (*Channel, error) {
	outer, bounded := ctx.Deadline()
	ctx, cancel := context.WithTimeout(ctx, openLimit)
	defer cancel()
	viewer, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	conn, response, err := ws.Dial(ctx, address+"?"+url.Values{"viewerKey": {wire.B64.EncodeToString(viewer.PublicKey().Bytes())}}.Encode(), header)
	if err != nil {
		return nil, refusalOf(response, err)
	}
	c := &Channel{Conn: conn}
	// One deadline for the whole wait, not one a read: a peer trickling frames
	// and never saying the channel opened cannot hold the open past it.
	deadline, _ := ctx.Deadline()
	conn.Conn.SetReadDeadline(deadline)
	held := 0
	var answer struct {
		Method string `json:"method"`
		Params struct {
			ChannelID  string             `json:"channelId"`
			Elevate    wire.Level         `json:"elevate"`
			Sealed     bool               `json:"sealed"`
			DeviceKey  string             `json:"deviceKey"`
			Reason     string             `json:"reason"`
			ICEServers []wire.ICEServer `json:"ice_servers"`
		} `json:"params"`
	}
	for {
		kind, payload, err := conn.ReadMessage()
		if err != nil {
			conn.Close(1000, "closed")
			return nil, err
		}
		if kind == ws.OpText {
			json.Unmarshal(payload, &answer)
			if answer.Method != "channel.waiting" {
				break
			}
			// Waiting to be let in: waited for as long as the Device waits.
			deadline = time.Now().Add(approvalLimit)
			if bounded && outer.Before(deadline) {
				deadline = outer
			}
			conn.Conn.SetReadDeadline(deadline)
			continue
		}
		if len(c.Early) < EarlyFrames && held+len(payload) <= earlyBytes {
			c.Early = append(c.Early, payload)
			held += len(payload)
		}
	}
	conn.Conn.SetReadDeadline(time.Time{})
	if answer.Method != "channel.open.ok" {
		conn.Close(1000, "closed")
		// The Device says why when it says no; that is what is shown.
		if answer.Params.Reason != "" {
			return nil, errors.New(answer.Params.Reason)
		}
		return nil, errors.New("Did not open.")
	}
	deviceKey, err := wire.B64.DecodeString(answer.Params.DeviceKey)
	if !answer.Params.Sealed || answer.Params.ChannelID == "" || err != nil || len(deviceKey) == 0 {
		conn.Close(1000, "closed")
		return nil, errors.New("Not end-to-end.")
	}
	if c.Keys, err = seal.ChannelKeysFor(viewer, deviceKey, answer.Params.ChannelID); err != nil {
		conn.Close(1000, "closed")
		return nil, err
	}
	c.ICEServers = answer.Params.ICEServers
	c.Elevate = answer.Params.Elevate
	c.Lanes = lanes.NewLanes(c.Keys.SealToDeviceBytes,
		func(sealed []byte, bulk bool) error { return conn.WriteMessage(ws.OpBinary, sealed) },
		c.Direct, allow)
	// A browser's page speaks for the person at it.
	c.Lanes.As = wire.AudiencePerson
	return c, nil
}

// refusalOf is a failed dial as the app server said it, where it said anything.
func refusalOf(response *http.Response, err error) error {
	if response == nil {
		return err
	}
	defer response.Body.Close()
	var said struct {
		Error string `json:"error"`
	}
	if json.NewDecoder(response.Body).Decode(&said) == nil && said.Error != "" {
		return &Refusal{Status: response.StatusCode, Words: said.Error}
	}
	return &Refusal{Status: response.StatusCode, Words: http.StatusText(response.StatusCode)}
}

// Direct is the direct path, or nil while there is none.
func (c *Channel) Direct() *direct.Direct { return c.direct.Load() }

// GoDirect offers the Device a direct path for this channel. Once it opens,
// the lanes move onto it behind everything sent before; deliver is handed what
// arrives on it, and opened and dropped are told as it opens and if it is lost
// after carrying the channel. An offer made over an earlier one replaces it.
// The offer goes at once, and this end's candidates follow it as they are
// found.
func (c *Channel) GoDirect(deliver func([]byte), opened, dropped func()) (*direct.Direct, error) {
	var d *direct.Direct
	d, offer, err := direct.OfferDirectOn(c.ICEServers, c.Route, deliver, func() {
		if opened != nil {
			opened()
		}
		go c.Lanes.Switch(d)
	}, dropped)
	if err != nil {
		return nil, err
	}
	setup := c.setups.Add(1)
	if old := c.direct.Swap(d); old != nil {
		old.Close()
	}
	c.setup.Store(setup)
	if err := c.Lanes.Say("p2p.offer", map[string]any{"setup": setup, "sdp": offer}); err != nil {
		d.Close()
		return nil, err
	}
	d.Trickle(func(candidate string) {
		c.Lanes.Say("p2p.candidate", map[string]any{"setup": setup, "candidate": candidate})
	})
	return d, nil
}

// Incoming is one thing off a channel, from either path: a frame opened, its
// kind and the rest; for a message, its method and its params, which each
// caller reads into its own shape.
type Incoming struct {
	Kind   byte
	Body   []byte
	Method string
	Params json.RawMessage
	// A reply: the number of the call it answers, and its result or its error.
	ID     int64
	Result json.RawMessage
	Error  *wire.RPCError
}

// Said reads a message: {"method","params"} as JSON, as the app server's own text
// is and as a FrameMessage's body is.
func Said(body []byte) (method string, params json.RawMessage) {
	var m struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	json.Unmarshal(body, &m)
	return m.Method, m.Params
}

// heard reads a FrameMessage's body: a notification, or a reply to a call.
func heard(in *Incoming) {
	var m struct {
		ID     int64            `json:"id"`
		Method string           `json:"method"`
		Params json.RawMessage  `json:"params"`
		Result json.RawMessage  `json:"result"`
		Error  *wire.RPCError `json:"error"`
	}
	json.Unmarshal(in.Body, &m)
	in.Method, in.Params, in.ID, in.Result, in.Error = m.Method, m.Params, m.ID, m.Result, m.Error
}

// Receive opens one sealed frame from the Device. The direct path's own
// words are acted on here, before the caller sees them: the Device's answer
// to an offer and its candidates, and its word that it sends on the direct
// path now.
func (c *Channel) Receive(sealed []byte) (Incoming, error) {
	plain, err := c.Keys.OpenFromDeviceBytes(sealed)
	if err != nil || len(plain) == 0 {
		return Incoming{}, err
	}
	in := Incoming{Kind: plain[0], Body: plain[1:]}
	if in.Kind != wire.FrameMessage {
		return in, nil
	}
	heard(&in)
	switch in.Method {
	case "p2p.answer", "p2p.candidate":
		var p struct {
			Setup     int64  `json:"setup"`
			SDP       string `json:"sdp"`
			Candidate string `json:"candidate"`
		}
		json.Unmarshal(in.Params, &p)
		// Each belongs to the setup its offer named, and is dropped once a
		// newer offer has replaced that one.
		d := c.Direct()
		if d == nil || c.setup.Load() != p.Setup {
			break
		}
		if in.Method == "p2p.answer" {
			d.Answered(p.SDP)
		} else {
			d.Candidate(p.Candidate)
		}
	case "p2p.switched":
		c.Direct().Switched()
	}
	return in, nil
}

// Close ends the channel: its lanes, its direct path and its socket.
func (c *Channel) Close() {
	c.Lanes.Close()
	c.Direct().Close()
	c.Conn.Close(1000, "closed")
}
