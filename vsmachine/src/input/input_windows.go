package input

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
	"golang.org/x/sys/windows"
)

var (
	scrSendInput     = platform.User32.NewProc("SendInput")
	scrVkKeyScan     = platform.User32.NewProc("VkKeyScanW")
	scrMapVirtualKey = platform.User32.NewProc("MapVirtualKeyW")
	// Loaded lazily and by name: sas.dll is present on Windows desktops but this
	// binary is built for devices that may not have it.
	scrSendSAS = windows.NewLazySystemDLL("sas.dll").NewProc("SendSAS")
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseMove        = 0x0001
	mouseLeftDown    = 0x0002
	mouseLeftUp      = 0x0004
	mouseRightDown   = 0x0008
	mouseRightUp     = 0x0010
	mouseMiddleDown  = 0x0020
	mouseMiddleUp    = 0x0040
	mouseWheel       = 0x0800
	mouseAbsolute    = 0x8000
	mouseVirtualDesk = 0x4000

	keyExtended = 0x0001
	keyUp       = 0x0002
	keyUnicode  = 0x0004

	wheelDelta = 120

	vkShift   = 0x10
	VkControl = 0x11
	vkAlt     = 0x12
	vkWin     = 0x5B
)

// INPUT as Windows lays it out on 64-bit.
type mouseArm struct {
	dx, dy    int32
	mouseData uint32
	flags     uint32
	time      uint32
	extra     uintptr
}

type keyArm struct {
	vk, scan uint16
	flags    uint32
	time     uint32
	extra    uintptr
}

type rawInput struct {
	kind uint32
	_    uint32
	arm  mouseArm
}

func init() {
	// A zero-distance mouse move.
	screen.WakeDisplay = func() {
		nudge := mouseEvent(mouseMove, 0, 0, 0)
		scrSendInput.Call(1, uintptr(unsafe.Pointer(&nudge)), unsafe.Sizeof(nudge))
	}
}

func mouseEvent(flags uint32, dx, dy int32, data uint32) rawInput {
	return rawInput{kind: inputMouse, arm: mouseArm{dx: dx, dy: dy, mouseData: data, flags: flags}}
}

func keyEvent(vk, scan uint16, flags uint32) rawInput {
	event := rawInput{kind: inputKeyboard}
	*(*keyArm)(unsafe.Pointer(&event.arm)) = keyArm{vk: vk, scan: scan, flags: flags}
	return event
}

// Positions arrive as fractions of the picture, and the picture is whichever
// rectangle is being captured -- every screen at once, or one that somebody
// chose.
func pointAt(x, y float64) rawInput {
	rx, ry, rw, rh := screen.CaptureRect()
	vx, vy := screen.SystemMetric(screen.SmXVirtualScreen), screen.SystemMetric(screen.SmYVirtualScreen)
	vw, vh := screen.SystemMetric(screen.SmCXVirtualScreen), screen.SystemMetric(screen.SmCYVirtualScreen)
	if vw <= 0 || vh <= 0 || rw <= 0 || rh <= 0 {
		return mouseEvent(mouseMove|mouseAbsolute|mouseVirtualDesk, 0, 0, 0)
	}
	return mouseEvent(mouseMove|mouseAbsolute|mouseVirtualDesk,
		screen.AbsoluteOn(x, rx, rw, vx, vw), screen.AbsoluteOn(y, ry, rh, vy, vh), 0)
}

var namedKeys = map[string]uint16{
	"enter": 0x0D, "return": 0x0D, "tab": 0x09, "escape": 0x1B, "esc": 0x1B,
	"space": 0x20, "backspace": 0x08, "delete": 0x2E, "insert": 0x2D,
	"home": 0x24, "end": 0x23, "pageup": 0x21, "pagedown": 0x22,
	"up": 0x26, "down": 0x28, "left": 0x25, "right": 0x27,
	"capslock": 0x14, "printscreen": 0x2C, "menu": 0x5D,
}

var modifierKeys = map[string]uint16{
	"ctrl": VkControl, "control": VkControl, "alt": vkAlt, "option": vkAlt,
	"shift": vkShift, "win": vkWin, "meta": vkWin, "cmd": vkWin, "super": vkWin,
}

