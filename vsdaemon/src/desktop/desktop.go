// Package desktop is the session being drawn, as this process reaches it: its
// own session, directly (Local), or, for the computer's service, through the
// copy it started there (helper.Remote). main chooses which; nothing below it
// asks.
package desktop

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/screen"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/sound"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
)

// Desktop is the screen, the keys, the clipboard and the sound of the
// session being drawn.
type Desktop interface {
	// None is a computer with nothing graphical to share -- a server run from
	// a shell -- whose screen is refused outright rather than tried and failed
	// every time it is asked for.
	None() bool
	Capturer() (screen.Capturer, error)
	// Screens is what is attached to it.
	Screens() []wire.ScreenInfo
	// Secure is a UAC prompt or the lock screen in front of a capture that
	// cannot see it.
	Secure() bool
	// Injector is one channel's pointer and keyboard, so each lets go of what
	// its own input held.
	Injector() (input.Injector, error)
	ReadClipboard() (string, error)
	// WriteClipboard says typed when the text went in as keys instead.
	WriteClipboard(text string) (typed bool, err error)
	// ReadScreen reads visible UI elements from the session's accessibility tree.
	ReadScreen() (wire.ScreenReadResult, error)
	Sound() (sound.Source, error)
	// SessionChanged is closed the next time the session is reached another
	// way: a copy linked, or gone. Anything opened before it is stale. Nil,
	// which never closes, for a session reached directly.
	SessionChanged() <-chan struct{}
}

// Local is this process's own session, reached directly.
type Local struct{}

func (l Local) Capturer() (screen.Capturer, error) {
	if l.None() {
		return nil, screen.ErrNoDesktop
	}
	return screen.NewLocalCapturer()
}

func (Local) Screens() []wire.ScreenInfo        { return screen.Monitors() }
func (Local) Injector() (input.Injector, error) { return input.NewLocalInjector() }
func (Local) Sound() (sound.Source, error)      { return sound.OpenLocal() }
func (Local) SessionChanged() <-chan struct{}   { return nil }

func (l Local) ReadClipboard() (string, error) {
	if l.None() {
		return "", screen.ErrNoDesktop
	}
	return input.ClipboardText()
}

func (l Local) WriteClipboard(text string) (bool, error) {
	if l.None() {
		return false, screen.ErrNoDesktop
	}
	return false, input.SetClipboardText(text)
}

func (l Local) ReadScreen() (wire.ScreenReadResult, error) {
	if l.None() {
		return wire.ScreenReadResult{}, screen.ErrNoDesktop
	}
	return screen.Read()
}
