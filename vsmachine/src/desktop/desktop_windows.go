package desktop

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"context"
	"encoding/binary"
	"encoding/json"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/sound"
)

// On Windows the computer's service is always behind a helper: it runs in
// session 0, where nobody is, and the helper it starts in the session being
// drawn does the capturing, the typing, the clipboard and the sound. A Device
// running as the signed-in person does all of it itself.

// None is whether there is no desktop to share. Windows always has one.
func (d Desktop) None() bool { return false }

func (d Desktop) Capturer() (screen.Capturer, error) {
	if d.role.Service() {
		return linkCapturer(d.links())
	}
	return screen.NewLocalCapturer(d.role)
}

// Injector is one channel's pointer and keyboard, so each lets go of what its
// own input held.
func (d Desktop) Injector() (input.Injector, error) {
	if !d.role.Service() {
		return input.NewLocalInjector(d.role)
	}
	h := d.links()
	if h.Input() == nil {
		return nil, wire.NobodySignedIn("Input")
	}
	return &linkedInjector{helper: h}, nil
}

// ReadClipboard is the person's clipboard, which for a service means the one
// in the session it is drawing rather than its own.
func (d Desktop) ReadClipboard() (string, error) {
	if d.role.Service() {
		return clipboardFromSession(d.links())
	}
	return input.ClipboardText(d.role)
}

// WriteClipboard says typed when the text went in as keys instead.
func (d Desktop) WriteClipboard(text string) (typed bool, err error) {
	if d.role.Service() {
		return clipboardToSession(d.links(), text)
	}
	return false, input.SetClipboardText(d.role, text)
}

// Screens is what is attached to the session being drawn.
func (d Desktop) Screens() []wire.ScreenInfo {
	answer, err := d.links().Frames().Exchange(bridge.AskScreens, nil)
	if err == nil {
		var found []wire.ScreenInfo
		if json.Unmarshal(answer, &found) == nil && len(found) > 0 {
			return screen.Named(found)
		}
	}
	return screen.Monitors()
}

// Sound is what the session being drawn plays, read from the helper a little
// at a time by a service, and captured directly otherwise.
func (d Desktop) Sound() (sound.Source, error) {
	if !d.role.Service() {
		return sound.OpenLocal(d.role)
	}
	link := d.links().Sound()
	if link == nil {
		return nil, wire.NobodySignedIn("Audio")
	}
	if _, err := link.Exchange(bridge.AskSoundOpen, nil); err != nil {
		return nil, err
	}
	return &linkedSound{link: link}, nil
}

type linkedSound struct{ link *bridge.Link }

func (s *linkedSound) Read(ctx context.Context) ([]int16, error) {
	for {
		answer, err := s.link.Exchange(bridge.AskSoundRead, nil)
		if err != nil {
			return nil, err
		}
		if len(answer) >= 2 {
			out := make([]int16, len(answer)/2)
			for i := range out {
				out[i] = int16(binary.LittleEndian.Uint16(answer[i*2:]))
			}
			return out, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(40 * time.Millisecond):
		}
	}
}

func (s *linkedSound) Close() { s.link.Exchange(bridge.AskSoundClose, nil) }