// The keys that need the extended flag, or Windows reads the numeric pad.
var extendedKeys = map[uint16]bool{
	0x2E: true, 0x2D: true, 0x24: true, 0x23: true, 0x21: true, 0x22: true,
	0x26: true, 0x28: true, 0x25: true, 0x27: true, 0x2C: true, 0x5D: true,
}

// stroke reads a name the caller sends: "ctrl+s", "enter", "a".
func stroke(name string) (modifiers []uint16, vk uint16, err error) {
	parts := strokeParts(name)
	for i, part := range parts {
		if code, ok := modifierKeys[part]; ok {
			// Last in the name it is the key itself, held across steps.
			if i < len(parts)-1 {
				modifiers = append(modifiers, code)
			} else {
				vk = code
			}
			continue
		}
		if code, ok := namedKeys[part]; ok {
			vk = code
			continue
		}
		if n := functionKey(part); n != 0 {
			vk = uint16(0x6F + n)
			continue
		}
		runes := []rune(part)
		if len(runes) != 1 {
			return nil, 0, wire.Unknown(wire.CodeFailed, "key", name)
		}
		// VkKeyScanW answers in this keyboard's layout, and says in its high byte
		// which modifiers that character needs.
		scan, _, _ := scrVkKeyScan.Call(uintptr(uint16(runes[0])))
		if int16(uint16(scan)) == -1 {
			return nil, 0, wire.Unknown(wire.CodeFailed, "key", name)
		}
		vk = uint16(scan) & 0xFF
		for bit, code := range []uint16{vkShift, VkControl, vkAlt} {
			if (uint16(scan)>>8)&(1<<bit) != 0 {
				modifiers = append(modifiers, code)
			}
		}
	}
	if vk == 0 {
		return nil, 0, wire.Unknown(wire.CodeFailed, "key", name)
	}
	return modifiers, vk, nil
}

func press(vk uint16, up bool) rawInput {
	var flags uint32
	if extendedKeys[vk] {
		flags |= keyExtended
	}
	if up {
		flags |= keyUp
	}
	return keyEvent(vk, scanOf(vk), flags)
}

// scanOf is the scan code of a virtual key in this keyboard's layout. A key
// sent with none reaches a page with no KeyboardEvent.code, which a KVM
// console in a browser reads instead of the character.
func scanOf(vk uint16) uint16 {
	scan, _, _ := scrMapVirtualKey.Call(uintptr(vk), 0)
	return uint16(scan)
}

// typed is text as key presses: each character this keyboard's layout has is
// its own key, with Shift pressed around it where it needs one, as a person
// types it. A page that reads keys rather than characters -- a KVM console --
// takes nothing else. A character the layout has no key for, or needs Ctrl or
// Alt for, goes in as the character itself.
func typed(text string) []rawInput {
	out := make([]rawInput, 0, len(text)*2)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, r := range text {
		if r == '\n' || r == '\r' {
			out = append(out, press(0x0D, false), press(0x0D, true))
			continue
		}
		if r <= 0xFFFF {
			scan, _, _ := scrVkKeyScan.Call(uintptr(r))
			if code := uint16(scan); int16(code) != -1 && code>>8&^1 == 0 {
				vk, shift := code&0xFF, code>>8 == 1
				if shift {
					out = append(out, press(vkShift, false))
				}
				out = append(out, press(vk, false), press(vk, true))
				if shift {
					out = append(out, press(vkShift, true))
				}
				continue
			}
		}
		for _, unit := range utf16Of(string(r)) {
			out = append(out, keyEvent(0, unit, keyUnicode), keyEvent(0, unit, keyUnicode|keyUp))
		}
	}
	return out
}

func utf16Of(text string) []uint16 {
	var out []uint16
	for _, r := range text {
		if r > 0xFFFF {
			r -= 0x10000
			out = append(out, uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)))
			continue
		}
		out = append(out, uint16(r))
	}
	return out
}

// screenInjector is SendInput, which holds nothing open; what it holds is the
// keys and buttons its input left down, let go of on Close.
type screenInjector struct {
	mu     sync.Mutex
	held   HeldInput
	closed bool
}

