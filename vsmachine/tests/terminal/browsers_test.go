package terminal_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/jumpdevice"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// As vsmachine stops, each Web Jump Device's browser ends and its profile is
// deleted, so no sign-in is left on disk while it is not running. Skipped
// where no browser is installed.
func TestBrowsersEndAsItStops(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer site.Close()
	port := site.Listener.Addr().(*net.TCPAddr).Port
	// The Device's folder is passed through by the browser, run as nobody
	// under root, as an installed Device's is.
	dir := t.TempDir()
	os.Chmod(dir, 0o711)
	os.Chmod(filepath.Dir(dir), 0o711)
	list := jumpdevice.NewList(dir, func() bool { return false }, func(wire.JumpDevicesStateParams) {})
	term := terminal.New(list, chat.New())
	jumpDevice := &wire.JumpDevice{ID: "mch_web", Name: "KVM", Protocol: "http", Address: "127.0.0.1", Port: port, Policy: screenControl}
	line := term.Line(client{done: make(chan struct{})}, jumpDevice, wire.AudiencePerson, true)
	h, _, err := line.Desktop()
	if err != nil {
		t.Skipf("no browser: %v", err)
	}
	profile := list.Browser("mch_web")
	if _, err := os.Stat(profile); err != nil {
		t.Fatalf("no profile while open: %v", err)
	}
	term.EndBrowsers()
	if h.Live() {
		t.Fatal("browser still open")
	}
	// A dying browser may still write as it goes; what is left is gone soon
	// after, and in any case as vsmachine starts.
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if _, err := os.Stat(profile); os.IsNotExist(err) {
			return
		}
		if time.Now().After(end) {
			t.Fatal("profile kept")
		}
	}
}
