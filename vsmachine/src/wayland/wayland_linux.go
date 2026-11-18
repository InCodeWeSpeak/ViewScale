//go:build linux

package wayland

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/godbus/dbus/v5"
)

// A Device on a Wayland session captures and drives it through the compositor,
// because Wayland hands the screen to no outside program: video comes over a
// PipeWire node the compositor opens, and input goes back over D-Bus. This is
// GNOME's own remote-desktop path (Mutter's ScreenCast and RemoteDesktop), the
// same one gnome-remote-desktop uses, and it runs unattended -- no consent
// dialog. The PipeWire node is consumed in capture_pipewire_linux.go.

const (
	mutterRD = "org.gnome.Mutter.RemoteDesktop"
	mutterSC = "org.gnome.Mutter.ScreenCast"
	mutterDC = "org.gnome.Mutter.DisplayConfig"
)

// sessionEnvKeys are the variables a screen grab needs but which the graphical
// session exports into the user manager only once the login is fully up. A
// service enabled at login can start before that, so the daemon reads them back
// from the manager when a channel opens instead of trusting its own start-time
// environment. Without this a Device that boots straight to its desktop
// (auto-login) answers a share with "No X display" until the service is
// restarted by hand.
var sessionEnvKeys = []string{
	"WAYLAND_DISPLAY", "DISPLAY", "XAUTHORITY", "XDG_SESSION_TYPE",
	"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS",
}

// EnsureSessionEnv fills in any missing session variable from the user
// manager's environment (`systemctl --user show-environment`), which the
// graphical session populates after it is up. It is a no-op once the display is
// known, so the steady-state path costs nothing.
func EnsureSessionEnv() {
	if os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != "" {
		return
	}
	out, err := exec.Command("systemctl", "--user", "show-environment").Output()
	if err != nil {
		return
	}
	want := make(map[string]bool, len(sessionEnvKeys))
	for _, k := range sessionEnvKeys {
		want[k] = true
	}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok || !want[k] || os.Getenv(k) != "" {
			continue
		}
		os.Setenv(k, v)
	}
}

// On reports whether this session draws through a Wayland compositor,
// where a raw X11 grab is refused and capture goes through PipeWire instead. It
// is the first thing every capture/input/clipboard path calls, so it also
// recovers a session environment the service started too early to inherit.
func On(r role.Role) bool {
	// The computer's Device takes the console (Xorg) path: it drives the seat's
	// active session from outside, which Wayland does not allow, and asks the
	// copy it started in a Wayland session for that one (presence_linux.go). Its
	// own process has no session environment to read anyway.
	if r.Outside() {
		return false
	}
	EnsureSessionEnv()
	return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_SESSION_TYPE") == "wayland"
}

// Session is the Mutter RemoteDesktop + ScreenCast pair that both the
// PipeWire capture and the remote input ride on. One is shared for the daemon
// and reference-counted, so the screen and the pointer keep the same session.
type Session struct {
	conn       *dbus.Conn
	rdPath     dbus.ObjectPath
	scPath     dbus.ObjectPath
	streamPath dbus.ObjectPath
	NodeID     uint32

	mu     sync.Mutex
	width  int
	height int
	refs   int

	// The clipboard rides the same RemoteDesktop session: what the operator last
	// copied over is held here and handed to any app on the Device that pastes.
	clipMu   sync.Mutex
	clipText string
	clipCh   chan *dbus.Signal
	clipDone chan struct{}
}

var (
	wlMu   sync.Mutex
	wlSess *Session
)

// Acquire starts the shared session if it is not up, and hands it back with a
// reference held.
func Acquire() (*Session, error) {
	wlMu.Lock()
	defer wlMu.Unlock()
	if wlSess != nil {
		wlSess.refs++
		return wlSess, nil
	}
	s, err := startWayland()
	if err != nil {
		return nil, err
	}
	s.refs = 1
	wlSess = s
	return s, nil
}

// Release drops a reference, ending the session with the last of them.
func Release() {
	wlMu.Lock()
	defer wlMu.Unlock()
	if wlSess == nil {
		return
	}
	wlSess.refs--
	if wlSess.refs > 0 {
		return
	}
	wlSess.stop()
	wlSess = nil
}

