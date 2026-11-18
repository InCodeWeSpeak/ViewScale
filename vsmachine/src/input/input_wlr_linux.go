//go:build linux

package input

import (
	"strconv"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
	"github.com/jezek/xgb/xproto"
	"golang.org/x/sys/unix"
)

// Pointer and keyboard on a wlroots desktop -- Hyprland (Omarchy's), Sway,
// river, Wayfire -- which has no Mutter to take input over D-Bus but makes a
// pointer and a keyboard for any client that asks: zwlr_virtual_pointer_v1 and
// zwp_virtual_keyboard_v1, the protocols wtype and ydotool's Wayland cousins
// use. Both are spoken over the Wayland client in waylandwire_linux.go.
//
// A virtual keyboard sends key codes, not keysyms, and brings its own XKB
// keymap for the compositor and every application to read them by. Ours is a US
// layout on the usual evdev codes, so a shortcut an application reads by key
// position lands where it would from a real keyboard; a character that layout
// has no key for is given a spare code, and a new keyboard brings the keymap
// that says so.

// ErrNoVirtualInput is a compositor that makes no virtual pointer or keyboard --
// GNOME's does not -- so input goes through Mutter instead.
var ErrNoVirtualInput = errors.New("no wlroots virtual input")

// The real modifiers' bits in an XKB state, the same in every keymap.
const (
	xkbShift   = 1 << 0
	xkbLock    = 1 << 1
	xkbControl = 1 << 2
	xkbMod1    = 1 << 3
	xkbMod4    = 1 << 6
)

// wlrKey is one key of the keymap: its evdev code and its keysyms unshifted and
// shifted, the second zero for a key with one level.
type wlrKey struct {
	Code uint8
	Syms [2]xproto.Keysym
}

// WlrLayout is the US keyboard, by evdev code.
var WlrLayout = func() []wlrKey {
	keys := []wlrKey{
		{1, [2]xproto.Keysym{xkEscape}}, {14, [2]xproto.Keysym{xkBackSpace}},
		{15, [2]xproto.Keysym{xkTab}}, {28, [2]xproto.Keysym{xkReturn}},
		{29, [2]xproto.Keysym{XkControlL}}, {42, [2]xproto.Keysym{XkShiftL}},
		{54, [2]xproto.Keysym{0xffe2}}, {56, [2]xproto.Keysym{XkAltL}},
		{57, [2]xproto.Keysym{xkSpace}}, {58, [2]xproto.Keysym{XkCapsLock}},
		{97, [2]xproto.Keysym{0xffe4}}, {99, [2]xproto.Keysym{xkPrint}},
		{100, [2]xproto.Keysym{0xffea}}, {102, [2]xproto.Keysym{xkHome}},
		{103, [2]xproto.Keysym{xkUp}}, {104, [2]xproto.Keysym{xkPrior}},
		{105, [2]xproto.Keysym{xkLeft}}, {106, [2]xproto.Keysym{xkRight}},
		{107, [2]xproto.Keysym{xkEnd}}, {108, [2]xproto.Keysym{xkDown}},
		{109, [2]xproto.Keysym{xkNext}}, {110, [2]xproto.Keysym{xkInsert}},
		{111, [2]xproto.Keysym{xkDelete}}, {125, [2]xproto.Keysym{XkSuperL}},
		{127, [2]xproto.Keysym{xkMenu}},
	}
	// Rows of characters, unshifted then shifted, from the evdev code each row
	// starts at.
	rows := []struct {
		code           uint8
		plain, shifted string
	}{
		{2, "1234567890-=", "!@#$%^&*()_+"},
		{16, "qwertyuiop[]", "QWERTYUIOP{}"},
		{30, "asdfghjkl;'`", "ASDFGHJKL:\"~"},
		{43, "\\zxcvbnm,./", "|ZXCVBNM<>?"},
	}
	for _, r := range rows {
		shifted := []rune(r.shifted)
		for i, c := range []rune(r.plain) {
			keys = append(keys, wlrKey{r.code + uint8(i), [2]xproto.Keysym{keysymFor(c), keysymFor(shifted[i])}})
		}
	}
	// F1 to F10 run from 59, F11 and F12 sit at 87, and F13 to F24 from 183.
	for n := 1; n <= 24; n++ {
		code := 58 + n
		switch {
		case n > 12:
			code = 170 + n
		case n > 10:
			code = 76 + n
		}
		keys = append(keys, wlrKey{uint8(code), [2]xproto.Keysym{xproto.Keysym(uint32(xkF1) + uint32(n) - 1)}})
	}
	return keys
}()

