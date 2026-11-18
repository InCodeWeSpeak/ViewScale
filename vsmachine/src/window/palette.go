package window

import (
	"math"
)

// ---- the window's colours ---- One set for light and one for dark, the same
// on Windows and Linux, so the two windows look like one product.

// color is 0xRRGGBB.
type color uint32

func (c color) r() float64 { return float64(c >> 16 & 0xff) }
func (c color) g() float64 { return float64(c >> 8 & 0xff) }
func (c color) b() float64 { return float64(c & 0xff) }

// mix is a over b at alpha: how a control dimmed to 45% looks on its
// background.
func mix(a, b color, alpha float64) color {
	ch := func(x, y float64) color { return color(math.Round(x*alpha + y*(1-alpha))) }
	return ch(a.r(), b.r())<<16 | ch(a.g(), b.g())<<8 | ch(a.b(), b.b())
}

// palette is every colour the window draws with: the window, what is raised
// off it (their lines, the card, the message box) and the lines between;
// the ink and the grey; the accent (the person's own lines, the timer, the
// focus ring); attention (the card's edge, an agent, the last ten seconds);
// allowed and refused; and a face's colours, four in turn.
type palette struct {
	surface, raised, line, ink, muted color
	accent, accentInk, accentSoft     color
	attn, attnSoft, ok, no            color
	faces                             [4]struct{ bg, fg color }
	dim                               color
}

var lightPalette = palette{
	surface: 0xF7F8FA, raised: 0xFFFFFF, line: 0xDFE3EA, ink: 0x1A1D23, muted: 0x636B78,
	accent: 0x2563D9, accentInk: 0xFFFFFF, accentSoft: 0xE3ECFC,
	attn: 0xC77700, attnSoft: 0xFFF4E0, ok: 0x1F8A4C, no: 0xC2352A,
	faces: [4]struct{ bg, fg color }{
		{0xE3ECFC, 0x2563D9}, {0xE5F3EA, 0x1F7A45}, {0xF6E6F3, 0x9A2F84}, {0xE9E6FB, 0x5140B8},
	},
	dim: 0x000000,
}

var darkPalette = palette{
	surface: 0x1D2026, raised: 0x272B33, line: 0x363B45, ink: 0xECEEF2, muted: 0x9AA2AF,
	accent: 0x5B8EF0, accentInk: 0x0D1320, accentSoft: 0x1F2C45,
	attn: 0xF0A43A, attnSoft: 0x3A2C14, ok: 0x5FC98A, no: 0xF07A6E,
	faces: [4]struct{ bg, fg color }{
		{0x1F2C45, 0x8DB2F5}, {0x1D3427, 0x7FD1A8}, {0x3A2137, 0xE7A1D8}, {0x2A2545, 0xB8ADF5},
	},
	dim: 0x000000,
}
