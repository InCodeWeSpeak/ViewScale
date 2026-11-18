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

// ---- how the Linux window looks ---- Its style sheet, made from the same
// palettes the Windows window draws with (palette.go), and the mark: the
// window's own icon, and a desktop entry so the dock shows it rather than a
// gear.

// windowStyle is the window's style sheet: sizes once, colours for light and
// for dark, dark being the window with the class "dark" (gtk_linux.c).
func windowStyle() string {
	return layoutStyle + colourStyle(".vs", lightPalette) + colourStyle(".vs.dark", darkPalette)
}

const layoutStyle = `
.vs .page { font-size: 14px; }
.vs .strip { padding: 12px 16px; }
.vs .name { font-weight: 600; }
.vs .under { font-size: 12px; }
.vs .badge { border-radius: 10px; padding: 3px 8px; font-size: 11px; font-weight: 600; }
.vs button.link { background-image: none; background-color: transparent; border: none; box-shadow: none;
	padding: 2px 4px; min-height: 0; min-width: 0; outline-color: transparent; }
.vs button.link label { font-size: 12px; font-weight: 600; }
.vs .face { font-weight: 600; padding: 0; }
.vs .face.s32 { border-radius: 16px; font-size: 12px; }
.vs .face.s34 { border-radius: 17px; font-size: 13px; }
.vs .face.s28 { border-radius: 14px; font-size: 10px; }
.vs .pop { border-radius: 10px; padding: 8px 12px; margin: 64px 12px 0 12px; box-shadow: 0 12px 30px rgba(0, 0, 0, 0.18); }
.vs .card { border-style: solid; border-width: 1px 1px 1px 3px; border-radius: 10px; margin: 12px 12px 0 12px;
	padding: 12px 14px 12px 12px; box-shadow: 0 2px 6px rgba(0, 0, 0, 0.08); }
.vs .ask-ic { border-radius: 6px; min-width: 22px; min-height: 22px; font-family: monospace; font-size: 10px; font-weight: 700; }
.vs .ask-title { font-size: 15px; font-weight: 600; }
.vs .chip { border-radius: 10px; padding: 2px 8px; font-size: 11px; font-weight: 600; }
.vs .ask-who { font-size: 13px; }
.vs .secs { font-size: 12px; font-weight: 600; }
.vs .cmd { border-radius: 6px; }
.vs .cmd textview { font-family: monospace; font-size: 13px; }
.vs progressbar trough, .vs progressbar progress { min-height: 4px; border: none; border-radius: 2px; background-image: none; box-shadow: none; }
.vs progressbar trough { min-width: 0; }
.vs .answers { margin-top: 4px; }
.vs button.b { background-image: none; border-style: solid; border-width: 1px; border-radius: 6px; padding: 7px 10px;
	box-shadow: none; text-shadow: none; outline-color: transparent; }
.vs button.b label { font-size: 13px; font-weight: 600; }
.vs button.b:hover, .vs button.send:hover { opacity: 0.85; }
.vs button.b:active, .vs button.send:active { opacity: 0.7; }
.vs .list { padding: 12px 16px; }
.vs .who { font-size: 12px; font-weight: 600; margin-left: 4px; }
.vs .bubble { padding: 8px 12px; border-style: solid; border-width: 1px; border-radius: 4px 14px 14px 14px; }
.vs .bubble.me { border-radius: 14px 4px 14px 14px; }
.vs .time { font-size: 11px; margin: 0 4px; }
.vs .sys { font-size: 12px; }
.vs .empty { font-size: 13px; }
.vs .outcome { border-style: solid; border-width: 1px; border-radius: 8px; padding: 6px 10px; font-size: 12px; }
.vs .mark { font-weight: 700; }
.vs .mono { font-family: monospace; }
.vs .allowed { border-radius: 8px; padding: 7px 10px; margin: 0 16px 8px 16px; font-size: 12px; }
.vs .composer { padding: 12px 16px; }
.vs entry.field { border-style: solid; border-width: 1px; border-radius: 18px; padding: 7px 14px; box-shadow: none;
	background-image: none; min-height: 20px; }
.vs button.send { background-image: none; border: none; border-radius: 18px; padding: 8px 16px; box-shadow: none;
	text-shadow: none; outline-color: transparent; }
.vs button.send label { font-weight: 600; }
.vs button.send:disabled { opacity: 0.45; }
.vs .dim { background-color: rgba(0, 0, 0, 0.4); }
.vs .sheet { border-radius: 14px 14px 0 0; padding: 16px; }
.vs .sheet-title { font-size: 15px; font-weight: 600; }
`

