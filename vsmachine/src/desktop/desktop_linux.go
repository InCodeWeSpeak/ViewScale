package desktop

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"sync"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/sound"
)

// On Linux a Device in somebody's session captures and drives that session
// itself. The computer's Device, root with no session of its own, reaches an
// Xorg session and the sign-in screen from outside over X. A Wayland session
// hands its screen to nothing outside it, so there the service asks the copy
// it started as whoever is signed in on the seat, which offers its screen and
// keys while it is linked.

// None is a computer with nothing graphical to share -- a server run from a
// shell -- whose screen is refused outright rather than tried and failed every
// time it is asked for. A copy linked from a session is a desktop whatever is
// installed.
func (d Desktop) None() bool {
	h := d.links()
	return h.Input() == nil && h.Frames() == nil && !screen.DesktopInstalled()
}

// Capturer is the copy's screen while the seat's copy offers it, and
// otherwise this process's own.
func (d Desktop) Capturer() (screen.Capturer, error) {
	if d.None() {
		return nil, screen.ErrNoDesktop
	}
	h := d.links()
	if h.Frames() != nil {
		return linkCapturer(h)
	}
	local, err := screen.NewLocalCapturer(d.role)
	if err != nil || !d.role.Outside() {
		return local, err
	}
	return seatCapture{Capturer: local, helper: h}, nil
}

// seatCapture is the service's own capture of the seat, over X, which gives
// way to the seat's copy once that copy offers its screen -- somebody signed
// in to a Wayland session from an Xorg sign-in screen: the capture closes, and
// everybody watching asks again and is handed the copy's.
type seatCapture struct {
	screen.Capturer
	helper Helper
}

func (c seatCapture) Next() ([]int, bool, error) {
	if c.helper.Frames() != nil {
		return nil, false, bridge.ErrAccessLost
	}
	return c.Capturer.Next()
}

func (d Desktop) Injector() (input.Injector, error) {
	if !d.role.Outside() {
		return input.NewLocalInjector(d.role)
	}
	h := d.links()
	s := &seatInjector{desktop: d, linked: linkedInjector{helper: h}}
	var err error
	if link := h.Input(); link != nil {
		// The copy makes its pointer and keyboard now, as a Device in somebody's
		// session makes its own when the screen starts: a desktop that takes no
		// input from it -- neither Mutter nor wlroots -- refuses here, and the
		// screen starts without control, rather than at every key.
		_, err = link.Exchange(bridge.AskInject, []byte("[]"))
	} else {
		s.x11, err = input.NewX11Injector(d.role)
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

// seatInjector is the service's pointer and keyboard, chosen at every use as
// the seat changes under it: the copy's while it holds the input link, the X
// server's otherwise, opened when first needed. Closing it lets go of both.
type seatInjector struct {
	desktop Desktop
	linked  linkedInjector
	mu      sync.Mutex
	x11     input.Injector
	closed  bool
}

func (s *seatInjector) Inject(events []wire.InputEvent) error {
	if s.linked.helper.Input() != nil {
		return s.linked.Inject(events)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return input.ErrInputClosed
	}
	if s.x11 == nil {
		x11, err := input.NewX11Injector(s.desktop.role)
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

// ReadClipboard is the person's clipboard, which for the service on a Wayland
// seat means the one the copy there reads.
func (d Desktop) ReadClipboard() (string, error) {
	if d.None() {
		return "", screen.ErrNoDesktop
	}
	if h := d.links(); h.Input() != nil {
		return clipboardFromSession(h)
	}
	return input.ClipboardText(d.role)
}

func (d Desktop) WriteClipboard(text string) (typed bool, err error) {
	if d.None() {
		return false, screen.ErrNoDesktop
	}
	if h := d.links(); h.Input() != nil {
		return clipboardToSession(h, text)
	}
	return false, input.SetClipboardText(d.role, text)
}

// Screens is the one screen a Linux desktop is shared as.
func (d Desktop) Screens() []wire.ScreenInfo { return screen.Monitors() }

// Sound is the seat's PipeWire output, recorded as whoever is signed in there.
func (d Desktop) Sound() (sound.Source, error) { return sound.OpenLocal(d.role) }