func startWayland() (*Session, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, wire.Failed(wire.CodeFailed, "D-Bus session bus", err.Error())
	}
	s := &Session{conn: conn}

	// A RemoteDesktop session, and a ScreenCast session tied to it, so the two
	// share a coordinate space and one Start drives both.
	if err := conn.Object(mutterRD, "/org/gnome/Mutter/RemoteDesktop").
		Call(mutterRD+".CreateSession", 0).Store(&s.rdPath); err != nil {
		// Mutter inhibits a new session on the lock screen. Say so plainly rather
		// than passing the raw error up: a locked Wayland screen cannot be shared,
		// and the fix is to unlock it (or keep it from locking; see the daemon's
		// idle inhibit while a session is open).
		if strings.Contains(err.Error(), "inhibited") {
			return nil, wire.FeatureUnavailable(wire.CodeFailed, "Screen", "GNOME Wayland screen is locked")
		}
		return nil, wire.PeerRefused(wire.CodeFailed, "Mutter RemoteDesktop", err.Error())
	}
	v, err := conn.Object(mutterRD, s.rdPath).GetProperty(mutterRD + ".Session.SessionId")
	if err != nil {
		s.stop()
		return nil, wire.Failed(wire.CodeFailed, "RemoteDesktop Session.SessionId", err.Error())
	}
	rdID, _ := v.Value().(string)

	props := map[string]dbus.Variant{
		"remote-desktop-session-id": dbus.MakeVariant(rdID),
		"disable-animations":        dbus.MakeVariant(true),
	}
	if err := conn.Object(mutterSC, "/org/gnome/Mutter/ScreenCast").
		Call(mutterSC+".CreateSession", 0, props).Store(&s.scPath); err != nil {
		s.stop()
		return nil, wire.Failed(wire.CodeFailed, "ScreenCast CreateSession", err.Error())
	}

	// The node id arrives as a signal on the stream, so listen before starting.
	ch := make(chan *dbus.Signal, 8)
	conn.Signal(ch)
	defer conn.RemoveSignal(ch)
	if err := conn.AddMatchSignal(
		dbus.WithMatchInterface(mutterSC+".Stream"),
		dbus.WithMatchMember("PipeWireStreamAdded"),
	); err != nil {
		s.stop()
		return nil, wire.Failed(wire.CodeFailed, "PipeWireStreamAdded match", err.Error())
	}

	mprops := map[string]dbus.Variant{"cursor-mode": dbus.MakeVariant(uint32(1))}
	if err := conn.Object(mutterSC, s.scPath).
		Call(mutterSC+".Session.RecordMonitor", 0, primaryConnector(conn), mprops).Store(&s.streamPath); err != nil {
		s.stop()
		return nil, wire.Failed(wire.CodeFailed, "ScreenCast Session.RecordMonitor", err.Error())
	}
	// A linked ScreenCast session is started by starting the RemoteDesktop one.
	if err := conn.Object(mutterRD, s.rdPath).Call(mutterRD+".Session.Start", 0).Err; err != nil {
		s.stop()
		return nil, wire.Failed(wire.CodeFailed, "RemoteDesktop Session.Start", err.Error())
	}

	got := false
	deadline := time.After(5 * time.Second)
	for !got {
		select {
		case sig := <-ch:
			if sig.Path != s.streamPath || len(sig.Body) == 0 {
				continue
			}
			if n, ok := sig.Body[0].(uint32); ok {
				s.NodeID = n
				got = true
			}
		case <-deadline:
			s.stop()
			return nil, wire.NoResponse(wire.CodeFailed, "ScreenCast stream")
		}
	}
	s.enableClipboard()
	return s, nil
}

