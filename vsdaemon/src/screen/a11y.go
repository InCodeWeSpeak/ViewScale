package screen

import (
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

// ReadLimit is the longest one accessibility-tree read may take before
// returning whatever it has collected so far.
const ReadLimit = 10 * time.Second

const (
	a11yMaxElements = 400
	a11yMaxDepth    = 20
	a11yMaxText     = 200
)

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}

// ClipText trims whitespace, collapses runs of whitespace to single spaces,
// and caps the string at a11yMaxText runes.
func ClipText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= a11yMaxText {
		return s
	}
	n := 0
	for i := range s {
		if n == a11yMaxText {
			return s[:i]
		}
		n++
	}
	return s
}

// NormalizeBox turns an element's pixel rectangle (bx, by, bw, bh) inside the
// capture rectangle (rx, ry, rw, rh) into 0..1 center coordinates and relative
// size for screen.use. Elements with no area or whose center lies outside the
// capture rectangle return ok=false.
func NormalizeBox(rx, ry, rw, rh, bx, by, bw, bh int) (x, y, w, h float64, ok bool) {
	if rw <= 0 || rh <= 0 || bw <= 0 || bh <= 0 {
		return 0, 0, 0, 0, false
	}
	cx := (float64(bx-rx) + float64(bw)/2) / float64(rw)
	cy := (float64(by-ry) + float64(bh)/2) / float64(rh)
	if cx < 0 || cx > 1 || cy < 0 || cy > 1 {
		return 0, 0, 0, 0, false
	}
	return round4(cx), round4(cy), round4(float64(bw) / float64(rw)), round4(float64(bh) / float64(rh)), true
}

// a11yContainerRole is a layout wrapper skipped unless it carries a name or
// value of its own; its children are still walked.
func a11yContainerRole(role string) bool {
	switch role {
	case "panel", "pane", "filler", "group", "section", "scroll_pane", "viewport",
		"toolbar", "menubar", "menu", "table", "row", "list", "tree", "document",
		"application", "desktop", "unknown", "custom", "separator", "scrollbar",
		"titlebar", "header", "statusbar", "split_pane", "layered_pane", "root_pane",
		"page_tab_list", "tab_list", "form", "grouping", "landmark", "region", "generic":
		return true
	}
	return false
}
