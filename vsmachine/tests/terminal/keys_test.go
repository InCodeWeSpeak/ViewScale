package terminal_test

import (
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
)

// A named key is the bytes a terminal sends for it; anything else is no key.
func TestKeyBytes(t *testing.T) {
	for name, want := range map[string]string{
		"ctrl+c": "\x03", "CTRL+D": "\x04", "ctrl+a": "\x01", "ctrl+z": "\x1a",
		"esc": "\x1b", "tab": "\t", "up": "\x1b[A", "pagedown": "\x1b[6~",
	} {
		if got, ok := terminal.KeyBytes(name); !ok || got != want {
			t.Errorf("%s: %q %v, want %q", name, got, ok, want)
		}
	}
	for _, name := range []string{"", "ctrl+", "ctrl+1", "ctrl+cc", "f1", "alt+x"} {
		if _, ok := terminal.KeyBytes(name); ok {
			t.Errorf("%q is a key", name)
		}
	}
}

// The window on the computer names a key as a keyboard does.
func TestKeyName(t *testing.T) {
	for name, want := range map[string]string{"ctrl+c": "Ctrl+C", "esc": "Esc", "pageup": "PageUp"} {
		if got := terminal.KeyName(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}
