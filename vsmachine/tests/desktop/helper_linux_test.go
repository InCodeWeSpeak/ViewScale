package desktop_test

import (
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"net"
	"path/filepath"
	"testing"

	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
	"sync/atomic"
)

// A sign-out or a switch of user replaces the copy in the seat's session
// while channels stay open. Nothing may keep using the copy that went: the
// screen opened on it fails, the next one opens on the copy that replaced it,
// and the clipboard is asked of the new copy too. A Device once sent every key
// after a sign-out into the closed link until the page was reloaded.
func TestHelperReplacedMidSession(t *testing.T) {
	screen.DesktopInstalled = func() bool { return true }
	defer func() { screen.DesktopInstalled = host.HasDesktop }()
	seat := bridge.NewHelper()
	unlink := seat.Unlink
	t.Cleanup(unlink)
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "link"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })

	service := desktop.New(role.Role{Kind: role.Service, System: true}, seat)
	// helper links a copy, as the copy greets the service: its screen, which
	// opens at width, and its keys, whose clipboard holds clip and which count
	// what they are asked to type into injected.
	helper := func(secret string, width int, clip string, injected *atomic.Int32) {
		linked := func(role string, answer func(kind byte, body []byte) ([]byte, error)) {
			theirs, err := bridge.Dial(listener.Addr().String(), role)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { theirs.Close() })
			go bridge.Serve(theirs, answer)
			service, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			seat.Greet(service)
		}
		linked(bridge.RoleFrames, func(kind byte, _ []byte) ([]byte, error) {
			switch kind {
			case bridge.AskOpen:
				// The first copy's screen is asleep: nobody draws it.
				return json.Marshal(desktop.OpenReply{Width: width, Height: 800, Asleep: secret == "first"})
			case bridge.AskNext:
				return desktop.TileList(nil, true), nil
			}
			return nil, nil
		})
		linked(bridge.RoleInput, func(kind byte, _ []byte) ([]byte, error) {
			switch kind {
			case bridge.AskClipboard:
				return []byte(clip), nil
			case bridge.AskInject:
				injected.Add(1)
			}
			return nil, nil
		})
	}

	var first, second atomic.Int32
	helper("first", 1280, "first copy", &first)
	before, err := service.Capturer()
	if err != nil {
		t.Fatal(err)
	}
	// A screen the copy opened with nobody drawing it keeps its size and is
	// ErrNotDrawn, so it starts saying Screen asleep., as a Device in
	// somebody's own session does.
	if w, _, err := before.Open(80); !errors.Is(err, bridge.ErrNotDrawn) || w != 1280 {
		t.Fatalf("the first copy's screen opened at %d, %v", w, err)
	}
	if text, err := service.ReadClipboard(); err != nil || text != "first copy" {
		t.Fatalf("the clipboard read %q, %v", text, err)
	}
	keys, err := service.Injector()
	if err != nil {
		t.Fatal(err)
	}
	defer keys.Close()
	press := []wire.InputEvent{{Type: "key", Key: "a"}}
	if err := keys.Inject(press); err != nil {
		t.Fatal(err)
	}
	if first.Load() < 2 {
		t.Fatalf("the first copy was asked to type %d times", first.Load())
	}

	// Signed out: the copy goes with its links, and the next session's copy
	// links in its place. Whoever waits on the session hears it moved.
	moved := service.SessionChanged()
	unlink()
	helper("second", 1920, "second copy", &second)
	select {
	case <-moved:
	default:
		t.Fatal("nothing heard the session move")
	}

	if _, _, err := before.Next(); !errors.Is(err, bridge.ErrAccessLost) {
		t.Fatalf("the screen opened on the copy that went answered %v, not Screen closed.", err)
	}
	after, err := service.Capturer()
	if err != nil {
		t.Fatal(err)
	}
	if w, _, err := after.Open(80); err != nil || w != 1920 {
		t.Fatalf("the screen opened again at %d, %v, not on the new copy", w, err)
	}
	if text, err := service.ReadClipboard(); err != nil || text != "second copy" {
		t.Fatalf("the clipboard read %q, %v, not the new copy's", text, err)
	}
	// The keys of a channel that stayed open go to the new copy.
	typed := first.Load()
	if err := keys.Inject(press); err != nil {
		t.Fatalf("typing after the copy was replaced: %v", err)
	}
	if second.Load() != 1 || first.Load() != typed {
		t.Fatalf("typed into the first copy %d more times and the second %d", first.Load()-typed, second.Load())
	}
}
