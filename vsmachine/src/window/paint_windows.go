package window

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"math"
	"unsafe"

)

// ---- drawing the window ---- Everything the window draws itself -- faces,
// bubbles, the question card, its buttons -- is drawn into a bitmap of its own
// and copied to the screen in one go, so nothing flickers as it is redrawn.
// Shapes are drawn here, smoothed at their edges, rather than by GDI, which
// draws rounded corners jagged, or GDI+, whose sizes are floats that a call
// from Go cannot hand it on ARM. Text is GDI's own, ClearType included.

var (
	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procBitBlt             = gdi32.NewProc("BitBlt")
	procGdiFlush           = gdi32.NewProc("GdiFlush")
	procGetTextFace        = gdi32.NewProc("GetTextFaceW")
)

// A color is 0xRRGGBB (palette.go), which is also how a pixel of the bitmap is
// laid out.

// colorref is the same colour as GDI takes it, 0x00BBGGRR.
func (c color) colorref() uintptr { return rgb(uint32(c>>16&0xff), uint32(c>>8&0xff), uint32(c&0xff)) }

// corners are the radii of a rounded box: top left, top right, bottom right,
// bottom left.
type corners [4]float64

func even(r float64) corners { return corners{r, r, r, r} }

type dibInfo struct {
	size                     uint32
	width, height            int32
	planes, bitCount         uint16
	compression, sizeImage   uint32
	xPerMeter, yPerMeter     int32
	colorsUsed, colorsImport uint32
	colors                   [4]byte
}

// canvas is a bitmap to draw in, and a DC to draw text in it with.
type canvas struct {
	dc, bitmap, old uintptr
	pix             []uint32
	w, h            int
}

// newCanvas is a canvas the size given, compatible with screen.
func newCanvas(screen uintptr, w, h int) *canvas {
	w, h = max(w, 1), max(h, 1)
	c := &canvas{w: w, h: h}
	c.dc, _, _ = procCreateCompatibleDC.Call(screen)
	info := dibInfo{size: 40, width: int32(w), height: -int32(h), planes: 1, bitCount: 32}
	var bits unsafe.Pointer
	c.bitmap, _, _ = procCreateDIBSection.Call(c.dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if c.bitmap == 0 || bits == nil {
		procDeleteDC.Call(c.dc)
		return nil
	}
	c.pix = unsafe.Slice((*uint32)(bits), w*h)
	c.old, _, _ = procSelectObject.Call(c.dc, c.bitmap)
	procSetBkMode.Call(c.dc, 1) // TRANSPARENT
	return c
}

func (c *canvas) free() {
	if c == nil {
		return
	}
	procSelectObject.Call(c.dc, c.old)
	procDeleteObject.Call(c.bitmap)
	procDeleteDC.Call(c.dc)
}

// show copies the canvas to the screen at x, y.
func (c *canvas) show(screen uintptr, x, y int) {
	procGdiFlush.Call()
	procBitBlt.Call(screen, uintptr(x), uintptr(y), uintptr(c.w), uintptr(c.h), c.dc, 0, 0, 0x00CC0020) // SRCCOPY
}

// fill paints a plain rectangle, edge to edge.
func (c *canvas) fill(x, y, w, h int, col color) {
	procGdiFlush.Call()
	x0, y0, x1, y1 := max(x, 0), max(y, 0), min(x+w, c.w), min(y+h, c.h)
	for py := y0; py < y1; py++ {
		row := c.pix[py*c.w : py*c.w+c.w]
		for px := x0; px < x1; px++ {
			row[px] = uint32(col)
		}
	}
}

// plot lays col over one pixel at coverage a.
func (c *canvas) plot(px, py int, col color, a float64) {
	if a <= 0 {
		return
	}
	at := &c.pix[py*c.w+px]
	if a >= 1 {
		*at = uint32(col)
		return
	}
	*at = uint32(mix(col, color(*at&0xffffff), a))
}

// shape paints every pixel of x, y, w, h by how much of it lies inside, which
// coverage answers for the pixel's centre.
func (c *canvas) shape(x, y, w, h float64, col color, coverage func(px, py float64) float64) {
	procGdiFlush.Call()
	x0, y0 := max(int(math.Floor(x)), 0), max(int(math.Floor(y)), 0)
	x1, y1 := min(int(math.Ceil(x+w)), c.w), min(int(math.Ceil(y+h)), c.h)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			c.plot(px, py, col, coverage(float64(px)+0.5, float64(py)+0.5))
		}
	}
}

