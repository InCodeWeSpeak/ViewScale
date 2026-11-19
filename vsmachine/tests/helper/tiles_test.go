package helper_test

import (
	"slices"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/helper"
)

// Tiles cross the connection, either way, as they were sent, and so does every tile.
func TestTileListCrosses(t *testing.T) {
	for _, tc := range []struct {
		tiles []int
		whole bool
	}{{nil, true}, {nil, false}, {[]int{0, 7, 4095}, false}} {
		tiles, whole := helper.ReadTileList(helper.TileList(tc.tiles, tc.whole))
		if !slices.Equal(tiles, tc.tiles) || whole != tc.whole {
			t.Errorf("%v %v came back %v %v", tc.tiles, tc.whole, tiles, whole)
		}
	}
}
