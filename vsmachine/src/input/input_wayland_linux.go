//go:build linux

package input

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
	"github.com/jezek/xgb/xproto"
)

// Pointer and keyboard on a Wayland session, over Mutter's RemoteDesktop. Unlike
// XTEST, this speaks keysyms directly -- the compositor resolves each to a key
// and holds shift itself -- so the keysym tables from the X11 injector are reused
// as-is and no keycode mapping is needed.
type waylandInjector struct {
	s      *wayland.Session
	mu     sync.Mutex
	held   HeldInput
	closed bool
}

func newWaylandInjector() (Injector, error) {
	s, err := wayland.Acquire()
	if err != nil {
		return nil, err
	}
	return &waylandInjector{s: s}, nil
}

// waylandSink is the compositor as drive sees it.
type waylandSink struct{ s *wayland.Session }

var waylandButtons = map[string]int32{"left": wayland.BtnLeft, "middle": wayland.BtnMiddle, "right": wayland.BtnRight}

func (w *waylandInjector) Inject(events []wire.InputEvent) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrInputClosed
	}
	w.held.Note(events)
	return drive(events, waylandSink{w.s})
}

// Close lets go of what its input held and of its hold on the Mutter session,
// which ends with the last of them.
func (w *waylandInjector) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	w.closed = true
	w.held.LetGo(func(events []wire.InputEvent) error { return drive(events, waylandSink{w.s}) })
	wayland.Release()
}

func (w waylandSink) move(x, y float64) { w.s.PointerMotion(x, y) }

func (w waylandSink) press(button string, downs []bool) {
	for _, down := range downs {
		w.s.PointerButton(waylandButtons[button], down)
	}
}

func (w waylandSink) scroll(notch float64) {
	steps := int32(notch + 0.5)
	if notch < 0 {
		steps = int32(notch - 0.5)
	}
	if steps == 0 {
		steps = 1
		if notch < 0 {
			steps = -1
		}
	}
	if steps < 0 {
		for i := int32(0); i < -steps; i++ {
			w.s.Axis(-1)
		}
		return
	}
	for i := int32(0); i < steps; i++ {
		w.s.Axis(1)
	}
}

func (w waylandSink) typeText(text string) {
	for _, r := range text {
		if ks := keysymFor(r); ks != 0 {
			w.s.Keysym(uint32(ks), true)
			w.s.Keysym(uint32(ks), false)
		}
	}
}

// key reads "ctrl+s", "enter", "a" into keysyms and presses them; the
// compositor applies whatever level a keysym needs.
func (w waylandSink) key(kind, name string) error {
	parts := strokeParts(name)
	var mods []xproto.Keysym
	var key xproto.Keysym
	have := false
	for i, part := range parts {
		if ks, ok := modifierKeys[part]; ok {
			if i < len(parts)-1 {
				mods = append(mods, ks)
			} else {
				key, have = ks, true
			}
			continue
		}
		if ks, ok := namedKeys[part]; ok {
			key, have = ks, true
			continue
		}
		if n := functionKey(part); n != 0 {
			key, have = xproto.Keysym(uint32(xkF1)+uint32(n)-1), true
			continue
		}
		runes := []rune(part)
		if len(runes) != 1 {
			return wire.Unknown(wire.CodeFailed, "key", name)
		}
		key, have = keysymFor(runes[0]), true
	}
	if !have {
		return wire.Unknown(wire.CodeFailed, "key", name)
	}
	pressStroke(kind, mods, key, func(k xproto.Keysym, down bool) { w.s.Keysym(uint32(k), down) })
	return nil
}

func (w waylandSink) wait(ms int) error {
	time.Sleep(time.Duration(ms) * time.Millisecond)
	return nil
}
