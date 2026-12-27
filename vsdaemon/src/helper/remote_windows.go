package helper

import (
	"encoding/json"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/screen"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/sound"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
)

// On Windows the computer's service runs in session 0, where nobody is, so
// the helper it starts in the session being drawn does the capturing, the
// typing, the clipboard and the sound.

// None is never: Windows always has a desktop.
func (Remote) None() bool { return false }

func (r Remote) Capturer() (screen.Capturer, error) { return r.linkCapturer() }

func (r Remote) Injector() (input.Injector, error) {
	if r.s.screenConn() == nil {
		return nil, wire.NobodySignedIn("Input")
	}
	return &linkedInjector{s: r.s}, nil
}

func (r Remote) ReadClipboard() (string, error) { return clipboardFromSession(r.s.screenConn()) }

func (r Remote) WriteClipboard(text string) (bool, error) {
	return clipboardToSession(r.s.screenConn(), text)
}

func (r Remote) ReadScreen() (wire.ScreenReadResult, error) {
	return readScreenFromSession(r.s.screenConn())
}

// Screens is what is attached to the session being drawn.
func (r Remote) Screens() []wire.ScreenInfo {
	answer, err := r.s.screenConn().ask(askScreens, nil, 0)
	if err == nil {
		var found []wire.ScreenInfo
		if json.Unmarshal(answer, &found) == nil && len(found) > 0 {
			return screen.Named(found)
		}
	}
	return screen.Monitors()
}

func (r Remote) Sound() (sound.Source, error) { return soundFrom(r.s.soundConn()) }
