package input

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/x11"
	"sync"
	"time"

	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

// The pointer and keyboard, over XTEST. Positions arrive as fractions of the
// captured picture, which on Linux is the whole screen.

// The keysyms this needs by name. A printable Latin-1 character is its own code
// point; anything above is the Unicode keysym.
const (
	xkBackSpace = 0xff08
	xkTab       = 0xff09
	xkReturn    = 0xff0d
	xkEscape    = 0xff1b
	xkPrint     = 0xff61
	xkMenu      = 0xff67
	xkHome      = 0xff50
	xkLeft      = 0xff51
	xkUp        = 0xff52
	xkRight     = 0xff53
	xkDown      = 0xff54
	xkPrior     = 0xff55
	xkNext      = 0xff56
	xkEnd       = 0xff57
	xkInsert    = 0xff63
	XkCapsLock  = 0xffe5
	xkDelete    = 0xffff
	xkSpace     = 0x0020
	XkShiftL    = 0xffe1
	XkControlL  = 0xffe3
	XkAltL      = 0xffe9
	XkSuperL    = 0xffeb
	xkF1        = 0xffbe
	xkUnicode   = 0x01000000
)

var namedKeys = map[string]xproto.Keysym{
	"enter": xkReturn, "return": xkReturn, "tab": xkTab, "escape": xkEscape, "esc": xkEscape,
	"space": xkSpace, "backspace": xkBackSpace, "delete": xkDelete, "insert": xkInsert,
	"home": xkHome, "end": xkEnd, "pageup": xkPrior, "pagedown": xkNext,
	"up": xkUp, "down": xkDown, "left": xkLeft, "right": xkRight,
	"capslock": XkCapsLock, "printscreen": xkPrint, "menu": xkMenu,
}

var modifierKeys = map[string]xproto.Keysym{
	"ctrl": XkControlL, "control": XkControlL, "alt": XkAltL, "option": XkAltL,
	"shift": XkShiftL, "win": XkSuperL, "meta": XkSuperL, "cmd": XkSuperL, "super": XkSuperL,
}

// keyPlace is where a keysym is on the keyboard: its keycode, and whether shift
// is held to reach it.
type keyPlace struct {
	code  xproto.Keycode
	shift bool
}

// x11Injector drives the X server over XTEST. Its link going stale means the
// computer's Device must reconnect to the session now on the seat before it
// can drive it.
type x11Injector struct {
	*x11.Link
	root     xproto.Window
	w, h     int
	mu       sync.Mutex
	byKeysym map[xproto.Keysym]keyPlace
	// A keycode with no keysym, borrowed for a character the layout has no key for.
	remap xproto.Keycode
	// What its input left held down, and whether it has been let go of.
	held   HeldInput
	closed bool
	// seat is the seat's X server, reached from outside its session.
	seat bool
}

// NewX11Injector drives an X server over XTEST: this session's, or, for seat,
// the seat's active one.
func NewX11Injector(seat bool) (Injector, error) {
	inj := &x11Injector{seat: seat}
	if err := inj.connect(); err != nil {
		return nil, err
	}
	return inj, nil
}

// connect opens (or reopens) the injector on whatever X server is current. For
// the seat x11.Dial resolves its active server, so a reconnect after a
// session switch lands on the new one.
func (inj *x11Injector) connect() error {
	x, err := x11.Open(inj.seat, wire.ErrNotDrawn)
	if err != nil {
		return err
	}
	if err := xtest.Init(x.Conn); err != nil {
		x.Close()
		return wire.FeatureUnavailable(wire.CodeFailed, "Input", "XTEST: "+err.Error())
	}
	// A link that does not get as far as working is closed, and so stale: the
	// next use opens another.
	inj.Link = x
	inj.root = x.Screen.Root
	inj.w, inj.h = int(x.Screen.WidthInPixels), int(x.Screen.HeightInPixels)
	inj.byKeysym, inj.remap = nil, 0
	if err := inj.loadKeys(x.Setup); err != nil {
		x.Close()
		return err
	}
	// Each link marks itself dead, so one closed by a reconnect never marks the
	// link that replaced it.
	go x.Drain(nil)
	return nil
}

