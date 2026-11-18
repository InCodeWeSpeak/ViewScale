package sound_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"encoding/binary"
	"math"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/sound"
)

// decodeBlock is what the Connect page does with one block (web/connect.js).
func decodeBlock(b []byte) []int16 {
	predictor := int(int16(binary.LittleEndian.Uint16(b)))
	index := int(b[2])
	out := make([]int16, 0, (len(b)-4)*2)
	for _, packed := range b[4:] {
		for _, code := range []byte{packed & 15, packed >> 4} {
			step := sound.AdpcmStep[index]
			delta := step >> 3
			if code&4 != 0 {
				delta += step
			}
			if code&2 != 0 {
				delta += step >> 1
			}
			if code&1 != 0 {
				delta += step >> 2
			}
			if code&8 != 0 {
				predictor -= delta
			} else {
				predictor += delta
			}
			predictor = max(-32768, min(32767, predictor))
			index = max(0, min(88, index+sound.AdpcmIndex[code]))
			out = append(out, int16(predictor))
		}
	}
	return out
}

// A tone survives the round trip, each block decoding on its own: a listener
// who joins part way starts from whichever block it gets.
func TestADPCMRoundTrip(t *testing.T) {
	samples := make([]int16, sound.SoundBlock*50)
	for i := range samples {
		samples[i] = int16(12000 * math.Sin(2*math.Pi*440*float64(i)/sound.SoundRate))
	}
	var e sound.Adpcm
	var blocks [][]byte
	for at := 0; at < len(samples); at += sound.SoundBlock {
		blocks = append(blocks, e.Block(samples[at:at+sound.SoundBlock]))
	}
	if len(blocks[0]) != 4+sound.SoundBlock/2 {
		t.Fatalf("a block is %d bytes", len(blocks[0]))
	}
	// From the tenth block on, as a late listener would.
	var signal, noise float64
	for b := 10; b < len(blocks); b++ {
		got := decodeBlock(blocks[b])
		for i, s := range got {
			want := float64(samples[b*sound.SoundBlock+i])
			signal += want * want
			noise += (want - float64(s)) * (want - float64(s))
		}
	}
	if snr := 10 * math.Log10(signal/noise); snr < 25 {
		t.Fatalf("signal to noise %.1f dB", snr)
	}
}

// roomClient is a listener's channel that has room for a frame or does not.
type roomClient struct {
	wire.Client
	room bool
}

func (c roomClient) TrySend([]byte) bool { return c.room }

// A frame goes to the listener with an ask and room, and one with no room
// keeps its asks: it holds up nobody.
func TestStalledListenerKeepsItsAsks(t *testing.T) {
	listener := sound.NewListener(roomClient{room: true})
	stalled := sound.NewListener(roomClient{})
	listener.Listening, listener.Asks = true, 1
	stalled.Listening, stalled.Asks = true, 3
	for range 2 {
		listener.Send([]byte("block"))
		stalled.Send([]byte("block"))
	}
	if listener.Asks != 0 || stalled.Asks != 3 {
		t.Errorf("asks left: listener %d, stalled %d", listener.Asks, stalled.Asks)
	}
}
