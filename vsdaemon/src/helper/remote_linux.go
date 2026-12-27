package helper

import (
	"sync"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/screen"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/sound"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
)

// On Linux the computer's Device, root with no session of its own, reaches an
// Xorg session and the sign-in screen from outside over X. A Wayland session
// hands its screen to nothing outside it, so there the service asks the copy
// it started as whoever is signed in on the seat, which offers its screen and
// keys while it is linked.

// None is a computer with nothing graphical to share -- a server run from a
// shell. A copy linked from a session is a desktop whatever is installed.
func (r Remote) None() bool { return r.s.screenConn() == nil && !screen.DesktopInstalled() }

func (Remote) Screens() []wire.ScreenInfo { return screen.Monitors() }

// Capturer is the copy's screen while the seat's copy offers it, and
// otherwise the seat's over X.
func (r Remote) Capturer() (screen.Capturer, error) {
	if r.None() {
		return nil, screen.ErrNoDesktop
	}
	if r.s.screenConn() != nil {
		return r.linkCapturer()
	}
	seat, err := screen.NewSeatCapturer()
	if err != nil {
		return nil, err
	}
	return seatCapture{Capturer: seat, s: r.s}, nil
}

// seatCapture is the service's own capture of the seat, over X, which gives
// way to the seat's copy once that copy offers its screen -- somebody signed
// in to a Wayland session from an Xorg sign-in screen: the capture closes, and
// everybody watching asks again and is handed the copy's.
type seatCapture struct {
	screen.Capturer
	s *Supervisor
}

func (c seatCapture) Next() ([]int, bool, error) {
	if c.s.screenConn() != nil {
		return nil, false, wire.ErrAccessLost
	}
	return c.Capturer.Next()
}

func (r Remote) Injector() (input.Injector, error) {
	s := &seatInjector{linked: linkedInjector{s: r.s}}
	var err error
	if conn := r.s.screenConn(); conn != nil {
		// The copy makes its pointer and keyboard now, as a Device in somebody's
		// session makes its own when the screen starts: a desktop that takes no
		// input from it -- neither Mutter nor wlroots -- refuses here, and the
		// screen starts without control, rather than at every key.
		_, err = conn.ask(askInject, []byte("[]"), 0)
	} else {
		s.x11, err = input.NewX11Injector(true)
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

// seatInjector is the service's pointer and keyboard, chosen at every use as
// the seat changes under it: the copy's while it offers its screen, the X
// server's otherwise, opened when first needed. Closing it lets go of both.
type seatInjector struct {
	linked linkedInjector
	mu     sync.Mutex
	x11    input.Injector
	closed bool
}

func (s *seatInjector) Inject(events []wire.InputEvent) error {
	if s.linked.s.screenConn() != nil {
		return s.linked.Inject(events)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return input.ErrInputClosed
	}
	if s.x11 == nil {
		x11, err := input.NewX11Injector(true)
		if err != nil {
			return err
		}
		s.x11 = x11
	}
	return s.x11.Inject(events)
}

func (s *seatInjector) Close() {
	s.linked.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if s.x11 != nil {
		s.x11.Close()
	}
}

// ReadClipboard is the person's clipboard: the one the copy reads on a Wayland
// seat, the seat's X server's otherwise.
func (r Remote) ReadClipboard() (string, error) {
	if r.None() {
		return "", screen.ErrNoDesktop
	}
	if conn := r.s.screenConn(); conn != nil {
		return clipboardFromSession(conn)
	}
	return input.X11ClipboardText(true)
}

func (r Remote) WriteClipboard(text string) (bool, error) {
	if r.None() {
		return false, screen.ErrNoDesktop
	}
	if conn := r.s.screenConn(); conn != nil {
		return clipboardToSession(conn, text)
	}
	return false, input.X11SetClipboard(true, text)
}

func (r Remote) ReadScreen() (wire.ScreenReadResult, error) {
	if r.None() {
		return wire.ScreenReadResult{}, screen.ErrNoDesktop
	}
	return readScreenFromSession(r.s.seatConn())
}

// Sound is the seat's PipeWire output, recorded as whoever is signed in there.
func (Remote) Sound() (sound.Source, error) { return sound.OpenSeat() }