// Spare codes for characters the layout has no key for, used in turn: XKB codes
// past every key the layout has.
const (
	WlrSpareFirst = 210
	wlrSpareCount = 40
)

// wlrModifiers is the modifier each modifier keysym holds.
var wlrModifiers = map[xproto.Keysym]uint32{
	XkShiftL: xkbShift, 0xffe2: xkbShift, XkControlL: xkbControl, 0xffe4: xkbControl,
	XkAltL: xkbMod1, 0xffea: xkbMod1, XkSuperL: xkbMod4,
}

type WlrInjector struct {
	mu    sync.Mutex
	W     *wayland.Conn
	Dead  *atomic.Bool
	Start time.Time
	// failed is the first request that could not be sent during an Inject.
	failed error

	Pointer, keyboard uint32
	// The seat and the keyboard manager, for a keyboard made again.
	Seat, Keyboards uint32

	// places is where each keysym is, as an XKB code; spares are the keysyms on
	// the spare codes, and given is how many have been put there.
	places map[xproto.Keysym]keyPlace
	spares []xproto.Keysym
	given  int
	// down is every key held, and its modifier; locked is Caps Lock.
	Down   map[xproto.Keycode]uint32
	locked uint32
	// What its input left held down, and whether it has been let go of.
	held   HeldInput
	closed bool
}

func NewWlrInjector() (*WlrInjector, error) {
	inj := &WlrInjector{Start: time.Now()}
	if err := inj.open(); err != nil {
		return nil, err
	}
	return inj, nil
}

// open makes the pointer, on the output the capture takes, and the keyboard,
// with its keymap.
func (inj *WlrInjector) open() error {
	w, err := wayland.Dial()
	if err != nil {
		return wire.Failed("input_unreachable", "Input", err.Error())
	}
	fail := func(err error) error {
		w.Close()
		if err == ErrNoVirtualInput {
			return err
		}
		return wire.Failed("input_unreachable", "Input", err.Error())
	}
	registry := w.NewID()
	if err := w.Request(wayland.DisplayID, 1, registry); err != nil { // get_registry
		return fail(err)
	}
	var seat, pointers, keyboards wayland.Global
	var outputs []wayland.Global
	err = w.Roundtrip(func(ev wayland.Event) {
		if ev.Obj != registry || ev.Op != 0 { // global
			return
		}
		g := wayland.Global{Name: ev.Args.Uint(), Iface: ev.Args.String(), Version: ev.Args.Uint()}
		switch g.Iface {
		case "wl_seat":
			if seat.Iface == "" {
				seat = g
			}
		case "wl_output":
			outputs = append(outputs, g)
		case "zwlr_virtual_pointer_manager_v1":
			pointers = g
		case "zwp_virtual_keyboard_manager_v1":
			keyboards = g
		}
	})
	if err != nil {
		return fail(err)
	}
	if pointers.Iface == "" || keyboards.Iface == "" {
		return fail(ErrNoVirtualInput)
	}
	if seat.Iface == "" {
		return fail(errors.New("compositor offers no wl_seat"))
	}

	seatID, err := w.Bind(registry, seat, 1)
	if err != nil {
		return fail(err)
	}
	// From version 2 a pointer can be made on one output, so a position on the
	// picture is a position on that screen rather than on the whole desktop.
	pm, err := w.Bind(registry, pointers, 2)
	if err != nil {
		return fail(err)
	}
	km, err := w.Bind(registry, keyboards, 1)
	if err != nil {
		return fail(err)
	}
	// An id is taken only as its request goes: the compositor wants new ones in
	// the order they were handed out.
	if pointers.Version >= 2 && len(outputs) > 0 {
		var output uint32
		if output, _, err = w.MainOutput(registry, outputs); err != nil {
			return fail(err)
		}
		inj.Pointer = w.NewID()
		err = w.Request(pm, 2, seatID, output, inj.Pointer) // create_virtual_pointer_with_output
	} else {
		inj.Pointer = w.NewID()
		err = w.Request(pm, 0, seatID, inj.Pointer) // create_virtual_pointer
	}
	if err != nil {
		return fail(err)
	}
	inj.W, inj.failed = w, nil
	inj.Seat, inj.Keyboards, inj.keyboard = seatID, km, 0
	inj.LayOut()
	inj.NewKeyboard()
	// A compositor that refuses either -- Sway can be set to, and a keymap it
	// cannot read is refused -- says so before this answers.
	if err := w.Roundtrip(func(wayland.Event) {}); err != nil {
		return fail(err)
	}
	if inj.failed != nil {
		return fail(inj.failed)
	}
	// The compositor's events -- the seat's and the output's, ids handed back --
	// are read and dropped from here on, so they never back up on the socket. A
	// connection that ends marks the injector dead, and the next use opens another.
	dead := new(atomic.Bool)
	inj.Dead = dead
	go func() {
		defer dead.Store(true)
		for {
			if _, err := w.Event(time.Time{}); err != nil {
				return
			}
		}
	}()
	return nil
}

