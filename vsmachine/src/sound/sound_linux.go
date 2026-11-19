package sound

import (
	"context"
	"encoding/binary"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"io"
	"os/exec"
	"strconv"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
)

// On Linux the sound is PipeWire's: pw-record taking what the default output
// plays (stream.capture.sink), mixed to one channel at SoundRate.
func OpenLocal() (Source, error) { return record(exec.Command("pw-record", recordArgs...)) }

// OpenSeat is the seat's sound. The computer's Device runs as root, so it
// records as whoever is signed in on the seat, in their session's PipeWire.
func OpenSeat() (Source, error) {
	cmd, _, err := host.SeatCommand(0, "pw-record", recordArgs...)
	if err != nil {
		return nil, err
	}
	return record(cmd)
}

var recordArgs = []string{"--raw", "--rate", strconv.Itoa(SoundRate), "--channels", "1", "--format", "s16",
	"-P", "{ stream.capture.sink = true }", "-"}

func record(cmd *exec.Cmd) (Source, error) {
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, wire.ErrNoSound
	}
	return &pipeSound{cmd: cmd, out: out}, nil
}

// pipeSound is pw-record's output, read as it comes.
type pipeSound struct {
	cmd *exec.Cmd
	out io.ReadCloser
	// A byte left over from a read that ended part way through a sample.
	odd []byte
}

func (p *pipeSound) Read(ctx context.Context) ([]int16, error) {
	buffer := make([]byte, SoundBlock*4)
	copy(buffer, p.odd)
	read, err := p.out.Read(buffer[len(p.odd):])
	read += len(p.odd)
	p.odd = nil
	if read == 0 && err != nil {
		// pw-record ends when the session's PipeWire does, or never found it.
		return nil, ErrSoundClosed
	}
	if read%2 == 1 {
		p.odd = []byte{buffer[read-1]}
		read--
	}
	samples := make([]int16, read/2)
	for i := range samples {
		samples[i] = int16(binary.LittleEndian.Uint16(buffer[i*2:]))
	}
	return samples, nil
}

func (p *pipeSound) Close() {
	if p.cmd.Process != nil {
		p.cmd.Process.Kill()
	}
	p.cmd.Wait()
}
