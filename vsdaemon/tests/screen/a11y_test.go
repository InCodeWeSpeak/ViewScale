package screen_test

import (
	"strings"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/screen"
)

func TestNormalizeBox(t *testing.T) {
	x, y, w, h, ok := screen.NormalizeBox(0, 0, 1000, 500, 100, 50, 200, 100)
	if !ok || x != 0.2 || y != 0.2 || w != 0.2 || h != 0.2 {
		t.Fatalf("got (%v, %v, %v, %v, %v)", x, y, w, h, ok)
	}
	// Non-zero capture origin (e.g. secondary monitor on Windows).
	x, y, w, h, ok = screen.NormalizeBox(1920, 0, 1920, 1080, 2880, 540, 0, 20)
	if ok {
		t.Fatalf("zero-width accepted: (%v, %v, %v, %v)", x, y, w, h)
	}
	x, y, w, h, ok = screen.NormalizeBox(1920, 0, 1920, 1080, 2400, 270, 960, 540)
	if !ok || x != 0.5 || y != 0.5 || w != 0.5 || h != 0.5 {
		t.Fatalf("secondary monitor: (%v, %v, %v, %v, %v)", x, y, w, h, ok)
	}
	// Off-screen center rejected.
	if _, _, _, _, ok := screen.NormalizeBox(0, 0, 1000, 500, 1200, 100, 50, 50); ok {
		t.Fatal("off-screen element accepted")
	}
}

func TestClipText(t *testing.T) {
	if got := screen.ClipText("  hello\n\t world  "); got != "hello world" {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("a", 300)
	if got := screen.ClipText(long); len(got) != 200 {
		t.Fatalf("clipped len %d, want 200", len(got))
	}
}
