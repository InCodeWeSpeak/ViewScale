package sound

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"context"
	"encoding/binary"
	"sync"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
)

// ---- the computer's sound ----
//
// What the computer plays, one way: to whoever on a channel asked to hear it.
// It is captured once however many are listening, as one channel at
// SoundRate, and sent in blocks of IMA ADPCM: four bits a sample, about 12
// KB/s, small enough for the app server path and written here rather than linked
// in, since the Windows build carries no C. Each block says the encoder's state
// at its start, so a listener who joins part way decodes from the first block
// it gets, or the first after one it was not sent. Hearing the computer goes
// with watching it: the screen level allows it, and this Device's own switch
// can keep the sound to the room.
//
// A listener is sent sound as it asks for it, as a viewer is sent pictures: it
// asks for frames ahead ("audio.ask"), and each frame goes only to the
// listeners with one asked for and room for it on their channel. A listener
// that falls behind misses frames; it never holds up the capture or anybody
// else.

const (
	SoundRate = 24000
	// One block is 20 ms.
	SoundBlock = SoundRate / 50
	// The most frames a listener may have asked for and not been sent: a
	// second of sound at the most frames a second the page asks ahead for.
	maxSoundAsks = 50
)

// Source is a capture of what the computer plays, as mono signed 16-bit
// samples at SoundRate.
type Source interface {
	// Read waits for some sound and answers what has been captured since the
	// last read. Silence may be nothing at all.
	Read(ctx context.Context) ([]int16, error)
	Close()
}

// Sound is the one capture, and everybody listening to it.
type Sound struct {
	mu        sync.Mutex
	source    Source
	listeners map[string]*Listener
	stop      context.CancelFunc
	// open opens the capture, wherever the session being drawn is heard.
	open func() (Source, error)
}

func New(open func() (Source, error)) *Sound {
	return &Sound{listeners: map[string]*Listener{}, open: open}
}

// Listener is one channel hearing the computer: whether it is, whether it ever
// has, and how many frames it has asked for and not been sent.
type Listener struct {
	client wire.Client

	mu        sync.Mutex
	Listening bool
	listened  bool
	Asks      int
}

func NewListener(client wire.Client) *Listener { return &Listener{client: client} }

// Ask is more of the sound asked for.
func (l *Listener) Ask(n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.Listening {
		l.Asks = min(l.Asks+max(n, 0), maxSoundAsks)
	}
}

// On is whether this channel is listening now.
func (l *Listener) On() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.Listening
}

// Why the sound could not be heard. On Windows these come back across the
// link to the session's helper, told apart by their codes.
var (
	ErrSoundClosed     = wire.InState(wire.CodeSoundClosed, "Audio capture", "closed")
	errSoundUnreadable = wire.Failed(wire.CodeSoundUnreadable, "Audio capture", "")
	errSoundFormat     = wire.FeatureUnavailable(wire.CodeSoundFormat, "Audio capture", "unsupported audio format")
)

// soundReason is what a client is told when the capture would not open for it,
// and whether that is final. Of these only nothing to capture is, as "Sound off."
// is before it; anything else may come right while the channel lives -- somebody
// signing in, the session's helper back after a restart -- so the client may ask
// again. Anything without one of these codes is a pipe or a link breaking, and
// is "Sound closed.".
func soundReason(err error) (error, bool) {
	switch wire.CodeOf(err) {
	case wire.CodeNoSound:
		return err, true
	case wire.CodeNobodySignedIn, wire.CodeSoundClosed, wire.CodeSoundUnreadable, wire.CodeSoundFormat:
		return err, false
	}
	return ErrSoundClosed, false
}

// Start is a client asking to hear the computer, once the Policy lets it. It
// answers the rate the sound comes at, or why it does not.
func (s *Sound) Start(l *Listener) (wire.SoundStartedParams, error) {
	if err := s.join(l); err != nil {
		reason, final := soundReason(err)
		if final {
			return wire.SoundStartedParams{}, wire.RefusedBy(reason)
		}
		return wire.SoundStartedParams{}, wire.UnavailableBy(reason)
	}
	l.mu.Lock()
	l.Listening, l.Asks = true, 0
	first := !l.listened
	l.listened = true
	l.mu.Unlock()
	if first {
		audit.Line(l.client.Who(), "Started listening to audio.")
	}
	return wire.SoundStartedParams{Rate: SoundRate}, nil
}

// End ends one client's listening, telling it why when this end is the one
// stopping it.
func (s *Sound) End(l *Listener, why error, final bool) {
	l.mu.Lock()
	was := l.Listening
	l.Listening, l.Asks = false, 0
	l.mu.Unlock()
	if !was {
		return
	}
	s.leave(l)
	if why != nil {
		l.client.SayNow("audio.stopped", wire.SoundStoppedParams{Why: wire.WhyOf(why), Final: final})
	}
}

