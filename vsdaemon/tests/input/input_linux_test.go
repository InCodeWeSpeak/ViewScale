package input_test

import (
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/tests/xvfb"
)

// needXInput gives the test an X server of its own: what it types and
// clicks, and the clipboard it sets, land there and never on the desktop of
// whoever runs the tests.
func needXInput(t *testing.T) {
	xvfb.Start(t)
}

func TestX11Input(t *testing.T) {
	needXInput(t)
	inj, err := input.NewX11Injector(false)
	if err != nil {
		t.Fatalf("newX11Injector: %v", err)
	}
	events := []wire.InputEvent{
		{Type: "move", X: 0.5, Y: 0.5},
		{Type: "click", X: 0.5, Y: 0.5},
		{Type: "type", Text: "viewscale hi 42"},
		{Type: "key", Key: "ctrl+a"},
		{Type: "key", Key: "enter"},
		{Type: "scroll", X: 0.5, Y: 0.5, Notch: 2},
		{Type: "wait", MS: 20},
	}
	if err := inj.Inject(events); err != nil {
		t.Fatalf("Inject: %v", err)
	}
	t.Log("XTEST injected a move, click, type, ctrl+a, enter, scroll without error")
}
