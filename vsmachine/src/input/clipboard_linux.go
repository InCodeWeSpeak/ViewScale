package input

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"errors"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// The session's clipboard, over the X CLIPBOARD (and PRIMARY) selection.
//
// Reading asks whoever owns the selection for its text. Writing means becoming
// the owner and answering the requests other clients make, which needs a
// connection that stays up with an event loop on it -- so one owner is kept and
// reads open their own short-lived connection. The owner follows the session the
// way the capture and the injector do: when its X server goes (GDM restarting
// the desktop) or the seat moves to another session, it is opened again on the
// one now there, rather than holding a clipboard nobody can see.

// ---- writing: own the selection ----

// xclip is the selection owner. Its link going stale means the computer's
// Device must open the owner again on the session now on the seat.
type xclip struct {
	*screen.X11Link
	win xproto.Window

	mu   sync.Mutex
	text string
	owns bool

	clip, primary, utf8, targets, prop, atomAtom xproto.Atom
}

var (
	clipMu  sync.Mutex
	clipOwn *xclip
)

// clipboardOwner is the selection-owning connection, opened on the session now
// on the seat, and opened again when the one held has gone stale.
func clipboardOwner(r role.Role) (*xclip, error) {
	clipMu.Lock()
	defer clipMu.Unlock()
	if c := clipOwn; c != nil {
		if !c.Stale() {
			return c, nil
		}
		// Closing makes a round trip, which a server left behind may never answer.
		go c.Close()
		clipOwn = nil
	}
	x, err := screen.OpenX11(r, errors.New("no screen to own a clipboard on"))
	if err != nil {
		return nil, err
	}
	conn, screen := x.Conn, x.Screen
	win, err := xproto.NewWindowId(conn)
	if err != nil {
		x.Close()
		return nil, err
	}
	xproto.CreateWindow(conn, screen.RootDepth, win, screen.Root,
		0, 0, 1, 1, 0, xproto.WindowClassInputOutput, screen.RootVisual, 0, nil)
	c := &xclip{
		X11Link: x, win: win,
		clip:     intern(conn, "CLIPBOARD"),
		primary:  xproto.AtomPrimary,
		utf8:     intern(conn, "UTF8_STRING"),
		targets:  intern(conn, "TARGETS"),
		prop:     intern(conn, "VS_CLIPBOARD"),
		atomAtom: xproto.AtomAtom,
	}
	clipOwn = c
	go c.Drain(c.event)
	return c, nil
}

func X11SetClipboard(r role.Role, text string) error {
	// A server that went a moment ago may not have been noticed yet: taking the
	// selection fails on its connection, and the second try opens on the new one.
	for try := 0; ; try++ {
		c, err := clipboardOwner(r)
		if err != nil {
			return err
		}
		if c.take(text) {
			return nil
		}
		c.Dead.Store(true)
		if try == 1 {
			return wire.Failed("clipboard_unreachable", "Clipboard write", "X selection not taken")
		}
	}
}

// take makes this connection the owner of both selections, holding text for
// whoever asks. A request on a connection whose server has gone fails silently,
// so the ownership is asked back to be sure the server took it.
func (c *xclip) take(text string) bool {
	c.mu.Lock()
	c.text = text
	c.owns = true
	c.mu.Unlock()
	xproto.SetSelectionOwner(c.Conn, c.win, c.clip, 0)
	xproto.SetSelectionOwner(c.Conn, c.win, c.primary, 0)
	if _, err := xproto.GetSelectionOwner(c.Conn, c.clip).Reply(); err != nil {
		c.mu.Lock()
		c.owns = false
		c.mu.Unlock()
		return false
	}
	return true
}

// event is one on the owner's link: a request another client makes of the
// selection we own, answered, or word that somebody else took it.
func (c *xclip) event(ev xgb.Event) {
	switch e := ev.(type) {
	case xproto.SelectionRequestEvent:
		c.answer(e)
	case xproto.SelectionClearEvent:
		// Somebody else took the clipboard.
		c.mu.Lock()
		c.owns = false
		c.mu.Unlock()
	}
}

func (c *xclip) answer(e xproto.SelectionRequestEvent) {
	prop := e.Property
	if prop == 0 {
		// An obsolete client leaves the property blank and expects the target's name.
		prop = e.Target
	}
	deny := func() {
		c.tell(e, 0)
	}
	switch e.Target {
	case c.targets:
		list := []xproto.Atom{c.targets, c.utf8, xproto.AtomString}
		data := make([]byte, 4*len(list))
		for i, a := range list {
			xgb.Put32(data[i*4:], uint32(a))
		}
		xproto.ChangeProperty(c.Conn, xproto.PropModeReplace, e.Requestor, prop,
			c.atomAtom, 32, uint32(len(list)), data)
		c.tell(e, prop)
	case c.utf8, xproto.AtomString:
		c.mu.Lock()
		text := c.text
		c.mu.Unlock()
		b := []byte(text)
		xproto.ChangeProperty(c.Conn, xproto.PropModeReplace, e.Requestor, prop,
			e.Target, 8, uint32(len(b)), b)
		c.tell(e, prop)
	default:
		deny()
	}
}

// tell sends the SelectionNotify that closes a request, with prop 0 for a refusal.
func (c *xclip) tell(e xproto.SelectionRequestEvent, prop xproto.Atom) {
	notify := xproto.SelectionNotifyEvent{
		Time: e.Time, Requestor: e.Requestor, Selection: e.Selection,
		Target: e.Target, Property: prop,
	}
	xproto.SendEvent(c.Conn, false, e.Requestor, 0, string(notify.Bytes()))
	c.Conn.Sync()
}

// ---- reading: ask the owner ----

func X11ClipboardText(r role.Role) (string, error) {
	// If we are the owner, answer from what we last put there rather than round-trip
	// to ourselves.
	if c, _ := clipboardOwner(r); c != nil {
		c.mu.Lock()
		owns, text := c.owns, c.text
		c.mu.Unlock()
		if owns {
			return text, nil
		}
	}
	x, err := screen.OpenX11(r, errors.New("no screen to read a clipboard on"))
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

// ClipboardText and SetClipboardText are this process's own session's
// clipboard, which for the service is the seat's X server's.
func ClipboardText(r role.Role) (string, error) {
	if wayland.On(r) {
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
	return X11ClipboardText(r)
}

func SetClipboardText(r role.Role, text string) error {
	if wayland.On(r) {
		s, err := wayland.Acquire()
		if err != nil {
			if ok, copyErr := wlCopy(text); ok {
				return copyErr
			}
			return err
		}
		defer wayland.Release()
		return s.SetSelection(text)
	}
	return X11SetClipboard(r, text)
}
