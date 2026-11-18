package input_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"fmt"
	"strings"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/input"
)

// A page's pointer takes a desktop's events: a drag is a press, a move and a
// release, a combination is its modifier held around its key, and a key with
// no name is refused before anything is pressed.
func TestPointerDoesWhatADesktopDoes(t *testing.T) {
	var did []string
	p := input.Pointer{
		Move:   func(x, y float64) { did = append(did, fmt.Sprintf("move %.1f %.1f", x, y)) },
		Press:  func(b string, down bool) { did = append(did, fmt.Sprintf("press %s %v", b, down)) },
		Scroll: func(n float64) { did = append(did, fmt.Sprintf("scroll %.0f", n)) },
		Type:   func(text string) { did = append(did, "type "+text) },
		Known:  func(part string) bool { return part != "nokey" },
		Key:    func(part string, down bool) { did = append(did, fmt.Sprintf("key %s %v", part, down)) },
	}
	err := p.Inject([]wire.InputEvent{
		{Type: "drag", From: &wire.Point{X: 0.1, Y: 0.2}, To: &wire.Point{X: 0.5, Y: 0.6}},
		{Type: "type", Text: "hi"},
		{Type: "key", Key: "ctrl+a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "move 0.1 0.2|press left true|move 0.5 0.6|press left false|type hi|key ctrl true|key a true|key a false|key ctrl false"
	if got := strings.Join(did, "|"); got != want {
		t.Errorf("did %s\nwant %s", got, want)
	}
	did = nil
	if err := p.Inject([]wire.InputEvent{{Type: "key", Key: "ctrl+nokey"}}); err == nil || len(did) != 0 {
		t.Errorf("unnamed key: %v, did %v", err, did)
	}
}
