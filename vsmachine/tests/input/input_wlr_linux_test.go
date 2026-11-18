//go:build linux

package input_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
	"github.com/jezek/xgb/xproto"
	"golang.org/x/sys/unix"
)

// The wlroots injector is checked against a real compositor: a window of the
// test's own is put up, and what the injector sends is read back as that window
// receives it. In CI a headless Sway stands in for Hyprland
// (.github/workflows/build-linux.yml); without a compositor offering the
// virtual pointer and keyboard the test is skipped.

// The keymap's modifier_map names the modifier keys by XKB code, which is the
// evdev code the layout puts each on plus eight.
func TestWlrKeymap(t *testing.T) {
	want := map[xproto.Keysym]int{
		input.XkShiftL: 50, 0xffe2: 62, input.XkCapsLock: 66, input.XkControlL: 37, 0xffe4: 105,
		input.XkAltL: 64, 0xffea: 108, input.XkSuperL: 133,
	}
	codes := map[int]bool{}
	for _, k := range input.WlrLayout {
		if codes[int(k.Code)] {
			t.Errorf("evdev %d is in the layout twice", k.Code)
		}
		codes[int(k.Code)] = true
		if k.Code+8 >= input.WlrSpareFirst {
			t.Errorf("evdev %d runs into the spare codes", k.Code)
		}
		if c, ok := want[k.Syms[0]]; ok && int(k.Code)+8 != c {
			t.Errorf("keysym %#x is on XKB %d; the modifier_map says %d", k.Syms[0], k.Code+8, c)
		}
	}
	keymap := (&input.WlrInjector{}).Keymap()
	for _, c := range want {
		if !strings.Contains(keymap, fmt.Sprintf("<K%d>", c)) {
			t.Errorf("keymap has no <K%d>", c)
		}
	}
}

// testWindow is a client of the test's own with one window and the seat's
// pointer and keyboard.
type testWindow struct {
	w                                 *wayland.Conn
	surface, xdgSurface, toplevel, wm uint32
	pointer, keyboard, output         uint32
	outW, outH                        int32
	width, height                     int32
}

