package wire

import (
	"encoding/json"
	"strconv"
)

// ---- what rides a channel ----
//
// A client holds one channel to a Device, and everything on it travels as a
// frame, sealed whole with the channel's keys: one byte saying what the rest
// is, then the rest. Which feature a frame belongs to is inside the seal with
// what it says, so the app server passing it along can tell neither.
const (
	// A message: JSON-RPC 2.0 (Envelope). A call carries an id and is answered
	// once, by a reply with the same id; a notification carries none and is
	// answered by nothing.
	FrameMessage byte = 1
	// A screen picture: one JPEG, or a batch of changed tiles.
	FramePicture byte = 2
	// Part of the one file moving that way on the channel.
	FrameFile byte = 3
	// The computer's sound: blocks of IMA ADPCM, each one whole on its own.
	FrameAudio byte = 5
	// The shared session's bytes: what is typed one way, and the other way a
	// terminal's bytes. A Web Jump Device's page and an RDP Jump Device's
	// desktop send FramePicture, as a computer's desktop does.
	FrameSession byte = 6
)

// SessionFrame is the session's bytes framed to be sealed.
func SessionFrame(b []byte) []byte {
	return append([]byte{FrameSession}, b...)
}

// Message is a notification framed to be sealed, said for audience a: a
// client says whether a person or an agent sends it; the Device says none.
func Message(a Audience, method string, params any) ([]byte, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(Envelope{JSONRPC: "2.0", Method: method, Params: raw, Audience: a})
	if err != nil {
		return nil, err
	}
	return Framed(FrameMessage, body), nil
}

// CallMessage is a call framed to be sealed, numbered so its reply can be
// matched to it.
func CallMessage(a Audience, id int64, method string, params any) ([]byte, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(Envelope{JSONRPC: "2.0", ID: json.RawMessage(strconv.FormatInt(id, 10)), Method: method, Params: raw, Audience: a})
	if err != nil {
		return nil, err
	}
	return Framed(FrameMessage, body), nil
}

// ReplyMessage is the reply to the call numbered id, framed to be sealed.
func ReplyMessage(id json.RawMessage, result any, err error) ([]byte, error) {
	body, e := Answer(id, result, err)
	if e != nil {
		return nil, e
	}
	return Framed(FrameMessage, body), nil
}

// Reply answers one call: its result, or why it was refused as an error. It
// answers whether this was the answer: a call is answered once, and a second
// answer sends nothing.
type Reply func(result any, err error) bool

// Framed is bytes of one kind framed to be sealed.
func Framed(kind byte, body []byte) []byte {
	out := make([]byte, 1+len(body))
	out[0] = kind
	copy(out[1:], body)
	return out
}

// Client is one channel as the feature riding it sees it: whoever is on the
// other end, what can be said to them, and whether they are still there.
type Client interface {
	// ID is the channel's.
	ID() string
	// Who is the client as the log names it.
	Who() string
	// Say is a message, waiting for room. SayNow goes at once, room or not: said
	// from a loop that serves every channel. SayAfter follows the bulk handed
	// over before it.
	Say(method string, params any)
	SayNow(method string, params any)
	SayAfter(method string, params any) error
	// TrySend is a frame that goes only if there is room now. Bulk waits for it.
	TrySend(frame []byte) bool
	Bulk(frame []byte) error
	// DropBulk takes out the bulk still waiting that matches.
	DropBulk(match func(frame []byte) bool)
	// Safely runs a piece of this channel's work: a panic in it ends the channel
	// and nothing else.
	Safely(work func())
	// Open is whether the channel is still the Device's. Done closes as it ends.
	Open() bool
	Done() <-chan struct{}
	// Drops is how many direct paths have dropped under the channel.
	Drops() int32
}
