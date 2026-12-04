package jumpdevice_test

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/jumpdevice"
)

// keyPage records every key event it sees, with whether a Shift key was
// pressed and not yet let go, as a KVM console in a page tracks it, and what
// its box holds.
const keyPage = `<!doctype html><input id="box" autofocus><script>
const log=[];let shift=false;
addEventListener('keydown',e=>{if(e.key==='Shift'){shift=true;return}
  log.push({code:e.code,key:e.key,keyCode:e.keyCode,shiftHeld:shift,shiftKey:e.shiftKey})},true);
addEventListener('keyup',e=>{if(e.key==='Shift')shift=false},true);
const box=document.getElementById('box');box.focus();
setInterval(()=>fetch('/log',{method:'POST',body:JSON.stringify({log:log.splice(0),value:box.value})}),100);
</script>`

type keySeen struct {
	Code      string `json:"code"`
	Key       string `json:"key"`
	KeyCode   int    `json:"keyCode"`
	ShiftHeld bool   `json:"shiftHeld"`
	ShiftKey  bool   `json:"shiftKey"`
}

// Every character a US keyboard types reaches a page in a real browser as
// its own key, with a Shift key pressed around it where it needs one: what a
// KVM console sends on. Skipped where no browser is installed.
func TestWebPageGetsEveryKey(t *testing.T) {
	var (
		mu     sync.Mutex
		seen   []keySeen
		value  string
		loaded bool
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, keyPage) })
	mux.HandleFunc("/log", func(w http.ResponseWriter, r *http.Request) {
		var got struct {
			Log   []keySeen `json:"log"`
			Value string    `json:"value"`
		}
		json.NewDecoder(r.Body).Decode(&got)
		mu.Lock()
		seen, value, loaded = append(seen, got.Log...), got.Value, true
		mu.Unlock()
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go http.Serve(listener, mux)
	defer listener.Close()

	s, err := jumpdevice.Open(jumpdevice.Target{Protocol: "http", Address: "127.0.0.1",
		Port: listener.Addr().(*net.TCPAddr).Port, Cols: 800, Rows: 600, Browser: t.TempDir()},
		func([]byte) {}, func(error) {})
	if err != nil {
		t.Skipf("no browser: %v", err)
	}
	defer s.Close()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			mu.Lock()
			done := ok()
			mu.Unlock()
			if done {
				return
			}
		}
		t.Fatalf("never %s: typed %q, box %q, %d keys", what, all, value, len(seen))
	}
	// The page has loaded once it reports.
	waitFor("loaded", func() bool { return loaded })

	pointer := s.(interface{ Pointer() input.Injector }).Pointer().(input.Pointer)
	pointer.Type(all)
	waitFor("typed it all", func() bool { return value == all })

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != len(all) {
		t.Fatalf("%d keys for %d characters", len(seen), len(all))
	}
	for i, r := range all {
		code, vk, shift := jumpdevice.PageChar(r)
		got := seen[i]
		if got.Key != string(r) || got.Code != code || got.KeyCode != vk || got.ShiftHeld != shift || got.ShiftKey != shift {
			t.Errorf("%q: got %+v, want code %s keyCode %d shift %v", r, got, code, vk, shift)
		}
	}
}

// all is every printable ASCII character but space.
var all = func() string {
	var b strings.Builder
	for r := rune(33); r < 127; r++ {
		b.WriteRune(r)
	}
	return b.String()
}()
