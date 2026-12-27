//go:build linux

package screen

import (
	"context"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/x11"
	"github.com/godbus/dbus/v5"
)

// AT-SPI2 state bit positions (AtspiStateType).
const (
	atspiStateActive  = 1
	atspiStateChecked = 4
	atspiStateFocused = 12
	atspiStateShowing = 25
	atspiStateVisible = 30
)

// perCallLimit bounds any single D-Bus call so one hung application cannot
// spend the whole ReadLimit budget.
const atspiCallLimit = 500 * time.Millisecond

type atspiRef struct {
	Bus  string
	Path dbus.ObjectPath
}

type atspiRect struct {
	X, Y, W, H int32
}

// Read walks the Linux desktop's AT-SPI2 accessibility tree on the caller's
// session bus and returns visible elements with normalized 0..1 coordinates.
func Read() (wire.ScreenReadResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ReadLimit)
	defer cancel()

	sw, sh := linuxScreenSize()

	sess, err := dbus.ConnectSessionBus()
	if err != nil {
		return wire.ScreenReadResult{}, wire.FeatureUnavailable("no_accessibility", "Screen read", "session bus unavailable")
	}
	defer sess.Close()

	var addr string
	cctx, ccancel := context.WithTimeout(ctx, atspiCallLimit)
	err = sess.Object("org.a11y.Bus", "/org/a11y/bus").CallWithContext(cctx, "org.a11y.Bus.GetAddress", 0).Store(&addr)
	ccancel()
	if err != nil || addr == "" {
		return wire.ScreenReadResult{}, wire.FeatureUnavailable("no_accessibility", "Screen read", "AT-SPI2 accessibility bus unavailable")
	}

	bus, err := dbus.Dial(addr)
	if err != nil {
		return wire.ScreenReadResult{}, wire.FeatureUnavailable("no_accessibility", "Screen read", "could not reach AT-SPI2 bus")
	}
	defer bus.Close()
	if err := bus.Auth(nil); err != nil {
		return wire.ScreenReadResult{}, wire.FeatureUnavailable("no_accessibility", "Screen read", "AT-SPI2 authentication failed")
	}
	if err := bus.Hello(); err != nil {
		return wire.ScreenReadResult{}, wire.FeatureUnavailable("no_accessibility", "Screen read", "AT-SPI2 handshake failed")
	}

	w := &atspiWalker{ctx: ctx, bus: bus, sw: sw, sh: sh, visited: map[atspiRef]bool{}}
	root := atspiRef{Bus: "org.a11y.atspi.Registry", Path: "/org/a11y/atspi/accessible/root"}
	apps := w.children(root)

	// Collect top-level windows across applications, walking active windows
	// first so the focused window is never dropped if we hit a11yMaxElements.
	var activeWins, otherWins []atspiRef
	for _, app := range apps {
		if ctx.Err() != nil {
			break
		}
		for _, win := range w.children(app) {
			if ctx.Err() != nil {
				break
			}
			states := w.states(win)
			if len(states) > 0 && !atspiHasState(states, atspiStateShowing) && !atspiHasState(states, atspiStateVisible) {
				continue
			}
			if w.sw == 0 || w.sh == 0 {
				if r, ok := w.extents(win); ok {
					if int(r.X+r.W) > w.sw {
						w.sw = int(r.X + r.W)
					}
					if int(r.Y+r.H) > w.sh {
						w.sh = int(r.Y + r.H)
					}
				}
			}
			if atspiHasState(states, atspiStateActive) {
				activeWins = append(activeWins, win)
			} else {
				otherWins = append(otherWins, win)
			}
		}
	}

	for _, win := range append(activeWins, otherWins...) {
		if ctx.Err() != nil || w.truncated {
			break
		}
		w.walk(win, 0)
	}

	out := wire.ScreenReadResult{
		Width:     w.sw,
		Height:    w.sh,
		Elements:  w.out,
		Truncated: w.truncated,
	}
	if out.Elements == nil {
		out.Elements = []wire.ScreenElement{}
	}
	return out, nil
}

func linuxScreenSize() (int, int) {
	link, err := x11.Open(false, wire.ErrNotDrawn)
	if err != nil {
		return 0, 0
	}
	w, h := int(link.Screen.WidthInPixels), int(link.Screen.HeightInPixels)
	link.Close()
	return w, h
}

type atspiWalker struct {
	ctx       context.Context
	bus       *dbus.Conn
	sw, sh    int
	visited   map[atspiRef]bool
	out       []wire.ScreenElement
	truncated bool
}

func (w *atspiWalker) call(ref atspiRef, method string, args ...any) *dbus.Call {
	cctx, cancel := context.WithTimeout(w.ctx, atspiCallLimit)
	defer cancel()
	return w.bus.Object(ref.Bus, ref.Path).CallWithContext(cctx, method, 0, args...)
}