// refresh reconnects when the connection has died or the seat has moved to
// another session, so input follows a sign-in, sign-out or lock without the
// viewer reopening the channel.
func (inj *x11Injector) refresh() error {
	if !inj.Stale() {
		return nil
	}
	inj.Link.Close()
	return inj.connect()
}

// loadKeys reads the keyboard map once so a keysym can be turned into the keycode
// XTEST wants.
func (inj *x11Injector) loadKeys(setup *xproto.SetupInfo) error {
	count := int(setup.MaxKeycode) - int(setup.MinKeycode) + 1
	if count <= 0 {
		return wire.FeatureUnavailable(wire.CodeFailed, "Input", "X server reports no keycodes")
	}
	mapping, err := xproto.GetKeyboardMapping(inj.Conn, setup.MinKeycode, byte(count)).Reply()
	if err != nil {
		return wire.Failed(wire.CodeFailed, "GetKeyboardMapping", err.Error())
	}
	per := int(mapping.KeysymsPerKeycode)
	inj.byKeysym = map[xproto.Keysym]keyPlace{}
	// Unshifted column first, so the plain key wins when a keysym is on both.
	for col := 0; col < per && col < 2; col++ {
		for kc := 0; kc < count; kc++ {
			ks := mapping.Keysyms[kc*per+col]
			if ks == 0 {
				continue
			}
			if _, seen := inj.byKeysym[ks]; seen {
				continue
			}
			inj.byKeysym[ks] = keyPlace{code: xproto.Keycode(int(setup.MinKeycode) + kc), shift: col == 1}
		}
	}
	for kc := 0; kc < count; kc++ {
		empty := true
		for col := 0; col < per; col++ {
			if mapping.Keysyms[kc*per+col] != 0 {
				empty = false
				break
			}
		}
		if empty {
			inj.remap = xproto.Keycode(int(setup.MinKeycode) + kc)
			break
		}
	}
	if inj.remap == 0 {
		inj.remap = setup.MaxKeycode
	}
	return nil
}

// place is where to press for a keysym. One the layout has no key for is bound to
// the scratch keycode and reached there.
func (inj *x11Injector) place(ks xproto.Keysym) (keyPlace, bool) {
	if ks == 0 {
		return keyPlace{}, false
	}
	if p, ok := inj.byKeysym[ks]; ok {
		return p, true
	}
	xproto.ChangeKeyboardMapping(inj.Conn, 1, inj.remap, 1, []xproto.Keysym{ks})
	inj.Conn.Sync()
	return keyPlace{code: inj.remap}, true
}

func (inj *x11Injector) modCode(ks xproto.Keysym) (xproto.Keycode, bool) {
	p, ok := inj.place(ks)
	return p.code, ok
}

func (inj *x11Injector) shiftCode() xproto.Keycode {
	c, _ := inj.modCode(XkShiftL)
	return c
}

// keysymFor is the keysym for one character.
func keysymFor(r rune) xproto.Keysym {
	if r >= 0x20 && r <= 0xff {
		return xproto.Keysym(r)
	}
	return xproto.Keysym(uint32(r) | xkUnicode)
}

func (inj *x11Injector) key(code xproto.Keycode, down bool) {
	t := byte(xproto.KeyRelease)
	if down {
		t = xproto.KeyPress
	}
	xtest.FakeInput(inj.Conn, t, byte(code), 0, inj.root, 0, 0, 0)
}

func (inj *x11Injector) button(n byte, down bool) {
	t := byte(xproto.ButtonRelease)
	if down {
		t = xproto.ButtonPress
	}
	xtest.FakeInput(inj.Conn, t, n, 0, inj.root, 0, 0, 0)
}