// join adds a listener, opening the capture for the first.
func (s *Sound) join(l *Listener) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.source == nil {
		source, err := s.open()
		if err != nil {
			return err
		}
		ctx, stop := context.WithCancel(context.Background())
		s.source, s.stop = source, stop
		go s.pump(ctx, source)
	}
	s.listeners[l.client.ID()] = l
	return nil
}

// leave drops a listener, and the capture with the last of them.
func (s *Sound) leave(l *Listener) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.listeners, l.client.ID())
	if len(s.listeners) > 0 || s.source == nil {
		return
	}
	s.stop()
	s.source.Close()
	s.source, s.stop = nil, nil
}

func (s *Sound) everybody() []*Listener {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Listener, 0, len(s.listeners))
	for _, l := range s.listeners {
		out = append(out, l)
	}
	return out
}

// pump encodes what is captured and sends each frame of it to everybody
// listening who has asked for one and has room for it now.
func (s *Sound) pump(ctx context.Context, source Source) {
	var encoder Adpcm
	var pending []int16
	for {
		samples, err := source.Read(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// The capture ended under everybody listening -- the session's sound
			// went, or on Windows the link to its helper closed as the service
			// stopped. Each is told so, not finally, and may ask again; the error
			// itself is a pipe's or a socket's, which nobody reading the page wrote.
			for _, l := range s.everybody() {
				s.End(l, ErrSoundClosed, false)
			}
			return
		}
		pending = append(pending, samples...)
		var frame []byte
		for len(pending) >= SoundBlock {
			frame = append(frame, encoder.Block(pending[:SoundBlock])...)
			pending = pending[SoundBlock:]
		}
		if len(frame) == 0 {
			continue
		}
		for _, l := range s.everybody() {
			l.client.Safely(func() { l.Send(frame) })
		}
	}
}

// Send is one frame to one listener, for one of its asks. One with no room for
// it now keeps its ask, and misses the frame.
func (l *Listener) Send(frame []byte) {
	l.mu.Lock()
	asked := l.Listening && l.Asks > 0
	if asked {
		l.Asks--
	}
	l.mu.Unlock()
	if asked && !l.client.TrySend(wire.Framed(wire.FrameAudio, frame)) {
		l.mu.Lock()
		if l.Listening {
			l.Asks++
		}
		l.mu.Unlock()
	}
}

// ---- IMA ADPCM ----

var AdpcmIndex = [16]int{-1, -1, -1, -1, 2, 4, 6, 8, -1, -1, -1, -1, 2, 4, 6, 8}

var AdpcmStep = [89]int{
	7, 8, 9, 10, 11, 12, 13, 14, 16, 17, 19, 21, 23, 25, 28, 31, 34, 37, 41, 45,
	50, 55, 60, 66, 73, 80, 88, 97, 107, 118, 130, 143, 157, 173, 190, 209, 230,
	253, 279, 307, 337, 371, 408, 449, 494, 544, 598, 658, 724, 796, 876, 963,
	1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066, 2272, 2499, 2749, 3024, 3327,
	3660, 4026, 4428, 4871, 5358, 5894, 6484, 7132, 7845, 8630, 9493, 10442,
	11487, 12635, 13899, 15289, 16818, 18500, 20350, 22385, 24623, 27086, 29794,
	32767,
}

// Adpcm is the encoder's state, carried from one block to the next.
type Adpcm struct {
	predictor int
	index     int
}

// Block encodes an even number of samples: four bytes of state -- the
// predictor, little-endian, then the step index and a zero -- then the
// samples, two a byte, the first in the low four bits.
func (e *Adpcm) Block(samples []int16) []byte {
	out := make([]byte, 4+len(samples)/2)
	binary.LittleEndian.PutUint16(out, uint16(int16(e.predictor)))
	out[2] = byte(e.index)
	for i := 0; i+1 < len(samples); i += 2 {
		out[4+i/2] = e.sample(int(samples[i])) | e.sample(int(samples[i+1]))<<4
	}
	return out
}

func (e *Adpcm) sample(s int) byte {
	step := AdpcmStep[e.index]
	diff := s - e.predictor
	var code byte
	if diff < 0 {
		code, diff = 8, -diff
	}
	delta := step >> 3
	if diff >= step {
		code |= 4
		diff -= step
		delta += step
	}
	if diff >= step>>1 {
		code |= 2
		diff -= step >> 1
		delta += step >> 1
	}
	if diff >= step>>2 {
		code |= 1
		delta += step >> 2
	}
	if code&8 != 0 {
		e.predictor -= delta
	} else {
		e.predictor += delta
	}
	e.predictor = max(-32768, min(32767, e.predictor))
	e.index = max(0, min(88, e.index+AdpcmIndex[code]))
	return code
}
