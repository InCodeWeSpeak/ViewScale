package screen

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"errors"
	"os"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// A Device on an X11 session captures and drives that session over the X
// protocol, pure Go. A Wayland session refuses a raw screen grab, so it is
// captured through its compositor instead (capture_wlr_linux.go,
// capture_pipewire_linux.go).

// dialX opens a connection to the X server this session draws on. It reads
// DISPLAY and the Xauthority the way any X client does; a temporary session
// has both in its environment.
func dialX(r role.Role) (*xgb.Conn, error) {
	if r.Outside() {
		// The computer's Device has no session of its own; it grabs the seat's
		// active X server -- the greeter, then the desktop once someone signs in --
		// found by the active virtual terminal. Pointing DISPLAY/XAUTHORITY at it
		// lets the connection below and every later reconnect follow that switch.
		display, xauth, err := host.ActiveX11()
		if err != nil {
			return nil, wire.FeatureUnavailable(wire.CodeFailed, "Screen", err.Error())
		}
		os.Setenv("DISPLAY", display)
		os.Setenv("XAUTHORITY", xauth)
	} else {
		// XWayland answers on a Wayland session too, but a grab of its root is black,
		// so refuse by name rather than hand back an empty picture.
		if os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_SESSION_TYPE") == "wayland" {
			return nil, wire.FeatureUnavailable(wire.CodeFailed, "Screen", "Wayland session without wlr-screencopy or Mutter; sign in on an Xorg session")
		}
		if os.Getenv("DISPLAY") == "" {
			return nil, wire.FeatureUnavailable("no_xorg_session", "Screen", "DISPLAY is not set")
		}
	}
	// An X server that takes the connection and never answers would hold the
	// dial, and whatever waits on it, for good: it is given xDialLimit, and a
	// connection that arrives later is closed.
	type dialed struct {
		conn *xgb.Conn
		err  error
	}
	done := make(chan dialed, 1)
	go func() {
		conn, err := xgb.NewConn()
		done <- dialed{conn, err}
	}()
	timer := time.NewTimer(xDialLimit)
	defer timer.Stop()
	select {
	case got := <-done:
		if got.err != nil {
			return nil, wire.Failed("screen_unreachable", "Screen capture", got.err.Error())
		}
		return got.conn, nil
	case <-timer.C:
		go func() {
			if late := <-done; late.conn != nil {
				late.conn.Close()
			}
		}()
		return nil, wire.Failed("screen_unreachable", "Screen capture", "X server did not answer")
	}
}

// xDialLimit is the most connecting to an X server may take.
const xDialLimit = 3 * time.Second

// withX runs do on a connection of its own to the X server, closed after. A
// server that cannot be reached is left alone.
func withX(r role.Role, do func(*xgb.Conn)) {
	conn, err := dialX(r)
	if err != nil {
		return
	}
	defer conn.Close()
	do(conn)
}

// X11Link is a connection held open to the X server, as the screen grab, the
// injector and the clipboard owner each hold one, with its default screen and
// what it takes to tell it has gone stale.
type X11Link struct {
	Conn   *xgb.Conn
	Setup  *xproto.SetupInfo
	Screen *xproto.ScreenInfo
	// vt is the virtual terminal it was opened on, for the computer's Device to
	// tell when the seat has moved to another session; dead is set once the
	// connection has closed.
	vt   string
	Dead atomic.Bool
}

// OpenX11 opens a link on the X server this session draws on: for the
// computer's Device, the seat's active one. A server with no default screen
// is noScreen.
func OpenX11(r role.Role, noScreen error) (*X11Link, error) {
	conn, err := dialX(r)
	if err != nil {
		return nil, err
	}
	setup := xproto.Setup(conn)
	screen := setup.DefaultScreen(conn)
	if screen == nil {
		conn.Close()
		return nil, noScreen
	}
	l := &X11Link{Conn: conn, Setup: setup, Screen: screen}
	if r.Outside() {
		l.vt = host.CurrentVT()
	}
	return l, nil
}

// Drain hands each event that arrives on the link to handle, nil for none,
// until the connection closes, and then marks the link dead. Every link is
// drained, so XTEST errors and stray events do not back up on a connection
// whose replies are read by cookie.
func (l *X11Link) Drain(handle func(xgb.Event)) {
	defer l.Dead.Store(true)
	for {
		ev, err := l.Conn.WaitForEvent()
		if ev == nil && err == nil {
			return
		}
		if ev != nil && handle != nil {
			handle(ev)
		}
	}
}

