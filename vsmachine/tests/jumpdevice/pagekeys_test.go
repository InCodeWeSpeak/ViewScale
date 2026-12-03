package jumpdevice_test

import (
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/jumpdevice"
)

// Every character a US keyboard types reaches a page as the key that types
// it, with Shift where that key needs it: a KVM console in the page sends the
// key on as a scancode, and a symbol with no key reached it as nothing.
func TestPageCharHasItsKey(t *testing.T) {
	for _, c := range []struct {
		r     rune
		code  string
		vk    int
		shift bool
	}{
		{'a', "KeyA", 65, false}, {'A', "KeyA", 65, true}, {'7', "Digit7", 55, false},
		{'-', "Minus", 189, false}, {'_', "Minus", 189, true}, {'!', "Digit1", 49, true},
		{'@', "Digit2", 50, true}, {'/', "Slash", 191, false}, {'?', "Slash", 191, true},
		{'\\', "Backslash", 220, false}, {'|', "Backslash", 220, true}, {'"', "Quote", 222, true},
		{'`', "Backquote", 192, false}, {'~', "Backquote", 192, true}, {'.', "Period", 190, false},
	} {
		code, vk, shift := jumpdevice.PageChar(c.r)
		if code != c.code || vk != c.vk || shift != c.shift {
			t.Errorf("%q: %s %d %v, want %s %d %v", c.r, code, vk, shift, c.code, c.vk, c.shift)
		}
	}
	// Every printable ASCII character has a key.
	for r := rune(33); r < 127; r++ {
		if code, vk, _ := jumpdevice.PageChar(r); code == "" || vk == 0 {
			t.Errorf("%q has no key", r)
		}
	}
}