// LayOut is the keyboard as it starts: the layout's keys, no spares given and
// nothing held.
func (inj *WlrInjector) LayOut() {
	inj.places, inj.spares, inj.given = map[xproto.Keysym]keyPlace{}, nil, 0
	inj.Down, inj.locked = map[xproto.Keycode]uint32{}, 0
	for _, k := range WlrLayout {
		for level, ks := range k.Syms {
			if _, ok := inj.places[ks]; ks != 0 && !ok {
				inj.places[ks] = keyPlace{code: xproto.Keycode(k.Code + 8), shift: level == 1}
			}
		}
	}
}

// Keymap is the layout and the spare codes given so far, as XKB keymap text.
// Keysyms are written as numbers, which every XKB compiler reads.
func (inj *WlrInjector) Keymap() string {
	var codes, syms strings.Builder
	key := func(code int, ks ...xproto.Keysym) {
		fmt.Fprintf(&codes, "<K%d> = %d;\n", code, code)
		fmt.Fprintf(&syms, "key <K%d> {[", code)
		for i, s := range ks {
			if s == 0 {
				continue
			}
			if i > 0 {
				syms.WriteString(",")
			}
			fmt.Fprintf(&syms, " 0x%x", uint32(s))
		}
		syms.WriteString(" ]};\n")
	}
	for _, k := range WlrLayout {
		key(int(k.Code)+8, k.Syms[:]...)
	}
	for i, ks := range inj.spares {
		key(WlrSpareFirst+i, ks)
	}
	return fmt.Sprintf(`xkb_keymap {
xkb_keycodes "viewscale" {
minimum = 8;
maximum = 255;
%s};
xkb_types "viewscale" { include "complete" };
xkb_compat "viewscale" { include "complete" };
xkb_symbols "viewscale" {
%smodifier_map Shift { <K50>, <K62> };
modifier_map Lock { <K66> };
modifier_map Control { <K37>, <K105> };
modifier_map Mod1 { <K64>, <K108> };
modifier_map Mod4 { <K133> };
};
};
`, codes.String(), syms.String())
}

// NewKeyboard makes a keyboard with the keymap as it stands, in place of any
// before it. A compositor hands a keyboard's keymap to applications when that
// keyboard becomes the one typing -- Hyprland only then -- so a keymap sent
// again on the keyboard already typing never reaches them, while a new
// keyboard's first key does, as wtype relies on. Whatever was held on the old
// keyboard is held again on the new. The old one goes only once the new one is
// there: a seat left with no keyboard at all, as a headless one would be, makes
// every application's keyboard dead.
func (inj *WlrInjector) NewKeyboard() {
	if old := inj.keyboard; old != 0 {
		defer inj.send(old, 3) // destroy
	}
	inj.keyboard = inj.W.NewID()
	inj.send(inj.Keyboards, 0, inj.Seat, inj.keyboard) // create_virtual_keyboard
	inj.sendKeymap()
	var depressed uint32
	for code, m := range inj.Down {
		inj.send(inj.keyboard, 1, inj.now(), uint32(code)-8, uint32(1)) // key
		depressed |= m
	}
	if depressed != 0 || inj.locked != 0 {
		inj.send(inj.keyboard, 2, depressed, uint32(0), inj.locked, uint32(0)) // modifiers
	}
}

