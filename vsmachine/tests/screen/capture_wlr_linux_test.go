//go:build linux

package screen_test

import (
	"encoding/binary"
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
	"os"
	"os/exec"
	"testing"
	"time"
)

// ToBGRA is checked on its own. The live tests need a compositor that offers
// wlr-screencopy and are skipped without one; in CI a headless Sway stands in
// for Hyprland (.github/workflows/build-linux.yml):
//
//	WLR_BACKENDS=headless WLR_RENDERER=pixman sway -c /dev/null &
//	WAYLAND_DISPLAY=wayland-1 SWAYSOCK=... go test -run Wlr ./vsmachine

func TestWlrFormats(t *testing.T) {
	word := func(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
	// One pixel, red 0xc0, green 0x30, blue 0x10, in each format a compositor may
	// hand over.
	cases := []struct {
		name   string
		format uint32
		pixel  []byte
	}{
		{"XRGB8888", screen.ShmXRGB8888, []byte{0x10, 0x30, 0xc0, 0x00}},
		{"ARGB8888", screen.ShmARGB8888, []byte{0x10, 0x30, 0xc0, 0xff}},
		{"XBGR8888", screen.ShmXBGR8888, []byte{0xc0, 0x30, 0x10, 0x00}},
		{"ABGR8888", screen.ShmABGR8888, []byte{0xc0, 0x30, 0x10, 0xff}},
		{"XRGB2101010", screen.ShmXRGB2101010, word(0xc0<<22 | 0x30<<12 | 0x10<<2)},
		{"ARGB2101010", screen.ShmARGB2101010, word(3<<30 | 0xc0<<22 | 0x30<<12 | 0x10<<2)},
		{"XBGR2101010", screen.ShmXBGR2101010, word(0x10<<22 | 0x30<<12 | 0xc0<<2)},
		{"ABGR2101010", screen.ShmABGR2101010, word(3<<30 | 0x10<<22 | 0x30<<12 | 0xc0<<2)},
	}
	for _, c := range cases {
		if !screen.Readable(c.format) {
			t.Errorf("%s: not readable", c.name)
		}
		out := make([]byte, 4)
		screen.ToBGRA(out, c.pixel, c.format, 1, 1, 4, false)
		if out[0] != 0x10 || out[1] != 0x30 || out[2] != 0xc0 {
			t.Errorf("%s: got BGR %x,%x,%x, want 10,30,c0", c.name, out[0], out[1], out[2])
		}
	}
}

func TestWlrRows(t *testing.T) {
	// Two one-pixel rows padded to eight bytes, drawn bottom-up.
	src := []byte{
		1, 1, 1, 0, 9, 9, 9, 9,
		2, 2, 2, 0, 9, 9, 9, 9,
	}
	out := make([]byte, 8)
	screen.ToBGRA(out, src, screen.ShmXRGB8888, 1, 2, 8, true)
	if out[0] != 2 || out[4] != 1 {
		t.Fatalf("rows read %v, want the second row first and no padding", out)
	}
}

// needWlr skips unless the session's compositor offers wlr-screencopy.
func needWlr(t *testing.T) {
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("no WAYLAND_DISPLAY")
	}
	src, err := screen.NewWlrGrabber()
	if errors.Is(err, screen.ErrNoScreencopy) {
		t.Skip("compositor offers no wlr-screencopy")
	}
	if err != nil {
		t.Fatalf("newWlrGrabber: %v", err)
	}
	src.Release()
}

func TestWlrCapture(t *testing.T) {
	needWlr(t)
	src, err := screen.OpenSource(role.Role{Kind: role.Session})
	if err != nil {
		t.Fatalf("openSource: %v", err)
	}
	defer src.Release()
	g, ok := src.(*screen.WlrGrabber)
	if !ok {
		t.Fatalf("openSource gave a %T, want the wlr-screencopy grabber", src)
	}
	_, _, w, h := src.Origin()
	t.Logf("output is %dx%d, format %#x, stride %d", w, h, g.Format, g.Stride)
	if w <= 0 || h <= 0 {
		t.Fatalf("bad size %dx%d", w, h)
	}

	// Sway hands the background to swaybg, which redraws a moment after the
	// command, so each colour is waited for rather than read once.
	paint := func(hex string, reads func(r, g, b int) bool) {
		if err := exec.Command("swaymsg", "output", "*", "bg", hex, "solid_color").Run(); err != nil {
			t.Skipf("swaymsg %s: %v", hex, err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			pixels, err := src.Grab()
			if err != nil {
				t.Fatalf("grab after %s: %v", hex, err)
			}
			if len(pixels) != w*h*4 {
				t.Fatalf("grab %s: got %d bytes, want %d", hex, len(pixels), w*h*4)
			}
			r, gr, b := meanRGB(pixels)
			if reads(r, gr, b) {
				t.Logf("%s reads %d,%d,%d", hex, r, gr, b)
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s background read %d,%d,%d", hex, r, gr, b)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	paint("#1030c0", func(r, g, b int) bool { return b > 150 && r < 60 && g < 80 })
	paint("#c03010", func(r, g, b int) bool { return r > 150 && g < 80 && b < 60 })

	// Every frame is an object, and its id goes back to be used again.
	for i := 0; i < 200; i++ {
		if _, err := src.Grab(); err != nil {
			t.Fatalf("grab %d: %v", i, err)
		}
	}
	if g.W.Next > 32 {
		t.Fatalf("ids reached %d after 200 frames; deleted ones are not reused", g.W.Next)
	}
}
