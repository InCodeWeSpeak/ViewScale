package jumpdevice_test

import (
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/jumpdevice"
)

// A page opens at its path, goes where the address bar sends it, a path on
// its own host included, and back and forward in its history, in a real
// browser. Skipped where no browser is installed.
func TestWebPageGoes(t *testing.T) {
	var (
		mu    sync.Mutex
		asked []string
	)
	mux := http.NewServeMux()
	// Each page says where it is as it shows, from the server or from the
	// browser's cache, as back and forward may be.
	mux.HandleFunc("/seen", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.RawQuery)
		mu.Unlock()
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `<!doctype html><script>addEventListener('pageshow',()=>fetch('/seen?'+location.pathname+location.search,{cache:'no-store'}))</script>`)
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go http.Serve(listener, mux)
	defer listener.Close()

	s, err := jumpdevice.Open(jumpdevice.Target{Protocol: "http", Address: "127.0.0.1", Path: "/x",
		Port: listener.Addr().(*net.TCPAddr).Port, Cols: 800, Rows: 600, Browser: t.TempDir()},
		func([]byte) {}, func(error) {})
	if err != nil {
		t.Skipf("no browser: %v", err)
	}
	defer s.Close()
	page := s.(interface{ Go(string) error })
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(asked) == 0 {
			return ""
		}
		return asked[len(asked)-1]
	}
	waitFor := func(want string) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if last() == want {
				return
			}
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("never asked for %s: asked %v", want, asked)
	}
	waitFor("/x")
	if err := page.Go("/x/abc?y=1"); err != nil {
		t.Fatal(err)
	}
	waitFor("/x/abc?y=1")
	if err := page.Go("http://" + listener.Addr().String() + "/two"); err != nil {
		t.Fatal(err)
	}
	waitFor("/two")
	if err := page.Go("back"); err != nil {
		t.Fatal(err)
	}
	waitFor("/x/abc?y=1")
	if err := page.Go("forward"); err != nil {
		t.Fatal(err)
	}
	waitFor("/two")
	if err := page.Go("file:///etc/passwd"); err == nil {
		t.Fatal("file: was opened")
	}
}
