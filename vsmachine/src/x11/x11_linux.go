// Package x11 is a connection to the X server a session draws on, as the
// screen grab, the injector and the clipboard owner each hold one.
package x11

import (
	"os"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// Dial opens a connection to the X server this session draws on. It reads
// DISPLAY and the Xauthority the way any X client does; a temporary session
// has both in its environment.
func Dial(r role.Role) (*xgb.Conn, error) {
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

// With runs do on a connection of its own to the X server, closed after. A
// server that cannot be reached is left alone.
func With(r role.Role, do func(*xgb.Conn)) {
	conn, err := Dial(r)
	if err != nil {
		return
	}
	defer conn.Close()
	do(conn)
}

// Link is a connection held open to the X server, as the screen grab, the
// injector and the clipboard owner each hold one, with its default screen and
// what it takes to tell it has gone stale.
type Link struct {
	Conn   *xgb.Conn
	Setup  *xproto.SetupInfo
	Screen *xproto.ScreenInfo
	// vt is the virtual terminal it was opened on, for the computer's Device to
	// tell when the seat has moved to another session; dead is set once the
	// connection has closed.
	vt   string
	Dead atomic.Bool
}

// Open opens a link on the X server this session draws on: for the
// computer's Device, the seat's active one. A server with no default screen
// is noScreen.
func Open(r role.Role, noScreen error) (*Link, error) {
	conn, err := Dial(r)
	if err != nil {
		return nil, err
	}
	setup := xproto.Setup(conn)
	screen := setup.DefaultScreen(conn)
	if screen == nil {
		conn.Close()
		return nil, noScreen
	}
	l := &Link{Conn: conn, Setup: setup, Screen: screen}
	if r.Outside() {
		l.vt = host.CurrentVT()
	}
	return l, nil
}

// Drain hands each event that arrives on the link to handle, nil for none,
// until the connection closes, and then marks the link dead. Every link is
// drained, so XTEST errors and stray events do not back up on a connection
// whose replies are read by cookie.
func (l *Link) Drain(handle func(xgb.Event)) {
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
func (l *Link) Stale() bool {
	return l.Dead.Load() || (l.vt != "" && host.CurrentVT() != l.vt)
}

// Close closes the connection, and the link is dead from then on.
func (l *Link) Close() {
	l.Dead.Store(true)
	l.Conn.Close()
}