func openTestWindow(t *testing.T) *testWindow {
	t.Helper()
	w, err := wayland.Dial()
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	win := &testWindow{w: w}
	registry := w.NewID()
	w.Request(wayland.DisplayID, 1, registry)
	globals := map[string]wayland.Global{}
	if err := w.Roundtrip(func(ev wayland.Event) {
		if ev.Obj == registry && ev.Op == 0 {
			g := wayland.Global{Name: ev.Args.Uint(), Iface: ev.Args.String(), Version: ev.Args.Uint()}
			if _, seen := globals[g.Iface]; !seen {
				globals[g.Iface] = g
			}
		}
	}); err != nil {
		t.Fatalf("registry: %v", err)
	}
	bind := func(iface string) uint32 {
		g, ok := globals[iface]
		if !ok {
			t.Fatalf("compositor offers no %s", iface)
		}
		id, err := w.Bind(registry, g, 1)
		if err != nil {
			t.Fatalf("bind %s: %v", iface, err)
		}
		return id
	}
	compositor, shm, seat := bind("wl_compositor"), bind("wl_shm"), bind("wl_seat")
	win.wm, win.output = bind("xdg_wm_base"), bind("wl_output")
	win.pointer, win.keyboard = w.NewID(), w.NewID()
	w.Request(seat, 0, win.pointer)  // get_pointer
	w.Request(seat, 1, win.keyboard) // get_keyboard
	if err := w.Roundtrip(win.handle); err != nil {
		t.Fatalf("seat: %v", err)
	}
	if win.outW == 0 {
		t.Fatal("the output gave no size")
	}

	win.surface, win.xdgSurface = w.NewID(), w.NewID()
	win.toplevel = w.NewID()
	w.Request(compositor, 0, win.surface)                            // create_surface
	w.Request(win.wm, 2, win.xdgSurface, win.surface)                // get_xdg_surface
	w.Request(win.xdgSurface, 1, win.toplevel)                       // get_toplevel
	w.Request(win.toplevel, 2, "viewscale input test")               // set_title
	w.Request(win.toplevel, 11, uint32(0))                           // set_fullscreen, on whichever output
	w.Request(win.surface, 6)                                        // commit
	win.next(t, "the first configure", func(ev wayland.Event) bool { // xdg_surface.configure, answered by handle
		return ev.Obj == win.xdgSurface && ev.Op == 0
	})
	// Full screen, so the window is the output and every position on it is on
	// the window.
	if win.width == 0 || win.height == 0 {
		win.width, win.height = win.outW, win.outH
	}

	size := int(win.width * win.height * 4)
	fd, err := unix.MemfdCreate("viewscale-test", unix.MFD_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	unix.Ftruncate(fd, int64(size))
	pool, buffer := w.NewID(), w.NewID()
	w.Request(shm, 0, pool, wayland.FD(fd), int32(size))                                // create_pool
	w.Request(pool, 0, buffer, int32(0), win.width, win.height, win.width*4, uint32(1)) // create_buffer, XRGB8888
	w.Request(win.surface, 1, buffer, int32(0), int32(0))                               // attach
	w.Request(win.surface, 2, int32(0), int32(0), win.width, win.height)                // damage
	w.Request(win.surface, 6)                                                           // commit
	win.next(t, "keyboard focus", func(ev wayland.Event) bool { return ev.Obj == win.keyboard && ev.Op == 1 })
	return win
}

// handle answers what the compositor asks of every client and notes sizes.
func (win *testWindow) handle(ev wayland.Event) {
	a := ev.Args
	switch {
	case ev.Obj == win.wm && ev.Op == 0: // ping
		win.w.Request(win.wm, 3, a.Uint()) // pong
	case ev.Obj == win.xdgSurface && ev.Op == 0: // configure
		win.w.Request(win.xdgSurface, 4, a.Uint()) // ack_configure
	case ev.Obj == win.output && ev.Op == 1: // mode: flags, width, height, refresh
		if a.Uint()&1 != 0 {
			win.outW, win.outH = a.Int(), a.Int()
		}
	case ev.Obj == win.toplevel && ev.Op == 0: // configure: width, height, states
		if w, h := a.Int(), a.Int(); w > 0 && h > 0 {
			win.width, win.height = w, h
		}
	}
}

// next reads events until one is wanted, failing after a few seconds.
func (win *testWindow) next(t *testing.T, what string, want func(wayland.Event) bool) wayland.Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ev, err := win.w.Event(deadline)
		if err != nil {
			t.Fatalf("waiting for %s: %v", what, err)
		}
		win.handle(ev)
		if want(ev) {
			return ev
		}
	}
}

// pointerX is where the pointer comes to rest on the window, read from the
// enter and motion events that follow a move.
func (win *testWindow) pointerX(t *testing.T) float64 {
	t.Helper()
	x := func(ev wayland.Event) float64 {
		a := ev.Args
		a.Uint() // serial or time
		if ev.Op == 0 {
			a.Uint() // surface
		}
		return float64(a.Int()) / 256
	}
	moved := func(ev wayland.Event) bool { return ev.Obj == win.pointer && (ev.Op == 0 || ev.Op == 2) }
	last := x(win.next(t, "the pointer", moved))
	for {
		ev, err := win.w.Event(time.Now().Add(300 * time.Millisecond))
		if err != nil {
			return last
		}
		win.handle(ev)
		if moved(ev) {
			last = x(ev)
		}
	}
}

// keyEvent is a wl_keyboard.keymap, .key or .modifiers as "keymap",
// "key 30 down" or "mods 1".
func (win *testWindow) keyEvent(ev wayland.Event) string {
	a := ev.Args
	switch {
	case ev.Obj == win.keyboard && ev.Op == 0:
		return "keymap"
	case ev.Obj == win.keyboard && ev.Op == 3: // key: serial, time, key, state
		a.Uint()
		a.Uint()
		code, state := a.Uint(), "up"
		if a.Uint() == 1 {
			state = "down"
		}
		return fmt.Sprintf("key %d %s", code, state)
	case ev.Obj == win.keyboard && ev.Op == 4: // modifiers: serial, depressed, ...
		a.Uint()
		return fmt.Sprintf("mods %d", a.Uint())
	}
	return ""
}

