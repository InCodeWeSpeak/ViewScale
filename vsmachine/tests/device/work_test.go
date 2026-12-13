package device_test

import (
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/direct"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/device"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/files"
)

// saidChannel is a channel whose every message sent back is kept: a
// notification by its method, and a reply under "result" or "error".
// The bytes of a file sent back are counted.
type saidChannel struct {
	*device.Side
	mu    sync.Mutex
	said  map[string][]string
	filed int
}

func newSaidChannel(d *device.Daemon, id string, audience wire.Audience) *saidChannel {
	s := &saidChannel{said: map[string][]string{}}
	allow := lanes.NewAllowance()
	s.Side = fitted(d, &device.Channel{ChannelID: id, OpenedAs: audience, Allow: allow})
	s.Lanes = lanes.NewLanes(nil, func(plain []byte, _ bool) error {
		if len(plain) > 0 && plain[0] == wire.FrameMessage {
			var m struct {
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			json.Unmarshal(plain[1:], &m)
			key, what := m.Method, m.Params
			switch {
			case m.Error != nil:
				key, what = "error", m.Error
			case m.Result != nil:
				key, what = "result", m.Result
			}
			s.mu.Lock()
			s.said[key] = append(s.said[key], string(what))
			s.mu.Unlock()
		} else if len(plain) > 0 && plain[0] == wire.FrameFile {
			s.mu.Lock()
			s.filed += len(plain) - 1
			s.mu.Unlock()
		}
		return nil
	}, func() *direct.Direct { return nil }, allow)
	return s
}

// fileBytes is how many bytes of a file have been sent back.
func (s *saidChannel) fileBytes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.filed
}

func (s *saidChannel) heard(method string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.said[method]...)
}

// answered is err as a reply carries it.
func answered(t *testing.T, err error) string {
	t.Helper()
	body, e := wire.Answer(json.RawMessage(`1`), nil, err)
	if e != nil {
		t.Fatal(e)
	}
	return string(body)
}

// A flood of folder listings is answered one at a time by the channel's
// worker, every one of them, rather than each in a goroutine of its own.
func TestFilesListFloodOneAtATime(t *testing.T) {
	d, _ := askingDaemon(false, wire.PolicyForDevice{PersonFiles: wire.LevelAllow})
	dir := t.TempDir()
	for i := range 200 {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := newSaidChannel(d, "c", wire.AudiencePerson)
	defer c.Lanes.Close()
	d.AddChannel(c.Channel)
	startWorker(t, d, c.Channel)
	before := runtime.NumGoroutine()
	const flood = 300
	for i := range flood {
		frame, err := wire.CallMessage(wire.AudiencePerson, int64(i+1), "files.list", wire.FilesListParams{Path: dir})
		if err != nil {
			t.Fatal(err)
		}
		d.Heard(c.Channel, frame)
	}
	peak := 0
	for deadline := time.Now().Add(20 * time.Second); len(c.heard("result")) < flood; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d listings answered", len(c.heard("result")), flood)
		}
		peak = max(peak, runtime.NumGoroutine())
	}
	if peak-before > 10 {
		t.Fatalf("%d goroutines more while the listings were answered", peak-before)
	}
	if failed := c.heard("error"); len(failed) > 0 {
		t.Fatalf("refused %q", failed)
	}
}

// A download that has sent all it was asked for, and waits to be asked for
// more, fails when the direct path under its channel drops: what it sent
// went ahead of the drop and may not have arrived.
func TestDownloadFailsWhenTheDirectPathDrops(t *testing.T) {
	d, _ := askingDaemon(false, wire.PolicyForDevice{PersonFiles: wire.LevelAllow})
	name := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(name, make([]byte, 4<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	c := newSaidChannel(d, "c", wire.AudiencePerson)
	defer c.Lanes.Close()
	d.AddChannel(c.Channel)
	startWorker(t, d, c.Channel)
	c.Files.Get(wire.FilesGetParams{Name: name}, d.Replying(c.Channel, wire.ChannelMessage{ID: json.RawMessage(`1`)}))
	waitFor(t, "files.get answered", func() bool { return len(c.heard("result")) == 1 })
	c.Files.Asked(1 << 20)
	waitFor(t, "the first 1 MiB", func() bool { return c.fileBytes() == 1<<20 })
	if failed := c.heard("files.failed"); len(failed) > 0 {
		t.Fatalf("files.failed %q before the drop", failed)
	}
	d.DirectDropped(c.Channel)
	waitFor(t, "files.failed", func() bool { return len(c.heard("files.failed")) == 1 })
	if failed := c.heard("files.failed")[0]; !strings.Contains(failed, files.ErrDropped.Error()) {
		t.Fatalf("files.failed %s", failed)
	}
	waitFor(t, "the download to end", func() bool { return !c.Files.Outgoing.Load() })
}

// files.cancel, heard on the channel, stops a download where it stands.
func TestDownloadCancelled(t *testing.T) {
	d, _ := askingDaemon(false, wire.PolicyForDevice{PersonFiles: wire.LevelAllow})
	name := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(name, make([]byte, 4<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	c := newSaidChannel(d, "c", wire.AudiencePerson)
	defer c.Lanes.Close()
	d.AddChannel(c.Channel)
	startWorker(t, d, c.Channel)
	c.Files.Get(wire.FilesGetParams{Name: name}, d.Replying(c.Channel, wire.ChannelMessage{ID: json.RawMessage(`1`)}))
	waitFor(t, "files.get answered", func() bool { return len(c.heard("result")) == 1 })
	frame, err := wire.Message(wire.AudiencePerson, "files.cancel", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	d.Heard(c.Channel, frame)
	waitFor(t, "files.failed", func() bool { return len(c.heard("files.failed")) == 1 })
	if failed := c.heard("files.failed")[0]; !strings.Contains(failed, "Transfer is cancelled.") {
		t.Fatalf("files.failed %s", failed)
	}
	waitFor(t, "the download to end", func() bool { return !c.Files.Outgoing.Load() })
}

// waitFor waits up to five seconds for done.
func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s", what)
		}
	}
}

// An agent types into the Terminal everybody on this Device shares, and reads
// it back as text, as a person reads the screen; what it typed is a line in
// the window on the computer.
func TestAgentTypesAndReads(t *testing.T) {
	d, _ := askingDaemon(false, wire.PolicyForDevice{AgentConnect: wire.LevelAllow, AgentCommands: wire.LevelAllow})
	if err := opened(t, openAside(d, opening(t, "a1", wire.AudienceAgent, "usr_maya"))); err != nil {
		t.Fatal(err)
	}
	ask := func(method string, params any) any {
		t.Helper()
		raw, _ := json.Marshal(params)
		answer, err := agentAsk(d, "a1", method, raw)
		if err != nil {
			t.Fatal(err)
		}
		return answer
	}
	ask("terminal.type", wire.SessionTypeParams{Text: "echo agent-typed", Enter: true})
	waitUntil(t, 20*time.Second, func() bool {
		var read wire.SessionReadResult
		b, _ := json.Marshal(ask("terminal.read", struct{}{}))
		json.Unmarshal(b, &read)
		return strings.Count(read.Text, "agent-typed") >= 2
	})
}