func (w *atspiWalker) children(ref atspiRef) []atspiRef {
	var kids []atspiRef
	if err := w.call(ref, "org.a11y.atspi.Accessible.GetChildren").Store(&kids); err != nil {
		return nil
	}
	return kids
}

func (w *atspiWalker) states(ref atspiRef) []uint32 {
	var st []uint32
	if err := w.call(ref, "org.a11y.atspi.Accessible.GetState").Store(&st); err != nil {
		return nil
	}
	return st
}

func (w *atspiWalker) extents(ref atspiRef) (atspiRect, bool) {
	var r atspiRect
	// 0 = ATSPI_COORD_TYPE_SCREEN.
	if err := w.call(ref, "org.a11y.atspi.Component.GetExtents", uint32(0)).Store(&r); err != nil {
		return atspiRect{}, false
	}
	return r, true
}

func (w *atspiWalker) propString(ref atspiRef, iface, prop string) string {
	var v dbus.Variant
	if err := w.call(ref, "org.freedesktop.DBus.Properties.Get", iface, prop).Store(&v); err != nil {
		return ""
	}
	s, _ := v.Value().(string)
	return s
}

func (w *atspiWalker) roleName(ref atspiRef) string {
	var role string
	if err := w.call(ref, "org.a11y.atspi.Accessible.GetRoleName").Store(&role); err != nil {
		return ""
	}
	return normalizeATSpiroRole(role)
}

func (w *atspiWalker) textValue(ref atspiRef) string {
	var text string
	if err := w.call(ref, "org.a11y.atspi.Text.GetText", int32(0), int32(a11yMaxText)).Store(&text); err != nil {
		return ""
	}
	return ClipText(text)
}

func (w *atspiWalker) walk(ref atspiRef, depth int) {
	if w.ctx.Err() != nil || depth > a11yMaxDepth || w.truncated {
		return
	}
	if ref.Bus == "" || ref.Path == "" || w.visited[ref] {
		return
	}
	w.visited[ref] = true

	states := w.states(ref)
	if len(states) > 0 && !atspiHasState(states, atspiStateShowing) && !atspiHasState(states, atspiStateVisible) {
		return
	}

	role := w.roleName(ref)
	name := ClipText(w.propString(ref, "org.a11y.atspi.Accessible", "Name"))

	var val string
	if role == "textbox" || role == "spinbutton" || role == "combobox" || role == "terminal" {
		val = w.textValue(ref)
		if val == name {
			val = ""
		}
	}

	emit := role != "" && (!a11yContainerRole(role) || name != "" || val != "")
	if emit && w.sw > 0 && w.sh > 0 {
		if r, ok := w.extents(ref); ok {
			if x, y, rw, rh, inside := NormalizeBox(0, 0, w.sw, w.sh, int(r.X), int(r.Y), int(r.W), int(r.H)); inside {
				if len(w.out) >= a11yMaxElements {
					w.truncated = true
					return
				}
				el := wire.ScreenElement{
					Role:    role,
					Name:    name,
					Value:   val,
					X:       x,
					Y:       y,
					W:       rw,
					H:       rh,
					Focused: atspiHasState(states, atspiStateFocused),
				}
				if role == "checkbox" || role == "radio" || role == "toggle" || role == "switch" {
					c := atspiHasState(states, atspiStateChecked)
					el.Checked = &c
				}
				w.out = append(w.out, el)
			}
		}
	}

	for _, child := range w.children(ref) {
		if w.ctx.Err() != nil || w.truncated {
			return
		}
		w.walk(child, depth+1)
	}
}

func atspiHasState(states []uint32, bit uint) bool {
	idx := int(bit / 32)
	return idx < len(states) && states[idx]&(1<<(bit%32)) != 0
}

func normalizeATSpiroRole(raw string) string {
	r := strings.ToLower(strings.TrimSpace(raw))
	switch r {
	case "push button":
		return "button"
	case "toggle button":
		return "toggle"
	case "check box", "check menu item":
		return "checkbox"
	case "radio button", "radio menu item":
		return "radio"
	case "combo box":
		return "combobox"
	case "entry", "text":
		return "textbox"
	case "password text":
		return "password"
	case "spin button":
		return "spinbutton"
	case "menu item":
		return "menuitem"
	case "menu bar":
		return "menubar"
	case "page tab":
		return "tab"
	case "page tab list":
		return "tab_list"
	case "frame":
		return "window"
	case "list item":
		return "listitem"
	case "tree item":
		return "treeitem"
	case "scroll pane":
		return "scroll_pane"
	case "scroll bar":
		return "scrollbar"
	case "status bar":
		return "statusbar"
	case "tool bar":
		return "toolbar"
	case "table cell":
		return "cell"
	default:
		return strings.ReplaceAll(r, " ", "_")
	}
}