// keys waits for each of want in order, skipping anything else the keyboard
// says between them.
func (win *testWindow) keys(t *testing.T, want ...string) {
	t.Helper()
	var seen []string
	for _, w := range want {
		win.next(t, w+" (after "+strings.Join(seen, ", ")+")", func(ev wayland.Event) bool {
			k := win.keyEvent(ev)
			if k != "" {
				seen = append(seen, k)
			}
			return k == w
		})
	}
}

func TestWlrInput(t *testing.T) {
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("no WAYLAND_DISPLAY")
	}
	// The injector first, so the seat has a pointer and a keyboard for the
	// window to ask for.
	inj, err := input.NewWlrInjector()
	if errors.Is(err, input.ErrNoVirtualInput) {
		t.Skip("compositor makes no virtual pointer or keyboard")
	}
	if err != nil {
		t.Fatalf("newWlrInjector: %v", err)
	}
	win := openTestWindow(t)
	defer win.w.Close()
	t.Logf("output %dx%d, window %dx%d", win.outW, win.outH, win.width, win.height)
	inject := func(events ...wire.InputEvent) {
		t.Helper()
		if err := inj.Inject(events); err != nil {
			t.Fatalf("Inject %+v: %v", events, err)
		}
	}

	// A position is a share of the output: a quarter and three quarters across
	// are half the output's width apart wherever the window sits.
	inject(wire.InputEvent{Type: "move", X: 0.25, Y: 0.5})
	left := win.pointerX(t)
	inject(wire.InputEvent{Type: "move", X: 0.75, Y: 0.5})
	right := win.pointerX(t)
	if d := right - left - float64(win.outW)/2; d < -2 || d > 2 {
		t.Fatalf("pointer went from %.1f to %.1f on a %d-wide output; want %d apart", left, right, win.outW, win.outW/2)
	}

	inject(wire.InputEvent{Type: "click", X: 0.5, Y: 0.5})
	for _, state := range []uint32{1, 0} {
		ev := win.next(t, "a left button", func(ev wayland.Event) bool { return ev.Obj == win.pointer && ev.Op == 3 })
		ev.Args.Uint()
		ev.Args.Uint()
		if b, s := ev.Args.Uint(), ev.Args.Uint(); b != wayland.BtnLeft || s != state {
			t.Fatalf("button %#x state %d, want %#x state %d", b, s, wayland.BtnLeft, state)
		}
	}

	inject(wire.InputEvent{Type: "scroll", X: 0.5, Y: 0.5, Notch: 1})
	ev := win.next(t, "a scroll", func(ev wayland.Event) bool { return ev.Obj == win.pointer && ev.Op == 4 })
	ev.Args.Uint()
	if axis, v := ev.Args.Uint(), ev.Args.Int(); axis != 0 || v >= 0 {
		t.Fatalf("scroll up arrived as axis %d value %d; want vertical and negative", axis, v)
	}

	// A, S, Ctrl and Shift are evdev 30, 31, 29 and 42; a character the US
	// layout has no key for is on the first spare code, evdev 202, and its
	// keymap reaches the window before it does.
	inject(wire.InputEvent{Type: "type", Text: "aA"})
	win.keys(t, "key 30 down", "key 30 up", "mods 1", "key 30 down", "key 30 up", "mods 0")
	inject(wire.InputEvent{Type: "key", Key: "ctrl+s"})
	win.keys(t, "key 29 down", "mods 4", "key 31 down", "key 31 up", "key 29 up", "mods 0")
	inject(wire.InputEvent{Type: "key", Key: "ctrl+shift+t"})
	win.keys(t, "mods 5", "key 20 down", "key 20 up", "mods 0")
	inject(wire.InputEvent{Type: "type", Text: "é"})
	win.keys(t, "keymap", "key 202 down", "key 202 up")
}