// boxDistance is how far a point is outside a rounded box, negative inside.
func boxDistance(px, py, x, y, w, h float64, r corners) float64 {
	cx, cy := x+w/2, y+h/2
	dx, dy := px-cx, py-cy
	var radius float64
	switch {
	case dx < 0 && dy < 0:
		radius = r[0]
	case dx >= 0 && dy < 0:
		radius = r[1]
	case dx >= 0:
		radius = r[2]
	default:
		radius = r[3]
	}
	radius = min(radius, w/2, h/2)
	qx := math.Abs(dx) - w/2 + radius
	qy := math.Abs(dy) - h/2 + radius
	outside := math.Hypot(max(qx, 0), max(qy, 0))
	return outside + min(max(qx, qy), 0) - radius
}

func clamp01(v float64) float64 { return min(1, max(0, v)) }

// round paints a rounded box.
func (c *canvas) round(x, y, w, h float64, r corners, col color) {
	c.shape(x, y, w, h, col, func(px, py float64) float64 {
		return clamp01(0.5 - boxDistance(px, py, x, y, w, h, r))
	})
}

// framed paints a rounded box with a one-pixel line round it.
func (c *canvas) framed(x, y, w, h float64, r corners, fill, line color, width float64) {
	c.round(x, y, w, h, r, line)
	inner := corners{max(r[0]-width, 0), max(r[1]-width, 0), max(r[2]-width, 0), max(r[3]-width, 0)}
	c.round(x+width, y+width, w-2*width, h-2*width, inner, fill)
}

// ring paints the edge of a rounded box alone, width wide, leaving its inside
// as it was: the focus ring.
func (c *canvas) ring(x, y, w, h float64, r corners, width float64, col color) {
	inner := corners{max(r[0]-width, 0), max(r[1]-width, 0), max(r[2]-width, 0), max(r[3]-width, 0)}
	c.shape(x, y, w, h, col, func(px, py float64) float64 {
		out := clamp01(0.5 - boxDistance(px, py, x, y, w, h, r))
		in := clamp01(0.5 - boxDistance(px, py, x+width, y+width, w-2*width, h-2*width, inner))
		return out - in
	})
}

// circle paints a disc d across with its top left at x, y.
func (c *canvas) circle(x, y, d float64, col color) { c.round(x, y, d, d, even(d/2), col) }

// shadow paints a soft shadow under a rounded box, blur wide and dropped dy.
func (c *canvas) shadow(x, y, w, h float64, r corners, blur, dy, strength float64) {
	c.shape(x-blur, y-blur+dy, w+2*blur, h+2*blur, 0, func(px, py float64) float64 {
		d := boxDistance(px, py-dy, x, y, w, h, r)
		return strength * clamp01(1-d/blur) * clamp01(1-d/blur)
	})
}

// ---- text ----

const (
	dtCenter      = 0x0001
	dtRight       = 0x0002
	dtVCenter     = 0x0004
	dtWordBreak   = 0x0010
	dtSingleLine  = 0x0020
	dtCalcRect    = 0x0400
	dtNoPrefix    = 0x0800
	dtEditCtl     = 0x2000
	dtEndEllipsis = 0x8000
)

// text draws words in a box: flags are DrawText's, and DT_NOPREFIX is always
// among them, so & is itself.
func (c *canvas) text(words string, font uintptr, col color, x, y, w, h int, flags uintptr) {
	procSelectObject.Call(c.dc, font)
	procSetTextColor.Call(c.dc, col.colorref())
	box := platform.Rect{Left: int32(x), Top: int32(y), Right: int32(x + w), Bottom: int32(y + h)}
	procDrawText.Call(c.dc, uintptr(unsafe.Pointer(utf16(words))), ^uintptr(0), uintptr(unsafe.Pointer(&box)), flags|dtNoPrefix)
}

// measure is how big words come out in font: on one line, or broken to fit
// width when wrap.
func measure(dc uintptr, words string, font uintptr, width int, wrap bool) (int, int) {
	procSelectObject.Call(dc, font)
	box := platform.Rect{Right: int32(max(width, 1))}
	flags := uintptr(dtCalcRect | dtNoPrefix)
	if wrap {
		flags |= dtWordBreak | dtEditCtl
	} else {
		flags |= dtSingleLine
	}
	if words == "" {
		words = " "
	}
	procDrawText.Call(dc, uintptr(unsafe.Pointer(utf16(words))), ^uintptr(0), uintptr(unsafe.Pointer(&box)), flags)
	return int(box.Right - box.Left), int(box.Bottom - box.Top)
}
