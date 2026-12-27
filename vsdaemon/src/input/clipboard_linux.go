package input

import (
	"errors"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wayland"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/x11"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// X11ClipboardText reads the X CLIPBOARD selection from the current owner.
func X11ClipboardText(seat bool) (string, error) {
	x, err := x11.Open(seat, errors.New("no screen to read a clipboard on"))
	if err != nil {
		return "", err
	}
	defer x.Close()
	conn, screen := x.Conn, x.Screen
	win, err := xproto.NewWindowId(conn)
	if err != nil {
		return "", err
	}
	xproto.CreateWindow(conn, screen.RootDepth, win, screen.Root,
		0, 0, 1, 1, 0, xproto.WindowClassInputOutput, screen.RootVisual, 0, nil)
	clip := intern(conn, "CLIPBOARD")
	utf8 := intern(conn, "UTF8_STRING")
	prop := intern(conn, "VS_CLIPBOARD")
	// UTF8_STRING first; an older owner may only offer XA_STRING.
	if text, ok := convert(conn, win, clip, utf8, prop); ok {
		return text, nil
	}
	if text, ok := convert(conn, win, clip, xproto.AtomString, prop); ok {
		return text, nil
	}
	return "", nil
}

// convert asks for the selection as one target and reads back the property, or
// gives up after a moment if no owner answers.
func convert(conn *xgb.Conn, win xproto.Window, sel, target, prop xproto.Atom) (string, bool) {
	xproto.ConvertSelection(conn, win, sel, target, prop, 0)
	conn.Sync()
	notified := make(chan bool, 1)
	go func() {
		for {
			ev, err := conn.WaitForEvent()
			if ev == nil && err == nil {
				notified <- false
				return
			}
			if _, ok := ev.(xproto.SelectionNotifyEvent); ok {
				notified <- true
				return
			}
		}
	}()
	select {
	case ok := <-notified:
		if !ok {
			return "", false
		}
	case <-time.After(700 * time.Millisecond):
		return "", false
	}
	// Up to a mebibyte, in the 4-byte units GetProperty counts in.
	reply, err := xproto.GetProperty(conn, true, win, prop, 0, 0, 1<<18).Reply()
	if err != nil || reply == nil || reply.ValueLen == 0 {
		return "", false
	}
	return string(reply.Value), true
}

func intern(conn *xgb.Conn, name string) xproto.Atom {
	r, err := xproto.InternAtom(conn, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0
	}
	return r.Atom
}

// ClipboardText is this process's own session's clipboard.
func ClipboardText() (string, error) {
	if wayland.On() {
		s, err := wayland.Acquire()
		if err != nil {
			// No Mutter: a wlroots desktop, reached through wl-clipboard.
			if text, ok, pasteErr := wlPaste(); ok {
				return text, pasteErr
			}
			return "", err
		}
		defer wayland.Release()
		return s.ReadSelection()
	}
	return X11ClipboardText(false)
}