// sendKeymap hands the keymap over in shared memory, NUL-terminated as the
// protocol asks. The compositor maps its own copy, so this side's is closed
// once sent.
func (inj *WlrInjector) sendKeymap() {
	text := inj.Keymap() + "\x00"
	fd, err := unix.MemfdCreate("viewscale-keymap", unix.MFD_CLOEXEC)
	if err != nil {
		inj.note(err)
		return
	}
	defer unix.Close(fd)
	if _, err := unix.Write(fd, []byte(text)); err != nil {
		inj.note(err)
		return
	}
	inj.send(inj.keyboard, 0, uint32(1), wayland.FD(fd), uint32(len(text))) // keymap: xkb_v1
}

// note keeps the first failure of an Inject for it to answer with.
func (inj *WlrInjector) note(err error) {
	if err != nil && inj.failed == nil {
		inj.failed = err
	}
}

func (inj *WlrInjector) send(obj uint32, op uint16, args ...any) {
	inj.note(inj.W.Request(obj, op, args...))
}

// now is the event time the protocol wants, in milliseconds.
func (inj *WlrInjector) now() uint32 { return uint32(time.Since(inj.Start).Milliseconds()) }

// place is where to press for a keysym. One the layout has no key for is put on
// a spare code, on a new keyboard with the keymap that says so.
func (inj *WlrInjector) place(ks xproto.Keysym) (keyPlace, bool) {
	if ks == 0 {
		return keyPlace{}, false
	}
	inj.placeAll([]xproto.Keysym{ks})
	return inj.places[ks], true
}

// spare is whether a keysym takes a spare code: the layout has no key for it.
func (inj *WlrInjector) spare(ks xproto.Keysym) bool {
	p, ok := inj.places[ks]
	return ks != 0 && (!ok || p.code >= WlrSpareFirst)
}

// placeAll puts every keysym of need the keyboard has no key for yet on a
// spare code, with one new keyboard for all of them. need is at most
// wlrSpareCount keysyms, and the spares it already has stay where they are.
func (inj *WlrInjector) placeAll(need []xproto.Keysym) {
	keep := map[int]bool{}
	var fresh []xproto.Keysym
	for _, ks := range need {
		if p, ok := inj.places[ks]; ok {
			if p.code >= WlrSpareFirst {
				keep[int(p.code)-WlrSpareFirst] = true
			}
			continue
		}
		if ks != 0 && !slices.Contains(fresh, ks) {
			fresh = append(fresh, ks)
		}
	}
	if len(fresh) == 0 {
		return
	}
	for _, ks := range fresh {
		slot := inj.freeSlot(keep)
		keep[slot] = true
		if slot < len(inj.spares) {
			delete(inj.places, inj.spares[slot])
			inj.spares[slot] = ks
		} else {
			inj.spares = append(inj.spares, ks)
		}
		inj.places[ks] = keyPlace{code: xproto.Keycode(WlrSpareFirst + slot)}
	}
	inj.NewKeyboard()
}

// freeSlot is the spare code to put a keysym on next: one never used while
// there is one, then each in turn, passing over those kept and those held
// down -- a held key moved to another code would never be let go of -- unless
// nothing else is left.
func (inj *WlrInjector) freeSlot(keep map[int]bool) int {
	if len(inj.spares) < wlrSpareCount {
		return len(inj.spares)
	}
	fallback := -1
	for i := range wlrSpareCount {
		slot := (inj.given + i) % wlrSpareCount
		if keep[slot] {
			continue
		}
		if _, held := inj.Down[xproto.Keycode(WlrSpareFirst+slot)]; held {
			if fallback < 0 {
				fallback = slot
			}
			continue
		}
		inj.given = slot + 1
		return slot
	}
	inj.given = fallback + 1
	return fallback
}