// enableClipboard turns on clipboard integration and starts answering paste
// requests from apps on the Device with what the operator last copied over.
func (s *Session) enableClipboard() {
	s.conn.Object(mutterRD, s.rdPath).Call(mutterRD+".Session.EnableClipboard", 0, map[string]dbus.Variant{})
	s.clipDone = make(chan struct{})
	s.clipCh = make(chan *dbus.Signal, 16)
	s.conn.Signal(s.clipCh)
	s.conn.AddMatchSignal(
		dbus.WithMatchInterface(mutterRD+".Session"),
		dbus.WithMatchMember("SelectionTransfer"),
		dbus.WithMatchObjectPath(s.rdPath),
	)
	go s.serveClipboard()
}

func (s *Session) serveClipboard() {
	for {
		select {
		case <-s.clipDone:
			return
		case sig := <-s.clipCh:
			if sig == nil || sig.Path != s.rdPath || sig.Name != mutterRD+".Session.SelectionTransfer" {
				continue
			}
			if len(sig.Body) < 2 {
				continue
			}
			mime, _ := sig.Body[0].(string)
			serial, _ := sig.Body[1].(uint32)
			s.answerTransfer(mime, serial)
		}
	}
}

// answerTransfer hands our held text to a paste on the Device, over the fd the
// compositor gives back for this request.
func (s *Session) answerTransfer(mime string, serial uint32) {
	s.clipMu.Lock()
	text := s.clipText
	s.clipMu.Unlock()
	if !isTextMime(mime) || text == "" {
		s.conn.Object(mutterRD, s.rdPath).Call(mutterRD+".Session.SelectionWriteDone", 0, serial, false)
		return
	}
	var fd dbus.UnixFD
	if err := s.conn.Object(mutterRD, s.rdPath).Call(mutterRD+".Session.SelectionWrite", 0, serial).Store(&fd); err != nil {
		return
	}
	f := os.NewFile(uintptr(fd), "clipboard")
	_, werr := f.WriteString(text)
	f.Close()
	s.conn.Object(mutterRD, s.rdPath).Call(mutterRD+".Session.SelectionWriteDone", 0, serial, werr == nil)
}

// SetSelection puts text on the Device's clipboard: we become the selection
// owner offering it, and hand it over when something there pastes.
func (s *Session) SetSelection(text string) error {
	s.clipMu.Lock()
	s.clipText = text
	s.clipMu.Unlock()
	opts := map[string]dbus.Variant{
		"mime-types": dbus.MakeVariant([]string{"text/plain;charset=utf-8", "text/plain", "UTF8_STRING", "STRING"}),
	}
	return s.conn.Object(mutterRD, s.rdPath).Call(mutterRD+".Session.SetSelection", 0, opts).Err
}

// ReadSelection is whatever text is on the Device's clipboard now, or empty if
// nothing there offers text.
func (s *Session) ReadSelection() (string, error) {
	for _, mime := range []string{"text/plain;charset=utf-8", "text/plain", "UTF8_STRING"} {
		var fd dbus.UnixFD
		if err := s.conn.Object(mutterRD, s.rdPath).Call(mutterRD+".Session.SelectionRead", 0, mime).Store(&fd); err != nil {
			// Mutter will not have a session read the selection it owns. Ours is
			// the last text set over this session, and it stays the clipboard until
			// an app on the Device copies something and takes it.
			if strings.Contains(err.Error(), "own selection") {
				s.clipMu.Lock()
				defer s.clipMu.Unlock()
				return s.clipText, nil
			}
			continue
		}
		f := os.NewFile(uintptr(fd), "clipboard")
		b, err := io.ReadAll(f)
		f.Close()
		if err == nil {
			return string(b), nil
		}
	}
	return "", nil
}

func isTextMime(mime string) bool {
	return strings.HasPrefix(mime, "text/") || mime == "UTF8_STRING" || mime == "STRING"
}

func (s *Session) stop() {
	if s.conn == nil {
		return
	}
	if s.clipDone != nil {
		close(s.clipDone)
		s.clipDone = nil
	}
	if s.clipCh != nil {
		s.conn.RemoveSignal(s.clipCh)
		s.clipCh = nil
	}
	if s.scPath != "" {
		s.conn.Object(mutterSC, s.scPath).Call(mutterSC+".Session.Stop", 0)
	}
	if s.rdPath != "" {
		s.conn.Object(mutterRD, s.rdPath).Call(mutterRD+".Session.Stop", 0)
	}
}

