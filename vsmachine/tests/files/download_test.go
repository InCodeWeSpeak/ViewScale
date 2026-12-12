package files_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/files"
)

// viewer is the far end of a channel: it hears what Transfers says, and the
// reply to its files.get, keeps the bytes that come, and asks for the whole of
// a file as soon as the reply tells it of one. The reply is kept as said under
// "files.get": its result, or its error.
type viewer struct {
	mu      sync.Mutex
	said    map[string]any
	methods []string
	body    bytes.Buffer
	done    chan struct{}
	ended   sync.Once
	drops   atomic.Int32
	// Runs on each thing said, and on the reply, ahead of asking for the bytes.
	// Answering true holds the bytes back.
	on func(method string) bool
	t  *files.Transfers
}

func newViewer() *viewer {
	v := &viewer{said: map[string]any{}, done: make(chan struct{})}
	v.t = files.NewTransfers(v, func() error { return nil }, func(string) {})
	return v
}

func (v *viewer) end() { v.ended.Do(func() { close(v.done) }) }

func (v *viewer) ID() string  { return "channel" }
func (v *viewer) Who() string { return "kevin@example.com" }
func (v *viewer) Say(method string, params any) {
	v.mu.Lock()
	v.said[method] = params
	v.methods = append(v.methods, method)
	v.mu.Unlock()
	if v.on != nil && v.on(method) {
		return
	}
	if sending, ok := params.(wire.FilesSendingParams); ok {
		v.t.Asked(sending.Size)
	}
}
func (v *viewer) SayNow(method string, params any) { v.Say(method, params) }
func (v *viewer) SayAfter(method string, params any) error {
	v.Say(method, params)
	return nil
}
func (v *viewer) TrySend(frame []byte) bool { return v.Bulk(frame) == nil }
func (v *viewer) Bulk(frame []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.body.Write(frame[1:])
	return nil
}
func (v *viewer) DropBulk(func([]byte) bool) {}
func (v *viewer) Safely(work func())         { work() }
func (v *viewer) Open() bool {
	select {
	case <-v.done:
		return false
	default:
		return true
	}
}
func (v *viewer) Done() <-chan struct{} { return v.done }
func (v *viewer) Drops() int32          { return v.drops.Load() }

// reply answers files.get once, as the Device's channel does: a second answer
// is not sent, and says so.
func (v *viewer) reply() wire.Reply {
	var answered atomic.Bool
	return func(result any, err error) bool {
		if !answered.CompareAndSwap(false, true) {
			return false
		}
		if err != nil {
			v.Say("files.get", err)
		} else {
			v.Say("files.get", result)
		}
		return true
	}
}

// get asks for path and waits for the download to end, whichever way it does.
func (v *viewer) get(t *testing.T, path string) {
	t.Helper()
	v.t.Get(wire.FilesGetParams{Name: path}, v.reply())
	for deadline := time.Now().Add(30 * time.Second); v.t.Outgoing.Load(); {
		if time.Now().After(deadline) {
			t.Fatal("the download did not end")
		}
		time.Sleep(time.Millisecond)
	}
}

func (v *viewer) failed(t *testing.T) wire.FilesFailedParams {
	t.Helper()
	v.mu.Lock()
	defer v.mu.Unlock()
	failed, ok := v.said["files.failed"].(wire.FilesFailedParams)
	if !ok {
		t.Fatalf("no files.failed in %v", v.methods)
	}
	return failed
}

// refused is why files.get was answered with an error: a download that failed
// before anything was on its way.
func (v *viewer) refused(t *testing.T) string {
	t.Helper()
	v.mu.Lock()
	defer v.mu.Unlock()
	err, ok := v.said["files.get"].(error)
	if !ok {
		t.Fatalf("files.get not refused: %v", v.methods)
	}
	return err.Error()
}

// downloaded is what came down, checked against what the reply to files.get
// said of it.
func (v *viewer) downloaded(t *testing.T) string {
	t.Helper()
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.said["files.failed"]; ok {
		t.Fatalf("the download failed: %+v", v.said["files.failed"])
	}
	if strings.Join(v.methods, " ") != "files.get files.sent" {
		t.Fatalf("said %v", v.methods)
	}
	sending, ok := v.said["files.get"].(wire.FilesSendingParams)
	if !ok {
		t.Fatalf("files.get answered %v", v.said["files.get"])
	}
	body := v.body.Bytes()
	sum := sha256.Sum256(body)
	if int64(len(body)) != sending.Size || hex.EncodeToString(sum[:]) != sending.Digest {
		t.Fatalf("%d bytes came, %d were promised, digest %s", len(body), sending.Size, sending.Digest)
	}
	return string(body)
}

// folderOf makes a folder of these files, by their names, and answers its path.
func folderOf(t *testing.T, contents map[string]string) string {
	t.Helper()
	folder := t.TempDir()
	for name, text := range contents {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

// A file comes down whole. A folder is refused: the page fetches its files one
// by one and zips them itself. A path with nothing at it is refused.
func TestFileDownload(t *testing.T) {
	folder := folderOf(t, map[string]string{"a.txt": "first"})
	v := newViewer()
	v.get(t, filepath.Join(folder, "a.txt"))
	if body := v.downloaded(t); body != "first" {
		t.Fatalf("%q", body)
	}
	dir := newViewer()
	dir.get(t, folder)
	if why := dir.refused(t); !strings.Contains(why, "regular file") {
		t.Fatalf("refused %q", why)
	}
	gone := newViewer()
	gone.get(t, filepath.Join(folder, "no such"))
	if why := gone.refused(t); why != "File not found." {
		t.Fatalf("refused %q", why)
	}
}

// A download that stops part way says why under the file's name.
func TestDownloadStopped(t *testing.T) {
	cases := []struct {
		name string
		on   func(v *viewer, method string) bool
		why  string
	}{
		{name: "cancelled", why: "Transfer is cancelled.", on: func(v *viewer, method string) bool {
			if method == "files.get" {
				v.t.Cancel()
				return true
			}
			return false
		}},
		{name: "channel ended", on: func(v *viewer, method string) bool {
			if method == "files.get" {
				v.end()
				return true
			}
			return false
		}},
		{name: "the direct path dropped", why: files.ErrDropped.Error(), on: func(v *viewer, method string) bool {
			if method == "files.get" {
				// After sending has taken its count of the drops so far.
				time.AfterFunc(100*time.Millisecond, func() {
					v.drops.Add(1)
					v.t.PathDropped()
				})
				return true
			}
			return false
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(folderOf(t, map[string]string{"a.txt": "first"}), "a.txt")
			v := newViewer()
			v.on = func(method string) bool { return c.on(v, method) }
			v.get(t, path)
			if c.why == "" {
				return
			}
			if failed := v.failed(t); failed.Reason != c.why || failed.Name != path {
				t.Fatalf("failed %+v", failed)
			}
		})
	}
}

// A cancel after a download has ended stops nothing that comes after it.
func TestCancelAfterDownload(t *testing.T) {
	path := filepath.Join(folderOf(t, map[string]string{"a.txt": "first"}), "a.txt")
	v := newViewer()
	v.get(t, path)
	v.t.Cancel()
	v.t.Cancel()
	v.mu.Lock()
	v.said, v.methods = map[string]any{}, nil
	v.body.Reset()
	v.mu.Unlock()
	v.get(t, path)
	v.downloaded(t)
}
