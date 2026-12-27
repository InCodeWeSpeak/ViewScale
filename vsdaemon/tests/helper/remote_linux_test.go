package helper_test

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/helper"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/screen"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/sound"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wayland"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
)

// session is a copy's own session as the test makes it: a screen width
// wide, asleep or not, a label reported by ReadScreen, and keys that count
// what they are asked to type.
type session struct {
	width    int
	asleep   bool
	label    string
	readErr  error
	hold     chan struct{}
	injected *atomic.Int32
}

func (s *session) None() bool                      { return false }
func (s *session) Screens() []wire.ScreenInfo      { return nil }
func (s *session) Secure() bool                    { return false }
func (s *session) Sound() (sound.Source, error)    { return nil, wire.ErrNoSound }
func (s *session) SessionChanged() <-chan struct{} { return nil }
func (s *session) Capturer() (screen.Capturer, error) {
	return &sessionScreen{s}, nil
}
func (s *session) Injector() (input.Injector, error) { return sessionKeys{s}, nil }
func (s *session) ReadClipboard() (string, error)    { return s.label, s.readErr }
func (s *session) ReadScreen() (wire.ScreenReadResult, error) {
	if s.hold != nil {
		<-s.hold
	}
	if s.readErr != nil {
		return wire.ScreenReadResult{}, s.readErr
	}
	name := s.label
	if name == "" {
		name = "OK"
	}
	return wire.ScreenReadResult{Width: s.width, Height: 800, Elements: []wire.ScreenElement{{Role: "button", Name: name, X: 0.5, Y: 0.5}}}, nil
}

type sessionScreen struct{ s *session }

func (c *sessionScreen) Open(int) (int, int, error) {
	if c.s.asleep {
		return c.s.width, 800, wire.ErrNotDrawn
	}
	return c.s.width, 800, nil
}
func (c *sessionScreen) Next() ([]int, bool, error)          { return nil, true, nil }
func (c *sessionScreen) Picture([]int, bool) ([]byte, error) { return []byte("picture"), nil }
func (c *sessionScreen) Close()                              {}

type sessionKeys struct{ s *session }

func (k sessionKeys) Inject([]wire.InputEvent) error {
	if k.s.injected != nil {
		k.s.injected.Add(1)
	}
	return nil
}
func (k sessionKeys) Close() {}

// link links a copy to seat as the copy links, over a Unix socket, and as
// the service greets it.
func link(t *testing.T, seat *helper.Supervisor, copy helper.Copy) *helper.Conn {
	t.Helper()
	path := filepath.Join(t.TempDir(), "link")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, _ := listener.Accept()
		accepted <- conn
	}()
	conn, err := helper.Link(path, copy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)
	seat.Greet(<-accepted)
	return conn
}

func seatWithDesktop(t *testing.T) *helper.Supervisor {
	t.Helper()
	// The runner has nothing graphical installed; the seat under test is a desktop.
	screen.DesktopInstalled = func() bool { return true }
	t.Cleanup(func() { screen.DesktopInstalled = host.HasDesktop })
	seat := helper.NewSupervisor()
	t.Cleanup(seat.Unlink)
	return seat
}

// A copy on Wayland offers its screen and keys, and on Xorg it does not.
func TestWaylandOn(t *testing.T) {
	socket := host.LowestWayland([]string{"wayland-0", "wayland-1"}, func(name string) bool { return name == "wayland-1" })
	t.Setenv("WAYLAND_DISPLAY", socket)
	t.Setenv("DISPLAY", "")
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	if socket != "wayland-1" || !wayland.On() {
		t.Fatalf("a copy started with WAYLAND_DISPLAY=%q is not on Wayland", socket)
	}
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", ":0")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	if wayland.On() {
		t.Fatal("a copy on Xorg took itself for Wayland")
	}
}

// An installed Device on a Wayland seat sees the desktop through the copy it
// started there, and never through a capture of its own, which on GNOME comes
// back black. With no copy offering it, it captures the seat itself.
func TestSeatThroughCopy(t *testing.T) {
	seat := seatWithDesktop(t)
	remote := seat.Remote()
	link(t, seat, helper.Copy{Desktop: &session{width: 1280, label: "from the copy"}})

	c, err := remote.Capturer()
	if _, linked := c.(*helper.LinkedCapturer); err != nil || !linked {
		t.Fatalf("a Wayland seat was captured by %T (%v), not asked of the copy", c, err)
	}
	if w, h, err := c.Open(80); err != nil || w != 1280 || h != 800 {
		t.Fatalf("the copy's screen opened at %dx%d, %v", w, h, err)
	}
	if picture, err := c.Picture([]int{1, 2}, false); err != nil || string(picture) != "picture" {
		t.Fatalf("the copy's picture came back %q, %v", picture, err)
	}
	c.Close()
	if tree, err := remote.ReadScreen(); err != nil || len(tree.Elements) != 1 || tree.Elements[0].Name != "from the copy" {
		t.Fatalf("ReadScreen answered %+v, %v, not the copy's", tree, err)
	}

	// Xorg, or nobody signed in: no copy offers a screen, and the service
	// captures the seat itself.
	seat.Unlink()
	c, err = remote.Capturer()
	if _, linked := c.(*helper.LinkedCapturer); err != nil || linked {
		t.Fatalf("an Xorg seat was captured by %T (%v), not directly", c, err)
	}
}

