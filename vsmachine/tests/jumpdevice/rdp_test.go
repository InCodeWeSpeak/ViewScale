package jumpdevice_test

import (
	"bytes"
	"image"
	"image/jpeg"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/jumpdevice"
	"github.com/nakagami/grdp"
)

func TestRDPKeys(t *testing.T) {
	for part, want := range map[string]jumpdevice.ScanKey{
		"enter": {Code: 0x1C}, "esc": {Code: 0x01}, "ctrl": {Code: 0x1D}, "shift": {Code: 0x2A},
		"alt": {Code: 0x38}, "win": {Code: 0xE05B}, "up": {Code: 0xE048}, "delete": {Code: 0xE053},
		"pagedown": {Code: 0xE051}, "space": {Code: 0x39},
		"f1": {Code: 0x3B}, "f10": {Code: 0x44}, "f11": {Code: 0x57}, "f12": {Code: 0x58},
		"f13": {Code: 0x64}, "f23": {Code: 0x6E}, "f24": {Code: 0x76},
		"a": {Code: 0x1E}, "q": {Code: 0x10}, "z": {Code: 0x2C}, "m": {Code: 0x32},
		"1": {Code: 0x02}, "0": {Code: 0x0B}, "/": {Code: 0x35}, "\\": {Code: 0x2B}, "`": {Code: 0x29},
		"A": {Code: 0x1E, Shift: true}, "!": {Code: 0x02, Shift: true}, "+": {Code: 0x0D, Shift: true},
		"?": {Code: 0x35, Shift: true}, `"`: {Code: 0x28, Shift: true},
	} {
		got, ok := jumpdevice.RDPKey(part)
		if !ok || got != want {
			t.Errorf("RDPKey(%q) = %+v, %v; want %+v", part, got, ok, want)
		}
	}
	for _, part := range []string{"é", "f0", "f25", "nosuchkey", ""} {
		if _, ok := jumpdevice.RDPKey(part); ok {
			t.Errorf("RDPKey(%q) known; want unknown", part)
		}
	}
}

func TestSplitUser(t *testing.T) {
	for typed, want := range map[string][2]string{
		`CORP\maya`:        {"CORP", "maya"},
		"maya@corp.local":  {"corp.local", "maya"},
		"Administrator":    {"", "Administrator"},
		" maya ":           {"", "maya"},
		`.\Administrator`:  {".", "Administrator"},
		"a@b@corp.example": {"corp.example", "a@b"},
	} {
		domain, user := jumpdevice.SplitUser(typed)
		if domain != want[0] || user != want[1] {
			t.Errorf("SplitUser(%q) = %q, %q; want %q, %q", typed, domain, user, want[0], want[1])
		}
	}
}

// solid is a bitmap as the host sends one: BGRA rows, w by h, filling the
// rectangle at x, y.
func solid(x, y, w, h int, b, g, r byte) grdp.Bitmap {
	data := make([]byte, w*h*4)
	for i := 0; i < len(data); i += 4 {
		data[i], data[i+1], data[i+2], data[i+3] = b, g, r, 0xFF
	}
	return grdp.Bitmap{DestLeft: x, DestTop: y, DestRight: x + w - 1, DestBottom: y + h - 1,
		Width: w, Height: h, BitsPerPixel: 4, Data: data}
}

func decoded(t *testing.T, picture []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(picture))
	if err != nil {
		t.Fatalf("picture is not a JPEG: %v", err)
	}
	return img
}

// near is whether a JPEG's pixel is within a JPEG's error of r, g, b.
func near(img image.Image, x, y int, r, g, b uint8) bool {
	cr, cg, cb, _ := img.At(x, y).RGBA()
	d := func(a uint32, b uint8) bool { v := int(a>>8) - int(b); return v > -24 && v < 24 }
	return d(cr, r) && d(cg, g) && d(cb, b)
}

// Rectangles drawn into the desktop come out as one picture of the whole of
// it, and nothing more until it changes again.
func TestDesktopIsOneWholePicture(t *testing.T) {
	d := jumpdevice.NewDesktop(320, 200)
	d.Draw([]grdp.Bitmap{solid(0, 0, 160, 200, 0, 0, 255), solid(160, 0, 160, 200, 255, 0, 0)})
	img := decoded(t, d.Picture())
	if img.Bounds().Dx() != 320 || img.Bounds().Dy() != 200 {
		t.Fatalf("picture is %v; want 320x200", img.Bounds())
	}
	if !near(img, 40, 100, 255, 0, 0) || !near(img, 280, 100, 0, 0, 255) {
		t.Fatalf("picture's halves are %v and %v; want red and blue", img.At(40, 100), img.At(280, 100))
	}
	if d.Picture() != nil {
		t.Fatal("an unchanged desktop sent another picture")
	}
	// A bitmap padded past its rectangle fills only the rectangle.
	padded := solid(0, 0, 64, 10, 0, 255, 0)
	padded.DestRight = 9
	d.Draw([]grdp.Bitmap{padded})
	img = decoded(t, d.Picture())
	if !near(img, 4, 4, 0, 255, 0) || !near(img, 40, 4, 255, 0, 0) {
		t.Fatalf("padded bitmap drew %v at 40,4; want red left as it was", img.At(40, 4))
	}
}

// A rectangle past the edge was drawn at a size the desktop is no longer:
// it is clipped, and the desktop keeps its size until Resize, which keeps
// what was drawn. A shorter desktop never grows back from the old height's
// rectangles still arriving.
func TestDesktopClipsAndResizes(t *testing.T) {
	d := jumpdevice.NewDesktop(320, 200)
	d.Picture()
	d.Resize(320, 120)
	d.Draw([]grdp.Bitmap{solid(0, 100, 320, 100, 255, 255, 255), solid(0, 300, 10, 10, 0, 0, 0)})
	if got := d.Size(); got != image.Pt(320, 120) {
		t.Fatalf("desktop is %v after rectangles past its edge; want 320x120", got)
	}
	img := decoded(t, d.Picture())
	if img.Bounds().Dx() != 320 || img.Bounds().Dy() != 120 || !near(img, 160, 110, 255, 255, 255) {
		t.Fatalf("picture is %v, %v at 160,110", img.Bounds(), img.At(160, 110))
	}
	d.Resize(640, 400)
	img = decoded(t, d.Picture())
	if img.Bounds().Dx() != 640 || img.Bounds().Dy() != 400 {
		t.Fatalf("picture is %v after Resize; want 640x400", img.Bounds())
	}
	if !near(img, 160, 110, 255, 255, 255) {
		t.Fatalf("Resize lost what was drawn: %v", img.At(160, 110))
	}
}