// windowsSink queues SendInput events, sent together at each wait and at the
// end.
type windowsSink struct{ batch []rawInput }

var windowsButtons = map[string][2]uint32{
	"left":   {mouseLeftDown, mouseLeftUp},
	"middle": {mouseMiddleDown, mouseMiddleUp},
	"right":  {mouseRightDown, mouseRightUp},
}

// Inject sends the list in order.
func (inj *screenInjector) Inject(events []wire.InputEvent) error {
	inj.mu.Lock()
	defer inj.mu.Unlock()
	if inj.closed {
		return ErrInputClosed
	}
	inj.held.Note(events)
	return sendInput(events)
}

func (inj *screenInjector) Close() {
	inj.mu.Lock()
	defer inj.mu.Unlock()
	if inj.closed {
		return
	}
	inj.closed = true
	inj.held.LetGo(sendInput)
}

func sendInput(events []wire.InputEvent) error {
	s := &windowsSink{}
	if err := drive(events, s); err != nil {
		return err
	}
	return s.flush()
}

func (s *windowsSink) flush() error {
	if len(s.batch) == 0 {
		return nil
	}
	sent, _, _ := scrSendInput.Call(uintptr(len(s.batch)),
		uintptr(unsafe.Pointer(&s.batch[0])), unsafe.Sizeof(s.batch[0]))
	s.batch = s.batch[:0]
	if sent == 0 {
		return wire.ErrInputBlocked
	}
	return nil
}

func (s *windowsSink) move(x, y float64) { s.batch = append(s.batch, pointAt(x, y)) }

func (s *windowsSink) press(button string, downs []bool) {
	flags := windowsButtons[button]
	for _, down := range downs {
		if down {
			s.batch = append(s.batch, mouseEvent(flags[0], 0, 0, 0))
		} else {
			s.batch = append(s.batch, mouseEvent(flags[1], 0, 0, 0))
		}
	}
}

func (s *windowsSink) scroll(notch float64) {
	s.batch = append(s.batch, mouseEvent(mouseWheel, 0, 0, uint32(int32(notch*wheelDelta))))
}

func (s *windowsSink) typeText(text string) { s.batch = append(s.batch, typed(text)...) }

func (s *windowsSink) key(kind, name string) error {
	// Ctrl+Alt+Delete is not a keystroke Windows will accept from anything: the
	// sequence is reserved, and SendInput cannot make it.
	if secureAttention(name) {
		if err := s.flush(); err != nil {
			return err
		}
		return sendSAS()
	}
	// Win+L is kept by Windows too: SendInput's Win and L arrive as two keys and
	// the desktop stays unlocked, so the lock is asked for instead.
	if lockChord(name) {
		if err := s.flush(); err != nil {
			return err
		}
		if ok, _, _ := scrLockWorkStation.Call(); ok == 0 {
			return wire.Failed("lock_refused", "LockWorkStation", "")
		}
		return nil
	}
	modifiers, vk, err := stroke(name)
	if err != nil {
		return err
	}
	pressStroke(kind, modifiers, vk, func(k uint16, down bool) { s.batch = append(s.batch, press(k, !down)) })
	return nil
}

func (s *windowsSink) wait(ms int) error {
	if err := s.flush(); err != nil {
		return err
	}
	time.Sleep(time.Duration(ms) * time.Millisecond)
	return nil
}

var scrLockWorkStation = platform.User32.NewProc("LockWorkStation")

// lockChord says whether a key name is Win+L, in either order.
func lockChord(name string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(name)), "+")
	if len(parts) != 2 {
		return false
	}
	return (parts[0] == "win" && parts[1] == "l") || (parts[0] == "l" && parts[1] == "win")
}

// secureAttention says whether a key name is Ctrl+Alt+Delete, in any order and
// under either spelling of the last part.
func secureAttention(name string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(name)), "+")
	if len(parts) != 3 {
		return false
	}
	held := map[string]bool{}
	for _, part := range parts {
		switch part {
		case "ctrl", "control":
			held["ctrl"] = true
		case "alt":
			held["alt"] = true
		case "delete", "del":
			held["delete"] = true
		}
	}
	return held["ctrl"] && held["alt"] && held["delete"]
}
