package wire_test

import (
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// A page or desktop opens at the size asked for, 1920x1080 when none is or
// it is no size a screen has, and always at an even width.
func TestPageSize(t *testing.T) {
	for _, c := range []struct{ w, h, wantW, wantH int }{
		{0, 0, 1920, 1080},
		{1280, 720, 1280, 720},
		{1281, 801, 1280, 801},
		{100, 720, 1920, 1080},
		{1280, 9000, 1920, 1080},
	} {
		if w, h := wire.PageSize(c.w, c.h); w != c.wantW || h != c.wantH {
			t.Errorf("PageSize(%d, %d) = %dx%d; want %dx%d", c.w, c.h, w, h, c.wantW, c.wantH)
		}
	}
}
