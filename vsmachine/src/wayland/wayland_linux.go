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
// is the first thing every capture/input/clipboard path of a process's own
// session calls, so it also recovers a session environment the copy started
// too early to inherit. The seat reached from outside is never asked: its
// Wayland session is reached through the copy there (helper).
func On() bool {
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

	// mu holds the paths, which a session started again replaces, and the size.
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

// errGone is a call on a session Mutter closed and nothing has started again.
var errGone = wire.InState(wire.CodeFailed, "Mutter RemoteDesktop session", "closed")

// Acquire starts the shared session if it is not up, and hands it back with a
// reference held. A session Mutter closed -- the screen locked ends every
// remote desktop session -- is started again.
func Acquire() (*Session, error) {
	return acquire(false)
}

// AcquireCapture is Acquire for a screen capture, which needs a PipeWire node
// nobody has read yet: Mutter sends a node's frames as the screen changes, so a
// capture opened again on a node already read -- a resolution change rebuilds
// the capture while the pointer holds the session -- waits for a frame a still
// screen never sends. A session already up is started again for it, and the
// pointer and clipboard holding it go on with the new one.
func AcquireCapture() (*Session, error) {
	return acquire(true)
}

func acquire(fresh bool) (*Session, error) {
	wlMu.Lock()
	defer wlMu.Unlock()
	if wlSess == nil {
		s := &Session{}
		if err := s.start(); err != nil {
			return nil, err
		}
		wlSess = s
	} else if fresh || !wlSess.alive() {
		wlSess.stop()
		if err := wlSess.start(); err != nil {
			return nil, err
		}
	}
	wlSess.refs++
	return wlSess, nil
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

// alive is whether Mutter still has the session.
func (s *Session) alive() bool {
	rd := s.rd()
	if rd == nil {
		return false
	}
	_, err := rd.GetProperty(mutterRD + ".Session.SessionId")
	return err == nil
}

// rd is the RemoteDesktop session's object, nil while none is up.
func (s *Session) rd() dbus.BusObject {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rdPath == "" {
		return nil
	}
	return s.conn.Object(mutterRD, s.rdPath)
}

// start opens the RemoteDesktop and ScreenCast sessions and waits for the
// stream's PipeWire node.
func (s *Session) start() error {
	conn, err := dbus.SessionBus()
	if err != nil {
		return wire.Failed(wire.CodeFailed, "D-Bus session bus", err.Error())
	}
	var rdPath, scPath, streamPath dbus.ObjectPath

	// A RemoteDesktop session, and a ScreenCast session tied to it, so the two
	// share a coordinate space and one Start drives both.
	if err := conn.Object(mutterRD, "/org/gnome/Mutter/RemoteDesktop").
		Call(mutterRD+".CreateSession", 0).Store(&rdPath); err != nil {
		// GNOME Shell inhibits remote desktop sessions while the screen is
		// locked, and ends those already open: a locked Wayland screen cannot
		// be shared, and the fix is to unlock it (or keep it from locking; see
		// the daemon's idle inhibit while a session is open).
		if strings.Contains(err.Error(), "inhibited") {
			return wire.FeatureUnavailable(wire.CodeFailed, "Screen", "GNOME Wayland screen is locked")
		}
		return wire.PeerRefused(wire.CodeFailed, "Mutter RemoteDesktop", err.Error())
	}
	s.mu.Lock()
	s.conn, s.rdPath, s.scPath, s.streamPath = conn, rdPath, "", ""
	s.mu.Unlock()
	v, err := conn.Object(mutterRD, rdPath).GetProperty(mutterRD + ".Session.SessionId")
	if err != nil {
		s.stop()
		return wire.Failed(wire.CodeFailed, "RemoteDesktop Session.SessionId", err.Error())
	}
	rdID, _ := v.Value().(string)

	props := map[string]dbus.Variant{
		"remote-desktop-session-id": dbus.MakeVariant(rdID),
		"disable-animations":        dbus.MakeVariant(true),
	}
	if err := conn.Object(mutterSC, "/org/gnome/Mutter/ScreenCast").
		Call(mutterSC+".CreateSession", 0, props).Store(&scPath); err != nil {
		s.stop()
		return wire.Failed(wire.CodeFailed, "ScreenCast CreateSession", err.Error())
	}
	s.mu.Lock()
	s.scPath = scPath
	s.mu.Unlock()

	// The node id arrives as a signal on the stream, so listen before starting.
	ch := make(chan *dbus.Signal, 8)
	conn.Signal(ch)
	defer conn.RemoveSignal(ch)
	if err := conn.AddMatchSignal(
		dbus.WithMatchInterface(mutterSC+".Stream"),
		dbus.WithMatchMember("PipeWireStreamAdded"),
	); err != nil {
		s.stop()
		return wire.Failed(wire.CodeFailed, "PipeWireStreamAdded match", err.Error())
	}

	mprops := map[string]dbus.Variant{"cursor-mode": dbus.MakeVariant(uint32(1))}
	if err := conn.Object(mutterSC, scPath).
		Call(mutterSC+".Session.RecordMonitor", 0, primaryConnector(conn), mprops).Store(&streamPath); err != nil {
		s.stop()
		return wire.Failed(wire.CodeFailed, "ScreenCast Session.RecordMonitor", err.Error())
	}
	s.mu.Lock()
	s.streamPath = streamPath
	s.mu.Unlock()
	// A linked ScreenCast session is started by starting the RemoteDesktop one.
	if err := conn.Object(mutterRD, rdPath).Call(mutterRD+".Session.Start", 0).Err; err != nil {
		s.stop()
		return wire.Failed(wire.CodeFailed, "RemoteDesktop Session.Start", err.Error())
	}

	deadline := time.After(5 * time.Second)
	for {
		select {
		case sig := <-ch:
			if sig.Path != streamPath || len(sig.Body) == 0 {
				continue
			}
			if n, ok := sig.Body[0].(uint32); ok {
				s.NodeID = n
				s.enableClipboard()
				return nil
			}
		case <-deadline:
			s.stop()
			return wire.NoResponse(wire.CodeFailed, "ScreenCast stream")
		}
	}
}

// enableClipboard turns on clipboard integration and starts answering paste
// requests from apps on the Device with what the operator last copied over.
func (s *Session) enableClipboard() {
	rd := s.rd()
	rd.Call(mutterRD+".Session.EnableClipboard", 0, map[string]dbus.Variant{})
	s.clipDone = make(chan struct{})
	s.clipCh = make(chan *dbus.Signal, 16)
	s.conn.Signal(s.clipCh)
	s.conn.AddMatchSignal(
		dbus.WithMatchInterface(mutterRD+".Session"),
		dbus.WithMatchMember("SelectionTransfer"),
		dbus.WithMatchObjectPath(rd.Path()),
	)
	go s.serveClipboard(rd, s.clipCh, s.clipDone)
}

func (s *Session) serveClipboard(rd dbus.BusObject, signals chan *dbus.Signal, done chan struct{}) {
	for {
		select {
		case <-done:
			return
		case sig := <-signals:
			if sig == nil || sig.Path != rd.Path() || sig.Name != mutterRD+".Session.SelectionTransfer" {
				continue
			}
			if len(sig.Body) < 2 {
				continue
			}
			mime, _ := sig.Body[0].(string)
			serial, _ := sig.Body[1].(uint32)
			s.answerTransfer(rd, mime, serial)
		}
	}
}

// answerTransfer hands our held text to a paste on the Device, over the fd the
// compositor gives back for this request.
func (s *Session) answerTransfer(rd dbus.BusObject, mime string, serial uint32) {
	s.clipMu.Lock()
	text := s.clipText
	s.clipMu.Unlock()
	if !isTextMime(mime) || text == "" {
		rd.Call(mutterRD+".Session.SelectionWriteDone", 0, serial, false)
		return
	}
	var fd dbus.UnixFD
	if err := rd.Call(mutterRD+".Session.SelectionWrite", 0, serial).Store(&fd); err != nil {
		return
	}
	f := os.NewFile(uintptr(fd), "clipboard")
	_, werr := f.WriteString(text)
	f.Close()
	rd.Call(mutterRD+".Session.SelectionWriteDone", 0, serial, werr == nil)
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
	rd := s.rd()
	if rd == nil {
		return errGone
	}
	return rd.Call(mutterRD+".Session.SetSelection", 0, opts).Err
}

// ReadSelection is whatever text is on the Device's clipboard now, or empty if
// nothing there offers text.
func (s *Session) ReadSelection() (string, error) {
	rd := s.rd()
	if rd == nil {
		return "", errGone
	}
	for _, mime := range []string{"text/plain;charset=utf-8", "text/plain", "UTF8_STRING"} {
		var fd dbus.UnixFD
		if err := rd.Call(mutterRD+".Session.SelectionRead", 0, mime).Store(&fd); err != nil {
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

// stop ends the Mutter sessions. The Session can be started again; until it
// is, its pointer and keyboard go nowhere.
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
	s.mu.Lock()
	rdPath, scPath := s.rdPath, s.scPath
	s.rdPath, s.scPath, s.streamPath = "", "", ""
	s.mu.Unlock()
	if scPath != "" {
		s.conn.Object(mutterSC, scPath).Call(mutterSC+".Session.Stop", 0)
	}
	if rdPath != "" {
		s.conn.Object(mutterRD, rdPath).Call(mutterRD+".Session.Stop", 0)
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

// ---- input, over RemoteDesktop ----

// Evdev button codes, which is what NotifyPointerButton speaks.
const (
	BtnLeft   = 0x110
	BtnRight  = 0x111
	BtnMiddle = 0x112
)

func (s *Session) PointerMotion(fx, fy float64) {
	s.mu.Lock()
	w, h, rdPath, stream := s.width, s.height, s.rdPath, s.streamPath
	s.mu.Unlock()
	if w == 0 || h == 0 || rdPath == "" {
		return
	}
	// The stream argument is a string, not an object path: passing a dbus
	// ObjectPath here marshals as type 'o' and Mutter maps the coordinates against
	// the wrong space, which lands every click at an offset.
	s.conn.Object(mutterRD, rdPath).Call(mutterRD+".Session.NotifyPointerMotionAbsolute", 0,
		string(stream), fx*float64(w), fy*float64(h))
}

// notify sends an input call on the RemoteDesktop session, while one is up.
func (s *Session) notify(method string, args ...any) {
	if rd := s.rd(); rd != nil {
		rd.Call(mutterRD+".Session."+method, 0, args...)
	}
}

func (s *Session) PointerButton(button int32, pressed bool) {
	s.notify("NotifyPointerButton", button, pressed)
}

// Axis turns wheel notches into discrete steps. Positive steps scroll down, so a
// notch up (positive here, as the console sends it) is negated.
func (s *Session) Axis(notch int32) {
	s.notify("NotifyPointerAxisDiscrete", uint32(0), -notch)
}

func (s *Session) Keysym(ks uint32, pressed bool) {
	s.notify("NotifyKeyboardKeysym", ks, pressed)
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
