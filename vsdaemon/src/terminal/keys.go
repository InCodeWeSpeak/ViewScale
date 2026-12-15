package terminal

import (
	"strings"
)

// Named keys an agent presses in the Terminal, as the bytes a terminal sends
// for them. Ctrl with a letter is that letter's control character, so
// ctrl+c is an interrupt and ctrl+d the end of input; the rest are the VT
// sequences a shell, ConPTY included, reads as those keys.
var namedKeys = map[string]string{
	"esc":       "\x1b",
	"tab":       "\t",
	"enter":     "\r",
	"backspace": "\x7f",
	"delete":    "\x1b[3~",
	"up":        "\x1b[A",
	"down":      "\x1b[B",
	"right":     "\x1b[C",
	"left":      "\x1b[D",
	"home":      "\x1b[H",
	"end":       "\x1b[F",
	"pageup":    "\x1b[5~",
	"pagedown":  "\x1b[6~",
}

// KeyRule is what key must be, as a refusal says it.
const KeyRule = "ctrl+a to ctrl+z, esc, tab, enter, backspace, delete, up, down, left, right, home, end, pageup or pagedown"

// KeyBytes is what pressing the named key sends, and whether it is one.
// Names are matched without regard to case.
func KeyBytes(name string) (string, bool) {
	name = strings.ToLower(name)
	if letter, ok := strings.CutPrefix(name, "ctrl+"); ok {
		if len(letter) == 1 && letter[0] >= 'a' && letter[0] <= 'z' {
			return string(rune(letter[0] - 'a' + 1)), true
		}
		return "", false
	}
	b, ok := namedKeys[name]
	return b, ok
}

// KeyName is the key as the window on the computer shows it: Ctrl+C, Esc,
// PageUp.
func KeyName(name string) string {
	parts := strings.Split(strings.ToLower(name), "+")
	for i, part := range parts {
		switch part {
		case "pageup":
			parts[i] = "PageUp"
		case "pagedown":
			parts[i] = "PageDown"
		default:
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		}
	}
	return strings.Join(parts, "+")
}
