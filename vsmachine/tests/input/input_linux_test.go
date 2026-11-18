package input_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
)

// needXInput is needX for what drives the display rather than reads it.
func needXInput(t *testing.T) {
	if os.Getenv("DISPLAY") == "" {
		t.Skip("no DISPLAY")
	}
	os.Unsetenv("WAYLAND_DISPLAY")
	os.Unsetenv("XDG_SESSION_TYPE")
}

func TestX11Input(t *testing.T) {
	needXInput(t)
	inj, err := input.NewX11Injector(role.Role{Kind: role.Session})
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

func TestX11Clipboard(t *testing.T) {
	needXInput(t)
	// Reading before we own it exercises the ConvertSelection path; it may be
	// empty, which is fine.
	before, err := input.X11ClipboardText(role.Role{Kind: role.Session})
	if err != nil {
		t.Fatalf("read clipboard: %v", err)
	}
	t.Logf("clipboard before = %q", before)

	const want = "viewscale-clip-✓-42"
	if err := input.X11SetClipboard(role.Role{Kind: role.Session}, want); err != nil {
		t.Fatalf("set clipboard: %v", err)
	}
	got, err := input.X11ClipboardText(role.Role{Kind: role.Session})
	if err != nil {
		t.Fatalf("read back clipboard: %v", err)
	}
	if got != want {
		t.Fatalf("clipboard round-trip: got %q, want %q", got, want)
	}
	t.Logf("clipboard round-trip ok: %q", got)
}