// A sign-out or a switch of user replaces the copy in the seat's session
// while channels stay open. Nothing may keep using the copy that went: the
// screen opened on it fails, the next one opens on the copy that replaced it,
// and the clipboard is asked of the new copy too. A Device once sent every key
// after a sign-out into the closed link until the page was reloaded.
func TestCopyReplacedMidSession(t *testing.T) {
	seat := seatWithDesktop(t)
	remote := seat.Remote()
	var first, second atomic.Int32
	link(t, seat, helper.Copy{Desktop: &session{width: 1280, asleep: true, label: "first copy", injected: &first}})
	before, err := remote.Capturer()
	if err != nil {
		t.Fatal(err)
	}
	// A screen the copy opened with nobody drawing it keeps its size and is
	// ErrNotDrawn, so it starts saying Screen asleep., as a Device in
	// somebody's own session does.
	if w, _, err := before.Open(80); !errors.Is(err, wire.ErrNotDrawn) || w != 1280 {
		t.Fatalf("the first copy's screen opened at %d, %v", w, err)
	}
	keys, err := remote.Injector()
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

	// Signed out: the copy goes with its connection, and the next session's
	// copy links in its place. Whoever waits on the session hears it moved.
	moved := remote.SessionChanged()
	seat.Unlink()
	link(t, seat, helper.Copy{Desktop: &session{width: 1920, label: "second copy", injected: &second}})
	select {
	case <-moved:
	default:
		t.Fatal("nothing heard the session move")
	}
	if _, _, err := before.Next(); !errors.Is(err, wire.ErrAccessLost) {
		t.Fatalf("the screen opened on the copy that went answered %v, not Screen closed.", err)
	}
	after, err := remote.Capturer()
	if err != nil {
		t.Fatal(err)
	}
	if w, _, err := after.Open(80); err != nil || w != 1920 {
		t.Fatalf("the screen opened again at %d, %v, not on the new copy", w, err)
	}
	if tree, err := remote.ReadScreen(); err != nil || len(tree.Elements) != 1 || tree.Elements[0].Name != "second copy" {
		t.Fatalf("ReadScreen answered %+v, %v, not the new copy's", tree, err)
	}
	// The keys of a channel that stayed open go to the new copy.
	typed := first.Load()
	if err := keys.Inject(press); err != nil {
		t.Fatalf("typing after the copy was replaced: %v", err)
	}
	if first.Load() != typed || second.Load() == 0 {
		t.Fatalf("after the copy was replaced the first typed %d more and the second %d", first.Load()-typed, second.Load())
	}
}

// An error the copy sends is the same sentinel on the service's side whenever
// the service tells it apart, by its code; one with no code crosses as its
// words.
func TestErrorsCrossAsSentinels(t *testing.T) {
	seat := seatWithDesktop(t)
	copy := &session{readErr: wire.ErrNoSound}
	link(t, seat, helper.Copy{Desktop: copy})
	if _, err := seat.Remote().ReadScreen(); !errors.Is(err, wire.ErrNoSound) {
		t.Fatalf("a coded error crossed as %v", err)
	}
	copy.readErr = errors.New("plain words")
	if _, err := seat.Remote().ReadScreen(); err == nil || err.Error() != "plain words" || wire.CodeOf(err) != "" {
		t.Fatalf("an uncoded error crossed as %v", err)
	}
}

// An ask the copy does not answer in time fails, and closes the connection,
// and with it the copy; asks in another lane are not held behind it.
func TestUnansweredAskClosesTheLink(t *testing.T) {
	seat := seatWithDesktop(t)
	remote := seat.Remote()
	held := make(chan struct{})
	defer close(held)
	link(t, seat, helper.Copy{Desktop: &session{width: 640, hold: held}})
	failed := make(chan error, 1)
	go func() {
		_, err := remote.ReadScreen()
		failed <- err
	}()
	time.Sleep(100 * time.Millisecond)
	c, err := remote.Capturer()
	if err != nil {
		t.Fatal(err)
	}
	if w, _, err := c.Open(80); err != nil || w != 640 {
		t.Fatalf("the screen waited behind ReadScreen: %d, %v", w, err)
	}
	select {
	case err := <-failed:
		if err == nil {
			t.Fatal("an ask never answered succeeded")
		}
	case <-time.After(helper.Limit + screen.ReadLimit + 2*time.Second):
		t.Fatal("an ask never answered was waited on past its limit")
	}
	if _, _, err := c.Next(); err == nil {
		t.Fatal("the connection stayed open after an ask went unanswered")
	}
}

