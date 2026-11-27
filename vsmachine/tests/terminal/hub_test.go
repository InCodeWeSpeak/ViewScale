package terminal_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
)

// The Device's shell is one terminal everybody on it shares: what one viewer
// types, every viewer sees, a viewer joining late is sent what is already on
// the screen, and the shell goes on with nobody on it.
func TestOneShellShared(t *testing.T) {
	h := &terminal.Hub{}
	var mu sync.Mutex
	seen := map[string]*strings.Builder{"a": {}, "b": {}}
	sink := func(id string) func([]byte) error {
		return func(b []byte) error {
			mu.Lock()
			seen[id].Write(b)
			mu.Unlock()
			return nil
		}
	}
	saw := func(id, want string) bool {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			got := terminal.Plain(seen[id].String())
			mu.Unlock()
			if strings.Contains(got, want) {
				return true
			}
			time.Sleep(100 * time.Millisecond)
		}
		return false
	}
	if err := h.Join("a", sink("a"), func(error) {}, terminal.Shell()); err != nil {
		t.Fatal(err)
	}
	defer h.Close(nil)
	h.Write([]byte("echo shared-one\r"))
	if !saw("a", "shared-one") {
		t.Fatal("the shell did not answer")
	}
	if err := h.Join("b", sink("b"), func(error) {}, terminal.Shell()); err != nil {
		t.Fatal(err)
	}
	if !saw("b", "shared-one") {
		t.Fatal("a viewer joining late was not sent the screen")
	}
	h.Write([]byte("echo shared-two\r"))
	if !saw("a", "shared-two") || !saw("b", "shared-two") {
		t.Fatal("what one typed was not seen by both")
	}
	h.Leave("a")
	h.Leave("b")
	if !h.Live() {
		t.Fatal("the shell ended with nobody on it")
	}
	if !strings.Contains(h.Text(), "shared-two") {
		t.Fatalf("its text is %q", h.Text())
	}
}

func TestPlain(t *testing.T) {
	got := terminal.Plain("\x1b[1;32mok\x1b[0m\r\nab\bc\r\nhalf\rwhole\x1b]0;title\x07")
	if got != "ok\nac\nwhole" {
		t.Fatalf("%q", got)
	}
}

// fake is a terminal Session whose output the test writes, at a size it says.
type fake struct{ cols, rows int }

func (f *fake) Write([]byte) error     { return nil }
func (f *fake) Resize(cols, rows int)  { f.cols, f.rows = cols, rows }
func (f *fake) Close()                 {}
func (f *fake) Size() (cols, rows int) { return f.cols, f.rows }

// An agent reads the screen as it stands, as a person sees it: not what
// scrolled off it, not what was cleared, at the size the session draws at,
// and a character split across two outputs reads whole.
func TestTextIsTheScreen(t *testing.T) {
	h := &terminal.Hub{}
	session := &fake{cols: 20, rows: 3}
	var out func([]byte)
	err := h.Ensure(func(o func([]byte), _ func(error)) (terminal.Session, error) {
		out = o
		return session, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	out([]byte("banner\r\none\r\ntwo\r\nthree\r\nfour"))
	if got := h.Text(); got != "two\nthree\nfour" {
		t.Fatalf("scrolled: %q", got)
	}
	out([]byte("\x1b[H\x1b[2J"))
	if got := h.Text(); got != "" {
		t.Fatalf("cleared: %q", got)
	}
	out([]byte("caf\xc3"))
	out([]byte("\xa9 \x1b[1;32mok\x1b[0m"))
	if got := h.Text(); got != "café ok" {
		t.Fatalf("split character: %q", got)
	}
	h.Resize(8, 3)
	out([]byte("\r\n0123456789"))
	if got := h.Text(); got != "café ok\n01234567\n89" {
		t.Fatalf("resized: %q", got)
	}
	h.Close(nil)
	if got := h.Text(); got != "" {
		t.Fatalf("closed: %q", got)
	}
}
