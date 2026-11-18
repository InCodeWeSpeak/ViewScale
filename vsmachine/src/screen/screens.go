package screen

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"sort"
	"strconv"

)

// Named for where they are rather than for what Windows calls them: nobody at a
// desk knows which of two monitors is \\.\DISPLAY2, and everybody knows which
// one is on the left.
func Named(found []wire.ScreenInfo) []wire.ScreenInfo {
	sort.Slice(found, func(i, j int) bool {
		if found[i].X != found[j].X {
			return found[i].X < found[j].X
		}
		return found[i].Y < found[j].Y
	})
	if len(found) == 1 {
		found[0].Name = "This screen"
		return found
	}
	for i := range found {
		found[i].Name = place(i, len(found), found[i].Primary)
	}
	return found
}

func place(i, of int, primary bool) string {
	name := ""
	switch {
	case of == 2 && i == 0:
		name = "Left"
	case of == 2:
		name = "Right"
	case of == 3:
		name = []string{"Left", "Middle", "Right"}[i]
	default:
		name = "Screen " + strconv.Itoa(i+1)
	}
	if primary {
		name += " (main)"
	}
	return name
}

// absoluteRange is the coordinate space SendInput speaks in when a move is
// absolute: the virtual desktop stretched over 0..65535 in both directions,
// whatever its real size.
const absoluteRange = 65535

// AbsoluteOn turns a fraction of the picture into one of those numbers.
func AbsoluteOn(f float64, origin, span, from, whole int) int32 {
	if span <= 0 || whole <= 0 {
		return 0
	}
	at := float64(origin) + f*float64(span)
	out := (at - float64(from)) / float64(whole) * absoluteRange
	if out < 0 {
		return 0
	}
	if out > absoluteRange {
		return absoluteRange
	}
	return int32(out)
}