// An answer carrying another ask's id is not taken for this ask's: the ask
// fails and the connection closes, rather than every answer after it landing
// on the wrong ask.
func TestCrossedAnswerClosesTheLink(t *testing.T) {
	seat := seatWithDesktop(t)
	service, copy := net.Pipe()
	defer copy.Close()
	go seat.Greet(service)
	copy.Write([]byte(helper.OfferScreen + "\n"))
	go func() {
		header := make([]byte, 9)
		if _, err := io.ReadFull(copy, header); err != nil {
			return
		}
		io.CopyN(io.Discard, copy, int64(binary.BigEndian.Uint32(header[5:])))
		answer := make([]byte, 9)
		answer[0] = 0x80
		binary.BigEndian.PutUint32(answer[1:], binary.BigEndian.Uint32(header[1:])+1)
		copy.Write(answer)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		c, err := seat.Remote().Capturer()
		if _, linked := c.(*helper.LinkedCapturer); err == nil && linked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the copy never linked")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := seat.Remote().ReadScreen(); err == nil {
		t.Fatal("a crossed answer was taken")
	}
	time.Sleep(100 * time.Millisecond)
	if c, _ := seat.Remote().Capturer(); c != nil {
		if _, linked := c.(*helper.LinkedCapturer); linked {
			t.Fatal("the connection stayed open after a crossed answer")
		}
	}
}

// window is a copy's window as the test makes it: it answers each question
// with said after wait, and notes what was withdrawn.
type window struct {
	said      wire.Choice
	wait      time.Duration
	asked     chan helper.ApproveAsk
	mu        sync.Mutex
	withdrawn []string
}

func (w *window) Ask(q helper.ApproveAsk, answer func(wire.Choice)) {
	w.asked <- q
	go func() {
		time.Sleep(w.wait)
		answer(w.said)
	}()
}

func (w *window) Withdraw(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.withdrawn = append(w.withdrawn, id)
}

func (w *window) WithdrawAll() {}

var deskCommand = wire.Question{Kind: wire.KindCommands, Who: "Maya <maya@example.com>", Offers: wire.OffersAllow}

// With no window to ask, nobody is asked, and Linux asks zenity instead.
func TestDeskWithNobodyLinked(t *testing.T) {
	deadline := time.Now().Add(time.Second)
	for {
		said, _, asked := helper.Desk.Ask(deskCommand, time.Second, nil)
		if !asked && said == wire.ChoiceNobody {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("with nobody linked: %q, asked %v", said, asked)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Every window is asked, the first answer is the computer's, and every window
// is told to put the question away -- the late answer counting for nothing.
func TestDeskTakesTheFirstAnswer(t *testing.T) {
	amy := &window{said: wire.ChoiceDeny, wait: 400 * time.Millisecond, asked: make(chan helper.ApproveAsk, 1)}
	bo := &window{said: wire.ChoiceAllow, wait: 50 * time.Millisecond, asked: make(chan helper.ApproveAsk, 1)}
	link(t, seatWithDesktop(t), helper.Copy{Window: amy})
	link(t, seatWithDesktop(t), helper.Copy{Window: bo})
	said, _, asked := helper.Desk.Ask(deskCommand, 5*time.Second, nil)
	if !asked || said != wire.ChoiceAllow {
		t.Fatalf("got %q, asked %v", said, asked)
	}
	a, b := <-amy.asked, <-bo.asked
	if a.ID != b.ID || a.Command != deskCommand.Command {
		t.Fatalf("asked %q under %q and %q", a.Command, a.ID, b.ID)
	}
	time.Sleep(600 * time.Millisecond)
	for _, w := range []*window{amy, bo} {
		w.mu.Lock()
		withdrawn := w.withdrawn
		w.mu.Unlock()
		if len(withdrawn) != 1 || withdrawn[0] != a.ID {
			t.Fatalf("withdrew %v", withdrawn)
		}
	}
	raw, _ := json.Marshal(a)
	if len(raw) == 0 {
		t.Fatal("the question does not cross")
	}
}

var _ desktop.Desktop = (*session)(nil)