// Stale is a link whose server has gone, or whose session the seat has left
// while that server lingers.
func (l *X11Link) Stale() bool {
	return l.Dead.Load() || (l.vt != "" && host.CurrentVT() != l.vt)
}

// Close closes the connection, and the link is dead from then on.
func (l *X11Link) Close() {
	l.Dead.Store(true)
	l.Conn.Close()
}

// x11Screen grabs the whole root window. The capture wants BGRA, top-down,
// width*4 bytes to a row, which is exactly a ZPixmap of a 32-bits-per-pixel
// depth-24 visual on a little-endian server.
type x11Screen struct {
	*X11Link
	w, h int
}

func newX11Screen(r role.Role) (*x11Screen, error) {
	x, err := OpenX11(r, bridge.ErrNotDrawn)
	if err != nil {
		return nil, err
	}
	setup, screen := x.Setup, x.Screen
	if screen.WidthInPixels == 0 || screen.HeightInPixels == 0 {
		x.Close()
		return nil, bridge.ErrNotDrawn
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
	return &x11Screen{X11Link: x, w: int(screen.WidthInPixels), h: int(screen.HeightInPixels)}, nil
}

func (s *x11Screen) Origin() (int, int, int, int) { return 0, 0, s.w, s.h }

func (s *x11Screen) Grab() ([]byte, error) {
	// The server went, or the seat moved to another session (a sign-in, a
	// sign-out, a lock): the old server can keep answering a grab with a frozen
	// picture, so reopen on the new one rather than serve it.
	if s.Stale() {
		return nil, bridge.ErrAccessLost
	}
	reply, err := xproto.GetImage(s.Conn, xproto.ImageFormatZPixmap,
		xproto.Drawable(s.Screen.Root), 0, 0, uint16(s.w), uint16(s.h), 0xffffffff).Reply()
	// A resized desktop makes the fixed rectangle a BadMatch, which reads as
	// access lost so the capture rebuilds at the new size.
	if err != nil || len(reply.Data) < s.w*s.h*4 {
		return nil, bridge.ErrAccessLost
	}
	return reply.Data, nil
}

func (s *x11Screen) Release() {
	if s.X11Link != nil {
		s.Close()
		s.X11Link = nil
	}
}

// A Wayland session is grabbed through the compositor: a wlroots one (Hyprland,
// Sway) copies its screen out over wlr-screencopy, and GNOME's opens a PipeWire
// node. An X11 one is grabbed with a root-window GetImage.
func OpenSource(r role.Role) (grabber, error) {
	if wayland.On(r) {
		g, err := NewWlrGrabber()
		if err == nil {
			return g, nil
		}
		if !errors.Is(err, ErrNoScreencopy) {
			return nil, err
		}
		return newPipewireGrabber()
	}
	return newX11Screen(r)
}

// The display hooks. On Wayland, holding the screen awake is asking the session
// to inhibit idling and, on a wlroots desktop where nobody answers that, moving
// a virtual pointer now and then (wake_wlr_linux.go); waking it is one such
// move. On X11, holding it awake is disabling the screen-saver for the
// capture's life; waking it is a reset of the idle timer.
func keepDisplayAwake(r role.Role) {
	if wayland.On(r) {
		wayland.InhibitIdle()
		wlrKeepAwake()
		return
	}
	// Timeout 0 turns the screen-saver off; blanking and exposures keep the
	// server default.
	withX(r, func(conn *xgb.Conn) {
		xproto.SetScreenSaver(conn, 0, 0, xproto.BlankingDefault, xproto.ExposuresDefault)
	})
}

func releaseDisplay(r role.Role) {
	if wayland.On(r) {
		wayland.UninhibitIdle()
		wlrLetSleep()
		return
	}
	// -1 restores the server's own timeout.
	withX(r, func(conn *xgb.Conn) {
		xproto.SetScreenSaver(conn, -1, -1, xproto.BlankingDefault, xproto.ExposuresDefault)
	})
}

func wakeDisplay(r role.Role) {
	if wayland.On(r) {
		// An output coming back on takes a moment before it can be copied.
		if wlrNudge() {
			time.Sleep(400 * time.Millisecond)
		}
		return
	}
	withX(r, func(conn *xgb.Conn) { xproto.ForceScreenSaver(conn, xproto.ScreenSaverReset) })
}