// typedKeysym is the keysym typing a character presses.
func typedKeysym(r rune) xproto.Keysym {
	switch r {
	case '\n', '\r':
		return xkReturn
	case '\t':
		return xkTab
	}
	return keysymFor(r)
}

// key presses or lets go of one code. A virtual keyboard's modifiers are the
// client's to report, so holding or letting go of one is followed by the state
// it leaves; a key already in the state asked for is left alone.
func (inj *WlrInjector) key(code xproto.Keycode, down bool) {
	_, held := inj.Down[code]
	if held == down {
		return
	}
	var mod uint32
	for ks, m := range wlrModifiers {
		if inj.places[ks].code == code {
			mod = m
		}
	}
	if down {
		inj.Down[code] = mod
	} else {
		delete(inj.Down, code)
	}
	state := uint32(0)
	if down {
		state = 1
	}
	inj.send(inj.keyboard, 1, inj.now(), uint32(code)-8, state) // key
	lock := down && code == inj.places[XkCapsLock].code
	if lock {
		inj.locked ^= xkbLock
	}
	if mod != 0 || lock {
		var depressed uint32
		for _, m := range inj.Down {
			depressed |= m
		}
		inj.send(inj.keyboard, 2, depressed, uint32(0), inj.locked, uint32(0)) // modifiers
	}
}

func (inj *WlrInjector) shiftCode() xproto.Keycode { return inj.places[XkShiftL].code }

func (inj *WlrInjector) typeRune(r rune) {
	p, ok := inj.place(typedKeysym(r))
	if !ok {
		return
	}
	if p.shift {
		inj.key(inj.shiftCode(), true)
	}
	inj.key(p.code, true)
	inj.key(p.code, false)
	if p.shift {
		inj.key(inj.shiftCode(), false)
	}
}

// stroke reads a name the caller sends -- "ctrl+s", "enter", "a" -- into codes:
// the modifiers held for it, Shift among them for a character on the shifted
// level, and the key.
func (inj *WlrInjector) stroke(name string) (mods []xproto.Keycode, code xproto.Keycode, err error) {
	parts := strokeParts(name)
	fail := wire.Unknown(wire.CodeFailed, "key", name)
	have := false
	for i, part := range parts {
		ks, ok := modifierKeys[part]
		if ok && i < len(parts)-1 {
			mods = append(mods, inj.places[ks].code)
			continue
		}
		if !ok {
			ks, ok = namedKeys[part]
		}
		if n := functionKey(part); !ok && n != 0 {
			ks, ok = xproto.Keysym(uint32(xkF1)+uint32(n)-1), true
		}
		if !ok {
			runes := []rune(part)
			if len(runes) != 1 {
				return nil, 0, fail
			}
			ks = keysymFor(runes[0])
		}
		p, ok := inj.place(ks)
		if !ok {
			return nil, 0, fail
		}
		if p.shift {
			mods = append(mods, inj.shiftCode())
		}
		code, have = p.code, true
	}
	if !have {
		return nil, 0, fail
	}
	return mods, code, nil
}

// wlrSink is the compositor as drive sees it.
type wlrSink struct{ inj *WlrInjector }

// wlrExtent is the span a position is given in: the protocol takes whole
// numbers and the share of the extent they are.
const wlrExtent = 1 << 16

func (s wlrSink) move(x, y float64) {
	inj := s.inj
	inj.send(inj.Pointer, 1, inj.now(), uint32(clampF(x)*wlrExtent), uint32(clampF(y)*wlrExtent), uint32(wlrExtent), uint32(wlrExtent)) // motion_absolute
	inj.send(inj.Pointer, 4)                                                                                                            // frame
}

func (s wlrSink) press(button string, downs []bool) {
	inj := s.inj
	for _, down := range downs {
		state := uint32(0)
		if down {
			state = 1
		}
		inj.send(inj.Pointer, 2, inj.now(), uint32(waylandButtons[button]), state) // button
		inj.send(inj.Pointer, 4)                                                   // frame
	}
}

