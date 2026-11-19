//go:build linux

package screen_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
	"os"
	"os/exec"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/tests/xvfb"
)

// These exercise the X11 screen code against an X server each test starts
// for itself (Xvfb), so painting the root window never touches the desktop of
// whoever runs the tests. They are skipped where Xvfb is not installed.
func needX(t *testing.T) {
	xvfb.Start(t)
}

// meanRGB is the average colour of a BGRA frame, so a solid root reads back as
// the colour it was set to.
func meanRGB(pixels []byte) (r, g, b int) {
	var sr, sg, sb, n int
	for i := 0; i+4 <= len(pixels); i += 4 {
		sb += int(pixels[i])
		sg += int(pixels[i+1])
		sr += int(pixels[i+2])
		n++
	}
	if n == 0 {
		return 0, 0, 0
	}
	return sr / n, sg / n, sb / n
}

func TestX11Capture(t *testing.T) {
	needX(t)
	src, err := screen.OpenSource(role.Role{Kind: role.Session})
	if err != nil {
		t.Fatalf("openSource: %v", err)
	}
	defer src.Release()
	_, _, w, h := src.Origin()
	t.Logf("root is %dx%d", w, h)
	if w <= 0 || h <= 0 {
		t.Fatalf("bad size %dx%d", w, h)
	}

	paint := func(hex string) []byte {
		if err := exec.Command("xsetroot", "-solid", hex).Run(); err != nil {
			t.Skipf("xsetroot %s: %v", hex, err)
		}
		pixels, err := src.Grab()
		if err != nil {
			t.Fatalf("grab after %s: %v", hex, err)
		}
		if len(pixels) != w*h*4 {
			t.Fatalf("grab %s: got %d bytes, want %d", hex, len(pixels), w*h*4)
		}
		return pixels
	}

	r1, g1, b1 := meanRGB(paint("#1030c0")) // blue
	t.Logf("blue root mean rgb = %d,%d,%d", r1, g1, b1)
	if !(b1 > r1 && b1 > g1) {
		t.Fatalf("blue root did not read blue: %d,%d,%d", r1, g1, b1)
	}
	r2, g2, b2 := meanRGB(paint("#c03010")) // red
	t.Logf("red root mean rgb = %d,%d,%d", r2, g2, b2)
	if !(r2 > g2 && r2 > b2) {
		t.Fatalf("red root did not read red: %d,%d,%d", r2, g2, b2)
	}
}

// TestX11Frame drives the whole capture pipeline and writes one JPEG, so the
// output can be looked at. Set VS_FRAME_OUT to a path to enable it.
func TestX11Frame(t *testing.T) {
	needX(t)
	out := os.Getenv("VS_FRAME_OUT")
	if out == "" {
		t.Skip("set VS_FRAME_OUT to write a frame")
	}
	cap, err := screen.NewLocalCapturer(role.Role{Kind: role.Session})
	if err != nil {
		t.Fatalf("newLocalCapturer: %v", err)
	}
	w, h, err := cap.Open(80)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer cap.Close()
	if _, whole, err := cap.Next(); err != nil || !whole {
		t.Fatalf("Next: whole=%v err=%v", whole, err)
	}
	frame, err := cap.Picture(nil, true)
	if err != nil || len(frame) == 0 {
		t.Fatalf("Picture: err=%v len=%d", err, len(frame))
	}
	if err := os.WriteFile(out, frame, 0o644); err != nil {
		t.Fatalf("write %s: %v", out, err)
	}
	t.Logf("wrote %d-byte JPEG (%dx%d) to %s", len(frame), w, h, out)
}
