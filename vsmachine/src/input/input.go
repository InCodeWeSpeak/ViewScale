package input

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"maps"
	"slices"
	"strings"

)

// ErrInputClosed is input that arrived at a pointer and keyboard already let
// go of: control withdrawn, or the channel closed, while it was on its way.
var ErrInputClosed = wire.InState("control_off", "Control", "not enabled")

// HeldInput is what a client's input has left held down -- keys by key_down,
// buttons by mouse_down -- and where it last put the pointer, so that letting
// go of the pointer and keyboard lets go of those too: a key held by somebody
// who has left stays held for whoever is at the computer.
type HeldInput struct {
	keys    map[string]bool
	buttons map[string]bool
	x, y    float64
}

// Note follows a list of events as it is sent. A key is followed by its
// parts, since a combination is let go of a part at a time.
func (h *HeldInput) Note(events []wire.InputEvent) {
	if h.keys == nil {
		h.keys, h.buttons = map[string]bool{}, map[string]bool{}
	}
	for _, e := range events {
		switch e.Type {
		case "move", "click", "double_click", "right_click", "mouse_down", "mouse_up", "scroll":
			h.x, h.y = e.X, e.Y
		case "drag":
			if e.To != nil {
				h.x, h.y = e.To.X, e.To.Y
			}
		}
		switch e.Type {
		case "mouse_down":
			button, _ := presses(e)
			h.buttons[button] = true
		case "click", "double_click", "right_click", "mouse_up":
			button, _ := presses(e)
			delete(h.buttons, button)
		case "drag":
			delete(h.buttons, "left")
		case "key_down":
			for _, part := range strokeParts(e.Key) {
				h.keys[part] = true
			}
		case "key", "key_up":
			for _, part := range strokeParts(e.Key) {
				delete(h.keys, part)
			}
		}
	}
}

// LetGo sends the events that let go of everything held, one at a time, so a
// key that does not read leaves the rest still let go of, and no combination
// is pressed by letting go of its parts; and then forgets them.
func (h *HeldInput) LetGo(send func([]wire.InputEvent) error) {
	for _, key := range slices.Sorted(maps.Keys(h.keys)) {
		send([]wire.InputEvent{{Type: "key_up", Key: key}})
	}
	for _, button := range slices.Sorted(maps.Keys(h.buttons)) {
		send([]wire.InputEvent{{Type: "mouse_up", Button: button, X: h.x, Y: h.y}})
	}
	h.keys, h.buttons = nil, nil
}

// sink is one platform's pointer and keyboard: X11, Wayland or Windows.
// Positions are fractions of the picture being sent.
type sink interface {
	move(x, y float64)
	// press is the downs (true) and ups (false) of one button, in order.
	press(button string, downs []bool)
	scroll(notch float64)
	// typeText types each character as the key a person presses for it, with
	// Shift held around it where the layout needs it, so a page reading keys
	// rather than characters -- a KVM console -- gets them as a Web or RDP
	// Jump Device's page does. Only a character the layout has no key for
	// goes in another way, where the platform has one.
	typeText(text string)
	// key is a named key or combination, pressed, held down or let go.
	key(kind, name string) error
	// wait sends what is queued and pauses.
	wait(ms int) error
}

// drive sends a list of events to a platform in order. Waits share one budget,
// here as well as at the channel, so no list can hold the desktop past five
// seconds.
func drive(events []wire.InputEvent, s sink) error {
	budget := MaxInputWaitMS
	for _, e := range events {
		switch e.Type {
		case "move":
			s.move(e.X, e.Y)
		case "click", "double_click", "right_click", "mouse_down", "mouse_up":
			s.move(e.X, e.Y)
			s.press(presses(e))
		case "scroll":
			s.move(e.X, e.Y)
			s.scroll(e.Notch)
		case "drag":
			if e.From == nil || e.To == nil {
				return wire.Required(wire.CodeFailed, "from", "to")
			}
			s.move(e.From.X, e.From.Y)
			s.press("left", []bool{true})
			s.move(e.To.X, e.To.Y)
			s.press("left", []bool{false})
		case "type":
			s.typeText(Typable(e.Text))
		case "key", "key_down", "key_up":
			if err := s.key(e.Type, e.Key); err != nil {
				return err
			}
		case "wait":
			pause := wire.Clamp(e.MS, 0, budget)
			budget -= pause
			if err := s.wait(pause); err != nil {
				return err
			}
		default:
			return wire.Unknown(wire.CodeFailed, "input event type", e.Type)
		}
	}
	return nil
}

// Typable is text as it is typed: a control character other than a line break
// or a tab has no key, and is left out rather than typed as one that does not
// exist.
func Typable(text string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' {
			return -1
		}
		return r
	}, text)
}

// presses is which button a pointer event means and what it does with it.
func presses(e wire.InputEvent) (string, []bool) {
	button := "left"
	switch {
	case e.Type == "right_click" || e.Button == "right":
		button = "right"
	case e.Button == "middle":
		button = "middle"
	}
	switch e.Type {
	case "mouse_down":
		return button, []bool{true}
	case "mouse_up":
		return button, []bool{false}
	case "double_click":
		return button, []bool{true, false, true, false}
	}
	return button, []bool{true, false}
}

// strokeParts is a key name the caller sends -- "ctrl+s", "enter", "a" -- as
// its parts, lower-cased, with "ctrl++" read as the plus key held with control.
func strokeParts(name string) []string {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(name)), "+")
	for i, part := range parts {
		if part == "" {
			parts[i] = "+"
		}
	}
	return parts
}

// functionKey is n for a part naming Fn, F1 to F24, or 0.
func functionKey(part string) int {
	if len(part) < 2 || part[0] != 'f' {
		return 0
	}
	n := 0
	for _, r := range part[1:] {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	if n < 1 || n > 24 {
		return 0
	}
	return n
}

// pressStroke holds each modifier, presses the key and lets go in reverse, or
// only the half that key_down or key_up asks for.
func pressStroke[K any](kind string, mods []K, key K, press func(K, bool)) {
	if kind != "key_up" {
		for _, m := range mods {
			press(m, true)
		}
		press(key, true)
	}
	if kind != "key_down" {
		press(key, false)
		for i := len(mods) - 1; i >= 0; i-- {
			press(mods[i], false)
		}
	}
}

// Injector is the platform's pointer and keyboard. Close lets go of every key
// and button its input left held, and of whatever it holds open on the
// desktop -- a connection, virtual devices, a session -- and it takes no input
// after. Whoever made one closes it, once.
type Injector interface {
	Inject(events []wire.InputEvent) error
	Close()
}
