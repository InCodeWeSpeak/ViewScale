package screen

import (
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/x11"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// A Device on an X11 session captures and drives that session over the X
// protocol, pure Go. A Wayland session refuses a raw screen grab, so it is
// captured through its compositor instead (capture_wlr_linux.go,
// capture_pipewire_linux.go).

// x11Screen grabs the whole root window. The capture wants BGRA, top-down,
// width*4 bytes to a row, which is exactly a ZPixmap of a 32-bits-per-pixel
// depth-24 visual on a little-endian server.
type x11Screen struct {
	*x11.Link
	w, h int
}

func newX11Screen(seat bool) (*x11Screen, error) {
	x, err := x11.Open(seat, wire.ErrNotDrawn)
	if err != nil {
		return nil, err
	}
	setup, screen := x.Setup, x.Screen
	if screen.WidthInPixels == 0 || screen.HeightInPixels == 0 {
		x.Close()
		return nil, wire.ErrNotDrawn
	}
	// The capture reads four bytes a pixel in blue, green, red order, so anything
	// else is refused rather than drawn as garbage.
	bpp := byte(0)
	for _, f := range setup.PixmapFormats {
		if f.Depth == screen.RootDepth {
			bpp = f.BitsPerPixel
		}
	}
	if bpp != 32 || setup.ImageByteOrder != xproto.ImageOrderLSBFirst {
		x.Close()
		return nil, wire.FeatureUnavailable("screen_format_unsupported", "Screen capture", "X server is not 32 bpp LSB-first")
	}
	go x.Drain(nil)
	return &x11Screen{Link: x, w: int(screen.WidthInPixels), h: int(screen.HeightInPixels)}, nil
}

func (s *x11Screen) Origin() (int, int, int, int) { return 0, 0, s.w, s.h }

func (s *x11Screen) Grab() ([]byte, error) {
	// The server went, or the seat moved to another session (a sign-in, a
	// sign-out, a lock): the old server can keep answering a grab with a frozen
	// picture, so reopen on the new one rather than serve it.
	if s.Stale() {
		return nil, wire.ErrAccessLost
	}
	reply, err := xproto.GetImage(s.Conn, xproto.ImageFormatZPixmap,
		xproto.Drawable(s.Screen.Root), 0, 0, uint16(s.w), uint16(s.h), 0xffffffff).Reply()
	// A resized desktop makes the fixed rectangle a BadMatch, which reads as
	// access lost so the capture rebuilds at the new size.
	if err != nil || len(reply.Data) < s.w*s.h*4 {
		return nil, wire.ErrAccessLost
	}
	return reply.Data, nil
}

func (s *x11Screen) Release() {
	if s.Link != nil {
		s.Close()
		s.Link = nil
	}
}

// NewSeatCapturer is the seat's screen, grabbed over its X server from outside
// the session: the computer's Device on Linux.
func NewSeatCapturer() (Capturer, error) { return &ScreenCapturer{seat: true}, nil }

// A Wayland session is grabbed through the compositor: a wlroots one (Hyprland,
// Sway) copies its screen out over wlr-screencopy, and GNOME's opens a PipeWire
// node. An X11 one is grabbed with a root-window GetImage.
func OpenSource(seat bool) (grabber, error) {
	if !seat && wayland.On() {
		g, err := NewWlrGrabber()
		if err == nil {
			return g, nil
		}
		if !errors.Is(err, ErrNoScreencopy) {
			return nil, err
		}
		return newPipewireGrabber()
	}
	return newX11Screen(seat)
}

// The display hooks. On Wayland, holding the screen awake is asking the session
// to inhibit idling and, on a wlroots desktop where nobody answers that, moving
// a virtual pointer now and then (wake_wlr_linux.go); waking it is one such
// move. On X11, holding it awake is disabling the screen-saver for the
// capture's life; waking it is a reset of the idle timer.
func keepDisplayAwake(seat bool) {
	if !seat && wayland.On() {
		wayland.InhibitIdle()
		wlrKeepAwake()
		return
	}
	// Timeout 0 turns the screen-saver off; blanking and exposures keep the
	// server default.
	x11.With(seat, func(conn *xgb.Conn) {
		xproto.SetScreenSaver(conn, 0, 0, xproto.BlankingDefault, xproto.ExposuresDefault)
	})
}

func releaseDisplay(seat bool) {
	if !seat && wayland.On() {
		wayland.UninhibitIdle()
		wlrLetSleep()
		return
	}
	// -1 restores the server's own timeout.
	x11.With(seat, func(conn *xgb.Conn) {
		xproto.SetScreenSaver(conn, -1, -1, xproto.BlankingDefault, xproto.ExposuresDefault)
	})
}

func wakeDisplay(seat bool) {
	if !seat && wayland.On() {
		// An output coming back on takes a moment before it can be copied.
		if wlrNudge() {
			time.Sleep(400 * time.Millisecond)
		}
		return
	}
	x11.With(seat, func(conn *xgb.Conn) { xproto.ForceScreenSaver(conn, xproto.ScreenSaverReset) })
}
