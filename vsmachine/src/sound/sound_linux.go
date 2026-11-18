package sound

import (
	"context"
	"encoding/binary"
	"io"
	"os/exec"
	"strconv"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
)

// On Linux the sound is PipeWire's: pw-record taking what the default output
// plays (stream.capture.sink), mixed to one channel at SoundRate. The
// computer's Device runs as root, so it records as whoever is signed in on
// the seat, in their session's PipeWire.
func OpenLocal(r role.Role) (Source, error) {
	args := []string{"--raw", "--rate", strconv.Itoa(SoundRate), "--channels", "1", "--format", "s16",
		"-P", "{ stream.capture.sink = true }", "-"}
	var cmd *exec.Cmd
	if r.Outside() {
		var err error
		if cmd, _, err = host.SeatCommand(0, "pw-record", args...); err != nil {
			return nil, err
		}
	} else {
		cmd = exec.Command("pw-record", args...)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, bridge.ErrNoSound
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
