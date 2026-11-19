package session_test

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
)

// An installed Device on a Wayland seat sees the desktop through the copy it
// started there, as the signed-in person, and never through a capture of its
// own, which on GNOME comes back black. On Xorg it keeps capturing the seat
// itself and the copy offers no screen.
func TestWaylandSeatThroughCopy(t *testing.T) {
	// The runner has nothing graphical installed; the seat under test is a desktop.
	screen.DesktopInstalled = func() bool { return true }
	defer func() { screen.DesktopInstalled = host.HasDesktop }()
	// The copy's side: started with the socket the compositor bound, whatever
	// its number, it is on Wayland and offers its screen and keys (RunAgent);
	// on Xorg it is not, and offers neither. As root On is the
	// service's, which is never on Wayland.
	if os.Geteuid() != 0 {
		socket := host.LowestWayland([]string{"wayland-0", "wayland-1"}, func(name string) bool { return name == "wayland-1" })
		t.Setenv("WAYLAND_DISPLAY", socket)
		t.Setenv("DISPLAY", "")
		t.Setenv("XDG_SESSION_TYPE", "wayland")
		if socket != "wayland-1" || !wayland.On(role.Role{Kind: role.Session}) {
			t.Fatalf("a copy started with WAYLAND_DISPLAY=%q is not on Wayland", socket)
		}
		t.Setenv("WAYLAND_DISPLAY", "")
		t.Setenv("DISPLAY", ":0")
		t.Setenv("XDG_SESSION_TYPE", "x11")
		if wayland.On(role.Role{Kind: role.Session}) {
			t.Fatal("a copy on Xorg took itself for Wayland")
		}
	}

	// The service's side: once the copy has linked its screen and keys, the
	// screen is asked of the copy. The links are real ones over a Unix socket,
	// greeted as the copy greets them.
	seat := bridge.NewHelper()
	service := desktop.New(role.Role{Kind: role.Service}, seat)
	unlink := seat.Unlink
	t.Cleanup(unlink)
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "link"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	linked := func(role string, answer func(kind byte, body []byte) ([]byte, error)) {
		theirs, err := bridge.Dial(listener.Addr().String(), role)
		if err != nil {
			t.Fatal(err)
		}
		go bridge.Serve(theirs, answer)
		service, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		seat.Greet(service)
	}
	asked := make(chan byte, 8)
	linked(bridge.RoleFrames, func(kind byte, body []byte) ([]byte, error) {
		asked <- kind
		if kind == bridge.AskOpen {
			return json.Marshal(desktop.OpenReply{Width: 1280, Height: 800})
		}
		return nil, nil
	})
	linked(bridge.RoleInput, func(kind byte, body []byte) ([]byte, error) {
		if kind == bridge.AskClipboard {
			return []byte("from the copy"), nil
		}
		return nil, nil
	})

	c, err := service.Capturer()
	if _, linked := c.(*desktop.LinkedCapturer); err != nil || !linked {
		t.Fatalf("a Wayland seat was captured by %T (%v), not asked of the copy", c, err)
	}
	if w, h, err := c.Open(80); err != nil || w != 1280 || h != 800 {
		t.Fatalf("the copy's screen opened at %dx%d, %v", w, h, err)
	}
	if kind := <-asked; kind != bridge.AskOpen {
		t.Fatalf("the copy was asked %d, not to open its screen", kind)
	}
	c.Close()
	if text, err := service.ReadClipboard(); err != nil || text != "from the copy" {
		t.Fatalf("the clipboard read %q, %v, not the copy's", text, err)
	}

	// Xorg, or nobody signed in: no copy offers a screen, and the service
	// captures the seat itself.
	unlink()
	c, err = service.Capturer()
	if _, linked := c.(*desktop.LinkedCapturer); err != nil || linked {
		t.Fatalf("an Xorg seat was captured by %T (%v), not directly", c, err)
	}
}