// colourStyle is every colour in the window, for one palette, under scope.
func colourStyle(scope string, p palette) string {
	hex := func(c color) string { return fmt.Sprintf("#%06X", uint32(c)) }
	words := []string{
		"SURFACE", hex(p.surface), "RAISED", hex(p.raised), "LINE", hex(p.line), "INK", hex(p.ink),
		"MUTED", hex(p.muted), "ACCENTINK", hex(p.accentInk), "ACCENTSOFT", hex(p.accentSoft), "ACCENT", hex(p.accent),
		"ATTNSOFT", hex(p.attnSoft), "ATTN", hex(p.attn), "OKAY", hex(p.ok), "REFUSED", hex(p.no),
		"SCOPE", scope,
	}
	for i, face := range p.faces {
		words = append(words, fmt.Sprintf("F%dBG", i), hex(face.bg), fmt.Sprintf("F%dFG", i), hex(face.fg))
	}
	return strings.NewReplacer(words...).Replace(`
window.SCOPE, SCOPE .page { background-color: SURFACE; color: INK; }
SCOPE .strip { background-color: RAISED; border-bottom: 1px solid LINE; }
SCOPE .name, SCOPE .ask-title, SCOPE .sheet-title { color: INK; }
SCOPE .under, SCOPE .ask-who, SCOPE .secs, SCOPE .time, SCOPE .sys, SCOPE .empty, SCOPE .who { color: MUTED; }
SCOPE .under.connected { color: OKAY; }
SCOPE .badge { color: ATTN; background-color: ATTNSOFT; }
SCOPE button.link label { color: ACCENT; }
SCOPE .face.f0 { background-color: F0BG; color: F0FG; }
SCOPE .face.f1 { background-color: F1BG; color: F1FG; }
SCOPE .face.f2 { background-color: F2BG; color: F2FG; }
SCOPE .face.f3 { background-color: F3BG; color: F3FG; }
SCOPE .face.agent { background-color: ATTNSOFT; color: ATTN; }
SCOPE .face.ghost { background-color: SURFACE; color: MUTED; border: 1px solid LINE; }
SCOPE .face.ring { border: 2px solid RAISED; }
SCOPE .pop { background-color: RAISED; border: 1px solid LINE; }
SCOPE .card { background-color: RAISED; border-color: LINE LINE LINE ATTN; }
SCOPE .ask-ic { background-color: ATTNSOFT; color: ATTN; }
SCOPE .chip { color: MUTED; background-color: SURFACE; border: 1px solid LINE; }
SCOPE .who.agent { color: ATTN; }
SCOPE .cmd { border: 1px solid LINE; background-color: SURFACE; }
SCOPE .cmd textview, SCOPE .cmd textview text { background-color: SURFACE; color: INK; }
SCOPE progressbar trough { background-color: LINE; }
SCOPE progressbar progress { background-color: ACCENT; }
SCOPE progressbar.low progress { background-color: ATTN; }
SCOPE button.b { background-color: SURFACE; border-color: LINE; }
SCOPE button.b label { color: INK; }
SCOPE button.b:focus { box-shadow: 0 0 0 2px RAISED, 0 0 0 4px ACCENT; }
SCOPE button.danger { background-color: REFUSED; border-color: REFUSED; }
SCOPE button.danger label { color: RAISED; }
SCOPE .bubble { background-color: RAISED; border-color: LINE; color: INK; }
SCOPE .bubble.me { background-color: ACCENT; border-color: ACCENT; color: ACCENTINK; }
SCOPE .outcome { background-color: RAISED; border-color: LINE; color: INK; }
SCOPE .mark.ok { color: OKAY; }
SCOPE .mark.no { color: REFUSED; }
SCOPE .allowed { background-color: ACCENTSOFT; color: INK; }
SCOPE .composer { border-top: 1px solid LINE; }
SCOPE entry.field { background-color: RAISED; border-color: LINE; color: INK; }
SCOPE button.send { background-color: ACCENT; }
SCOPE button.send label { color: ACCENTINK; }
SCOPE .sheet { background-color: RAISED; }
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