func (inj *x11Injector) moveTo(x, y float64) {
	px := int16(clampF(x) * float64(inj.w))
	py := int16(clampF(y) * float64(inj.h))
	xtest.FakeInput(inj.Conn, xproto.MotionNotify, 0, 0, inj.root, px, py, 0)
}

func (inj *x11Injector) typeRune(r rune) {
	p, ok := inj.place(keysymFor(r))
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

// stroke reads a name the caller sends: "ctrl+s", "enter", "a".
func (inj *x11Injector) stroke(name string) (mods []xproto.Keycode, code xproto.Keycode, err error) {
	parts := strokeParts(name)
	have := false
	fail := wire.Unknown(wire.CodeFailed, "key", name)
	for i, part := range parts {
		if ks, ok := modifierKeys[part]; ok {
			c, ok := inj.modCode(ks)
			if !ok {
				return nil, 0, fail
			}
			if i < len(parts)-1 {
				mods = append(mods, c)
			} else {
				code, have = c, true
			}
			continue
		}
		ks, ok := namedKeys[part]
		if n := functionKey(part); !ok && n != 0 {
			ks, ok = xproto.Keysym(uint32(xkF1)+uint32(n)-1), true
		}
		if ok {
			p, ok := inj.place(ks)
			if !ok {
				return nil, 0, fail
			}
			code, have = p.code, true
			continue
		}
		runes := []rune(part)
		if len(runes) != 1 {
			return nil, 0, fail
		}
		p, ok := inj.place(keysymFor(runes[0]))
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

// x11Sink is the X server as drive sees it.
type x11Sink struct{ inj *x11Injector }

var x11Buttons = map[string]byte{"left": 1, "middle": 2, "right": 3}

func (s x11Sink) move(x, y float64) { s.inj.moveTo(x, y) }

func (s x11Sink) press(button string, downs []bool) {
	for _, down := range downs {
		s.inj.button(x11Buttons[button], down)
	}
}

// scroll turns notches into wheel-button clicks: 4 is up, 5 is down.
func (s x11Sink) scroll(notch float64) {
	b := byte(4)
	if notch < 0 {
		b, notch = 5, -notch
	}
	ticks := max(1, int(notch+0.5))
	for i := 0; i < ticks; i++ {
		s.inj.button(b, true)
		s.inj.button(b, false)
	}
}

func (s x11Sink) typeText(text string) {
	for _, r := range text {
		s.inj.typeRune(r)
	}
}

func (s x11Sink) key(kind, name string) error {
	mods, code, err := s.inj.stroke(name)
	if err != nil {
		return err
	}
	pressStroke(kind, mods, code, s.inj.key)
	return nil
}

func (s x11Sink) wait(ms int) error {
	s.inj.Conn.Sync()
	time.Sleep(time.Duration(ms) * time.Millisecond)
	return nil
}

// Inject sends the list in order.
func (inj *x11Injector) Inject(events []wire.InputEvent) error {
	inj.mu.Lock()
	defer inj.mu.Unlock()
	if inj.closed {
		return ErrInputClosed
	}
	if err := inj.refresh(); err != nil {
		return wire.Failed(wire.CodeFailed, "Input", err.Error())
	}
	inj.held.Note(events)
	err := drive(events, x11Sink{inj})
	// Flush, and surface a dead connection as the error the channel shows.
	inj.Conn.Sync()
	return err
}

// Close lets go of what its input held, on the server it was held on, and
// closes the connection.
func (inj *x11Injector) Close() {
	inj.mu.Lock()
	defer inj.mu.Unlock()
	if inj.closed {
		return
	}
	inj.closed = true
	if !inj.Stale() {
		inj.held.LetGo(func(events []wire.InputEvent) error { return drive(events, x11Sink{inj}) })
		inj.Conn.Sync()
	}
	inj.Link.Close()
}

// clampF holds a fraction to 0..1 before it becomes a pixel.
func clampF(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