// fakeWlr is an injector on one end of a socket pair whose other end reads and
// drops everything, as a compositor taking every request would: no window and
// no compositor needed, and every keyboard made is an id handed out.
func fakeWlr(t *testing.T) *input.WlrInjector {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	conns := make([]*net.UnixConn, 2)
	for i, fd := range fds {
		c, err := net.FileConn(os.NewFile(uintptr(fd), "pair"))
		if err != nil {
			t.Fatal(err)
		}
		conns[i] = c.(*net.UnixConn)
	}
	go io.Copy(io.Discard, conns[1])
	t.Cleanup(func() { conns[1].Close() })
	inj := &input.WlrInjector{W: &wayland.Conn{C: conns[0], Next: 10, Buf: make([]byte, 4096)}, Dead: new(atomic.Bool),
		Start: time.Now(), Pointer: 3, Seat: 4, Keyboards: 5}
	inj.LayOut()
	inj.NewKeyboard()
	return inj
}

// One list typing 100 different characters the layout has no key for makes a
// keyboard per 40 of them, not one per character; characters already on a
// spare code make none.
func TestWlrTypeGroupsSpares(t *testing.T) {
	inj := fakeWlr(t)
	var text []rune
	for r := rune(0x4e00); len(text) < 100; r++ {
		text = append(text, r)
	}
	made := inj.W.Next
	if err := inj.Inject([]wire.InputEvent{{Type: "type", Text: string(text)}}); err != nil {
		t.Fatal(err)
	}
	if n := inj.W.Next - made; n != 3 {
		t.Fatalf("%d keyboards for 100 characters, want 3", n)
	}
	// The last stretch's twenty, again and again, are all on the keyboard now.
	again := strings.Repeat(string(text[80:]), 10)
	made = inj.W.Next
	if err := inj.Inject([]wire.InputEvent{{Type: "type", Text: again}}); err != nil {
		t.Fatal(err)
	}
	if n := inj.W.Next - made; n != 0 {
		t.Fatalf("%d keyboards for characters already placed, want none", n)
	}
	// A control character is not typed, and makes no keyboard either.
	made = inj.W.Next
	if err := inj.Inject([]wire.InputEvent{{Type: "type", Text: "\x01\x02\x1b"}}); err != nil {
		t.Fatal(err)
	}
	if n := inj.W.Next - made; n != 0 {
		t.Fatalf("%d keyboards for control characters, want none", n)
	}
}

// Past WlrOffLayout characters off the layout, the list is refused whole.
func TestWlrOffLayoutCapped(t *testing.T) {
	inj := fakeWlr(t)
	made := inj.W.Next
	err := inj.Inject([]wire.InputEvent{{Type: "type", Text: strings.Repeat("é", input.WlrOffLayout+1)}})
	if !errors.Is(err, input.ErrOffLayout) || inj.W.Next != made {
		t.Fatalf("got %v and %d keyboards", err, inj.W.Next-made)
	}
	if err := inj.Inject([]wire.InputEvent{{Type: "type", Text: strings.Repeat("é", input.WlrOffLayout)}}); err != nil {
		t.Fatal(err)
	}
}

// Close lets go of a key held down, and takes no input after.
func TestWlrCloseLetsGo(t *testing.T) {
	inj := fakeWlr(t)
	if err := inj.Inject([]wire.InputEvent{{Type: "key_down", Key: "shift"}, {Type: "mouse_down", X: 0.5, Y: 0.5}}); err != nil {
		t.Fatal(err)
	}
	if len(inj.Down) != 1 {
		t.Fatalf("%d keys down", len(inj.Down))
	}
	inj.Close()
	if len(inj.Down) != 0 {
		t.Fatalf("%d keys still down after Close", len(inj.Down))
	}
	if err := inj.Inject([]wire.InputEvent{{Type: "move", X: 0.1, Y: 0.1}}); !errors.Is(err, input.ErrInputClosed) {
		t.Fatalf("after Close: %v", err)
	}
}
