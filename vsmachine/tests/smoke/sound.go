package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// ---- Sound ----

// loudest is the loudest sample a run of sound frames starts a block on: each
// block begins with the encoder's predictor, the sample it stood at.
func loudest(body []byte) int {
	const block = 4 + 480/2
	most := 0
	for at := 0; at+4 <= len(body); at += block {
		v := int(int16(binary.LittleEndian.Uint16(body[at:])))
		most = max(most, v, -v)
	}
	return most
}

func (x *target) sound() {
	const group = "Sound"
	x.check(group, "what the computer plays is heard on the channel", []string{"device", "desktop"}, func() error {
		if err := x.allowed("person_screen_view"); err != nil {
			return err
		}
		if !x.v.windows() && !x.v.has("gnome") {
			return skip("lab: no desktop session to play sound in")
		}
		return x.open(func(c *channel) error {
			if _, err := c.request("audio.start", map[string]any{}, 20*time.Second); err != nil {
				return fmt.Errorf("audio.start: %v", err)
			}
			defer c.send("audio.stop", map[string]any{})
			c.send("audio.ask", map[string]any{"n": 50})
			played := make(chan error, 1)
			go func() { played <- x.playTone(8) }()
			most := 0
			err := c.until("loud sound", 25*time.Second, func(f frame) (bool, error) {
				if f.method == "audio.stopped" {
					return true, fmt.Errorf("audio.stopped: %v", f.params["reason"])
				}
				if f.kind != wire.FrameAudio {
					return false, nil
				}
				c.send("audio.ask", map[string]any{"n": 1})
				most = max(most, loudest(f.body))
				return most > 4000, nil
			})
			if perr := <-played; perr != nil && err != nil {
				return fmt.Errorf("playing the tone: %v", perr)
			}
			if err != nil {
				return fmt.Errorf("no loud sound arrived (loudest %d): %v", most, err)
			}
			return note(fmt.Sprintf("loudest %d", most))
		})
	})
}

// playTone plays a loud tone for seconds in the session on the seat: the
// console's on Windows, the signed-in person's PipeWire on Linux. The tone is
// a 440 Hz square wave, written on the VM as a WAV file.
func (x *target) playTone(seconds int) error {
	if x.v.windows() {
		path := `C:\Windows\Temp\smoke-tone.wav`
		if _, err := x.v.powershell(fmt.Sprintf(`$r = 24000; $n = $r * %d
$b = New-Object byte[] (44 + 2 * $n)
$w = New-Object IO.BinaryWriter (New-Object IO.MemoryStream (,$b))
$w.Write([Text.Encoding]::ASCII.GetBytes('RIFF')); $w.Write([int](36 + 2 * $n)); $w.Write([Text.Encoding]::ASCII.GetBytes('WAVEfmt '))
$w.Write([int]16); $w.Write([int16]1); $w.Write([int16]1); $w.Write([int]$r); $w.Write([int](2 * $r)); $w.Write([int16]2); $w.Write([int16]16)
$w.Write([Text.Encoding]::ASCII.GetBytes('data')); $w.Write([int](2 * $n))
$hi = [BitConverter]::GetBytes([int16]16000); $lo = [BitConverter]::GetBytes([int16]-16000)
for ($i = 0; $i -lt $n; $i++) { $v = if ([math]::Floor($i * 880 / $r) %% 2) { $lo } else { $hi }; $b[44 + 2 * $i] = $v[0]; $b[45 + 2 * $i] = $v[1] }
[IO.File]::WriteAllBytes('%s', $b)`, seconds, path)); err != nil {
			return err
		}
		_, err := x.v.inSession(x.v.SSHUser, fmt.Sprintf("(New-Object Media.SoundPlayer '%s').PlaySync()", path), time.Duration(seconds+30)*time.Second)
		return err
	}
	path := "/tmp/smoke-tone.wav"
	if _, err := x.v.ssh(fmt.Sprintf(`python3 -c 'import wave,struct; w=wave.open("%s","wb"); w.setnchannels(1); w.setsampwidth(2); w.setframerate(24000); w.writeframes(b"".join(struct.pack("<h", -16000 if (i*880//24000)%%2 else 16000) for i in range(24000*%d)))' && chmod 644 %s`, path, seconds, path)); err != nil {
		return err
	}
	if _, err := x.asSeat("pw-play " + path); err != nil {
		return errors.New("pw-play: " + err.Error())
	}
	return nil
}
