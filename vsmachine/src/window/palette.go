package window

// ---- the window's colours ---- The same on Windows and Linux, so the two
// windows look like one product: the window, the white of the text boxes,
// the ink and the grey, and the countdown's red near its end.

// color is 0xRRGGBB.
type color uint32

type palette struct{ surface, raised, ink, muted, no color }

var lightPalette = palette{surface: 0xF7F8FA, raised: 0xFFFFFF, ink: 0x1A1D23, muted: 0x636B78, no: 0xC2352A}