// primaryConnector is the name of the first monitor to record, read from the
// display configuration. Empty falls back to the compositor's own choice.
func primaryConnector(conn *dbus.Conn) string {
	call := conn.Object(mutterDC, "/org/gnome/Mutter/DisplayConfig").Call(mutterDC+".GetCurrentState", 0)
	if call.Err != nil || len(call.Body) < 2 {
		return ""
	}
	monitors, ok := call.Body[1].([][]interface{})
	if !ok {
		return ""
	}
	for _, m := range monitors {
		if len(m) < 1 {
			continue
		}
		spec, ok := m[0].([]interface{})
		if !ok || len(spec) < 1 {
			continue
		}
		if c, ok := spec[0].(string); ok && c != "" {
			return c
		}
	}
	return ""
}

// SetSize records the recorded stream's pixel size, which the pointer's absolute
// coordinates are given in.
func (s *Session) SetSize(w, h int) {
	s.mu.Lock()
	s.width, s.height = w, h
	s.mu.Unlock()
}

func (s *Session) size() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.width, s.height
}

// ---- input, over RemoteDesktop ----

// Evdev button codes, which is what NotifyPointerButton speaks.
const (
	BtnLeft   = 0x110
	BtnRight  = 0x111
	BtnMiddle = 0x112
)

func (s *Session) PointerMotion(fx, fy float64) {
	w, h := s.size()
	if w == 0 || h == 0 {
		return
	}
	// The stream argument is a string, not an object path: passing a dbus
	// ObjectPath here marshals as type 'o' and Mutter maps the coordinates against
	// the wrong space, which lands every click at an offset.
	s.conn.Object(mutterRD, s.rdPath).Call(mutterRD+".Session.NotifyPointerMotionAbsolute", 0,
		string(s.streamPath), fx*float64(w), fy*float64(h))
}

func (s *Session) PointerButton(button int32, pressed bool) {
	s.conn.Object(mutterRD, s.rdPath).Call(mutterRD+".Session.NotifyPointerButton", 0, button, pressed)
}

// Axis turns wheel notches into discrete steps. Positive steps scroll down, so a
// notch up (positive here, as the console sends it) is negated.
func (s *Session) Axis(notch int32) {
	s.conn.Object(mutterRD, s.rdPath).Call(mutterRD+".Session.NotifyPointerAxisDiscrete", 0, uint32(0), -notch)
}

func (s *Session) Keysym(ks uint32, pressed bool) {
	s.conn.Object(mutterRD, s.rdPath).Call(mutterRD+".Session.NotifyKeyboardKeysym", 0, ks, pressed)
}

// ---- keeping the screen awake ---- Held while a session is open so the screen
// does not blank or lock mid-session and drop the far end, the way the desktop
// tools keep a session alive. A locked screen still cannot be shared (Mutter
// refuses); this keeps one that is up from locking under the operator.
var (
	wlInhibitMu     sync.Mutex
	wlInhibitCookie uint32
	wlInhibited     bool
)

func InhibitIdle() {
	wlInhibitMu.Lock()
	defer wlInhibitMu.Unlock()
	if wlInhibited {
		return
	}
	conn, err := dbus.SessionBus()
	if err != nil {
		return
	}
	var cookie uint32
	if err := conn.Object("org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver").
		Call("org.freedesktop.ScreenSaver.Inhibit", 0, "ViewScale", "the screen is being shared").Store(&cookie); err != nil {
		return
	}
	wlInhibitCookie, wlInhibited = cookie, true
}

func UninhibitIdle() {
	wlInhibitMu.Lock()
	defer wlInhibitMu.Unlock()
	if !wlInhibited {
		return
	}
	if conn, err := dbus.SessionBus(); err == nil {
		conn.Object("org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver").
			Call("org.freedesktop.ScreenSaver.UnInhibit", 0, wlInhibitCookie)
	}
	wlInhibitCookie, wlInhibited = 0, false
}
