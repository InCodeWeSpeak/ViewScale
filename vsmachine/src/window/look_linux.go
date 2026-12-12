//go:build linux

package window

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ---- how the Linux window looks ---- Its style sheet, in the colours the
// Windows window uses (palette.go), and the mark: the
// window's own icon, and a desktop entry so the dock shows it rather than a
// gear.

// windowStyle is the window's style sheet: GTK's own widgets in the light
// colours of palette.go, the conversation white, and the countdown red near
// its end.
func windowStyle() string {
	hex := func(c color) string { return fmt.Sprintf("#%06X", uint32(c)) }
	p := lightPalette
	return strings.NewReplacer("SURFACE", hex(p.surface), "RAISED", hex(p.raised), "INK", hex(p.ink),
		"MUTED", hex(p.muted), "REFUSED", hex(p.no)).Replace(`
window.vs { background-color: SURFACE; color: INK; }
.vs .muted { color: MUTED; }
.vs textview.chat text, .vs textview.command text { background-color: RAISED; color: INK; }
.vs progressbar.low progress { background-color: REFUSED; border-color: REFUSED; }
`)
}

// ---- the mark ----

//go:embed viewscale.ico
var markIco []byte

// markPNG is the largest picture of the mark: every picture in the .ico is a
// PNG.
func markPNG() []byte {
	if len(markIco) < 6 {
		return nil
	}
	count := int(binary.LittleEndian.Uint16(markIco[4:]))
	var best []byte
	bestWidth := 0
	for i := 0; i < count; i++ {
		at := 6 + i*16
		if at+16 > len(markIco) {
			break
		}
		width := int(markIco[at])
		if width == 0 {
			width = 256
		}
		size := int(binary.LittleEndian.Uint32(markIco[at+8:]))
		offset := int(binary.LittleEndian.Uint32(markIco[at+12:]))
		if offset+size > len(markIco) || width <= bestWidth {
			continue
		}
		picture := markIco[offset : offset+size]
		if bytes.HasPrefix(picture, []byte("\x89PNG")) {
			best, bestWidth = picture, width
		}
	}
	return best
}

// dockEntry puts a desktop entry and the mark where the desktop of whoever the
// window is drawn for looks: the dock and the task switcher find a window by
// the entry named as its application, vsmachine, and show its icon. Hidden
// from the applications menu: it is the window's, not something to start.
// Written in that person's own data folder, and again only when it changed.
func dockEntry() {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return
		}
		data = filepath.Join(home, ".local", "share")
	}
	if png := markPNG(); png != nil {
		writeChanged(filepath.Join(data, "icons", "hicolor", "256x256", "apps", "viewscale.png"), png)
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	entry := "[Desktop Entry]\nType=Application\nName=ViewScale\nIcon=viewscale\nExec=\"" +
		strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", "$", `\$`).Replace(self) +
		"\"\nNoDisplay=true\nStartupWMClass=vsmachine\n"
	writeChanged(filepath.Join(data, "applications", "vsmachine.desktop"), []byte(entry))
}

func writeChanged(path string, content []byte) {
	if held, err := os.ReadFile(path); err == nil && bytes.Equal(held, content) {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	os.WriteFile(path, content, 0o644)
}