// scroll is wheel notches, positive up; Wayland counts down as positive, fifteen
// to a notch.
func (s wlrSink) scroll(notch float64) {
	inj := s.inj
	steps := int32(notch - 0.5)
	if notch > 0 {
		steps = int32(notch + 0.5)
	}
	if steps == 0 {
		steps = 1
		if notch < 0 {
			steps = -1
		}
	}
	inj.send(inj.Pointer, 5, uint32(0))                                   // axis_source: wheel
	inj.send(inj.Pointer, 7, inj.now(), uint32(0), -steps*15*256, -steps) // axis_discrete: vertical, in 24.8 fixed point
	inj.send(inj.Pointer, 4)                                              // frame
}

// typeText types text a stretch at a time: each stretch as long as the
// characters in it the layout has no key for fit on the spare codes together,
// all of them placed with one new keyboard before any is typed. A keyboard
// made per character has the compositor compile a keymap for each.
func (s wlrSink) typeText(text string) {
	inj := s.inj
	runes := []rune(text)
	for start := 0; start < len(runes); {
		var need []xproto.Keysym
		end := start
		for ; end < len(runes); end++ {
			ks := typedKeysym(runes[end])
			if !inj.spare(ks) || slices.Contains(need, ks) {
				continue
			}
			if len(need) == wlrSpareCount {
				break
			}
			need = append(need, ks)
		}
		inj.placeAll(need)
		for _, r := range runes[start:end] {
			inj.typeRune(r)
		}
		start = end
	}
}

// WlrOffLayout is the most characters the layout has no key for that one list
// of events may type: each stretch of them is a keymap for the compositor to
// compile.
const WlrOffLayout = 256

var ErrOffLayout = wire.Exceeds("off_layout", "text", strconv.Itoa(WlrOffLayout)+" characters not on the keyboard layout")

// offLayout is how many characters a list types that the layout has no key
// for.
func (inj *WlrInjector) offLayout(events []wire.InputEvent) int {
	n := 0
	for _, e := range events {
		if e.Type != "type" {
			continue
		}
		for _, r := range Typable(e.Text) {
			if p, ok := inj.places[typedKeysym(r)]; !ok || p.code >= WlrSpareFirst {
				n++
			}
		}
	}
	return n
}

func (s wlrSink) key(kind, name string) error {
	mods, code, err := s.inj.stroke(name)
	if err != nil {
		return err
	}
	pressStroke(kind, mods, code, s.inj.key)
	return nil
}

func (s wlrSink) wait(ms int) error {
	time.Sleep(time.Duration(ms) * time.Millisecond)
	return s.inj.failed
}

// Inject sends the list in order, opening the pointer and keyboard again first
// if the compositor has dropped them.
func (inj *WlrInjector) Inject(events []wire.InputEvent) error {
	inj.mu.Lock()
	defer inj.mu.Unlock()
	if inj.closed {
		return ErrInputClosed
	}
	if inj.Dead.Load() {
		inj.W.Close()
		if err := inj.open(); err != nil {
			return err
		}
	}
	if inj.offLayout(events) > WlrOffLayout {
		return ErrOffLayout
	}
	inj.failed = nil
	inj.held.Note(events)
	err := drive(events, wlrSink{inj})
	if inj.failed != nil {
		return wire.Failed("input_unreachable", "Input", "virtual pointer or keyboard dropped")
	}
	return err
}

// Close lets go of every key and button held -- what its input left down, and
// anything else the keyboard still has down -- and closes the connection,
// which takes the virtual pointer and keyboard with it.
func (inj *WlrInjector) Close() {
	inj.mu.Lock()
	defer inj.mu.Unlock()
	if inj.closed {
		return
	}
	inj.closed = true
	if !inj.Dead.Load() {
		inj.held.LetGo(func(events []wire.InputEvent) error { return drive(events, wlrSink{inj}) })
		for code := range inj.Down {
			inj.key(code, false)
		}
	}
	inj.W.Close()
}
