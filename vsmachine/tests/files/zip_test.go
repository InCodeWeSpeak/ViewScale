package files_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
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

// zipped is what came down, checked against what the reply to files.get said
// of it, and read as a zip: the entries by name, and what the reply said.
func (v *viewer) zipped(t *testing.T) (map[string]string, wire.FilesSendingParams) {
	t.Helper()
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.said["files.failed"]; ok {
		t.Fatalf("the download failed: %+v", v.said["files.failed"])
	}
	if !slices.Equal(v.methods, []string{"files.zipping", "files.get", "files.sent"}) {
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
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]string{}
	for _, f := range archive.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		if _, twice := entries[f.Name]; twice {
			t.Fatalf("%s is in the zip twice", f.Name)
		}
		entries[f.Name] = string(text)
	}
	return entries, sending
}

// ownTemp points the system's temp files at a folder of this test's, and
// answers it.
func ownTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(name, dir)
	}
	return dir
}

func noTemp(t *testing.T, dir string) {
	t.Helper()
	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Fatalf("%s is left in the temp files", left[0].Name())
	}
}

// folderOf makes a folder of these files, by their paths inside it, and
// answers its path.
func folderOf(t *testing.T, name string, contents map[string]string) string {
	t.Helper()
	folder := filepath.Join(t.TempDir(), name)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for inside, text := range contents {
		path := filepath.Join(folder, filepath.FromSlash(inside))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

// A folder arrives as <folder>.zip with everything in it under the folder's
// name, nested folders and an empty one included, and the temporary file goes.
func TestFolderZipped(t *testing.T) {
	temp := ownTemp(t)
	big := strings.Repeat("a folder takes more than one read. ", 8000)
	folder := folderOf(t, "reports", map[string]string{
		"a.txt":             "first",
		"empty.txt":         "",
		"big.txt":           big,
		"deep/er/still.txt": "nested",
		"deep/naïve.txt":    "not ascii",
	})
	if err := os.Mkdir(filepath.Join(folder, "nothing"), 0o700); err != nil {
		t.Fatal(err)
	}
	when := time.Date(2026, 3, 4, 5, 6, 8, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(folder, "a.txt"), when, when); err != nil {
		t.Fatal(err)
	}
	v := newViewer()
	v.get(t, folder)
	entries, sending := v.zipped(t)
	want := map[string]string{
		"reports/":                  "",
		"reports/a.txt":             "first",
		"reports/empty.txt":         "",
		"reports/big.txt":           big,
		"reports/deep/":             "",
		"reports/deep/er/":          "",
		"reports/deep/er/still.txt": "nested",
		"reports/deep/naïve.txt":    "not ascii",
		"reports/nothing/":          "",
	}
	if len(entries) != len(want) {
		t.Fatalf("%d entries, not %d", len(entries), len(want))
	}
	for name, text := range want {
		if got, ok := entries[name]; !ok || got != text {
			t.Fatalf("%s: %t, %d bytes", name, ok, len(got))
		}
	}
	if sending.Name != folder+".zip" || sending.Skipped != 0 {
		t.Fatalf("sending %+v", sending)
	}
	noTemp(t, temp)

	archive, err := zip.NewReader(bytes.NewReader(v.body.Bytes()), int64(v.body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range archive.File {
		switch f.Name {
		case "reports/a.txt":
			if !f.Modified.Equal(when) {
				t.Fatalf("a.txt says it was changed at %v", f.Modified)
			}
		case "reports/deep/naïve.txt":
			if f.NonUTF8 {
				t.Fatal("the name is not marked UTF-8")
			}
		}
	}
}

// A symlink is left out, to a file or a folder, and is not counted as skipped.
func TestFolderSymlinkNotFollowed(t *testing.T) {
	temp := ownTemp(t)
	outside := folderOf(t, "outside", map[string]string{"secret.txt": "not this"})
	folder := folderOf(t, "reports", map[string]string{"a.txt": "first"})
	for name, target := range map[string]string{"to-folder": outside, "to-file": filepath.Join(outside, "secret.txt"), "to-parent": filepath.Dir(folder)} {
		if err := os.Symlink(target, filepath.Join(folder, name)); err != nil {
			t.Skip("no symlinks here: ", err)
		}
	}
	v := newViewer()
	v.get(t, folder)
	entries, sending := v.zipped(t)
	if len(entries) != 2 || entries["reports/a.txt"] != "first" {
		t.Fatalf("entries %v", entries)
	}
	if sending.Skipped != 0 {
		t.Fatalf("%d skipped", sending.Skipped)
	}
	noTemp(t, temp)
}

// A folder chosen through a link is what was asked for: only a link met on the
// way down is left out.
func TestFolderChosenThroughLink(t *testing.T) {
	ownTemp(t)
	folder := folderOf(t, "reports", map[string]string{"a.txt": "first"})
	link := filepath.Join(t.TempDir(), "shortcut")
	if err := os.Symlink(folder, link); err != nil {
		t.Skip("no symlinks here: ", err)
	}
	v := newViewer()
	v.get(t, link)
	entries, sending := v.zipped(t)
	if entries["shortcut/a.txt"] != "first" || sending.Name != link+".zip" {
		t.Fatalf("entries %v, sending %+v", entries, sending)
	}
}

// A file that cannot be read is skipped, the rest arrive, and the viewer and
// the log both say how many.
func TestFolderUnreadableSkipped(t *testing.T) {
	temp := ownTemp(t)
	dir := t.TempDir()
	audit.Use(audit.Open(dir, nil))
	t.Cleanup(func() { audit.Use(nil) })

	folder := folderOf(t, "reports", map[string]string{"a.txt": "first", "locked.txt": "not this", "z.txt": "last"})
	unreadable(t, filepath.Join(folder, "locked.txt"))
	v := newViewer()
	v.get(t, folder)
	entries, sending := v.zipped(t)
	if len(entries) != 3 || entries["reports/a.txt"] != "first" || entries["reports/z.txt"] != "last" {
		t.Fatalf("entries %v", entries)
	}
	if sending.Skipped != 1 {
		t.Fatalf("%d skipped", sending.Skipped)
	}
	noTemp(t, temp)

	log, err := os.ReadFile(filepath.Join(dir, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "Folder downloaded: "+folder+" (") || !strings.Contains(string(log), ", 1 skipped)") {
		t.Fatalf("the log says %q", log)
	}
}

// Nothing is said of a skipped file when there is none.
func TestFolderLogLine(t *testing.T) {
	ownTemp(t)
	dir := t.TempDir()
	audit.Use(audit.Open(dir, nil))
	t.Cleanup(func() { audit.Use(nil) })
	folder := folderOf(t, "reports", map[string]string{"a.txt": "first"})
	v := newViewer()
	v.get(t, folder)
	v.zipped(t)
	log, err := os.ReadFile(filepath.Join(dir, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(log))
	if !strings.HasSuffix(line, "Folder downloaded: "+folder+" ("+audit.SizeOf(int64(v.body.Len()))+")") {
		t.Fatalf("the log says %q", line)
	}
}

// The temporary file goes however the download ends.
func TestFolderTempRemoved(t *testing.T) {
	cases := []struct {
		name string
		// What happens, and when.
		on func(v *viewer, method string) bool
		// Why it failed. Replied is that it failed once files.get had been
		// answered, so in files.failed under the zip's name; before that, the
		// failure is the reply's error.
		why     string
		replied bool
	}{
		{name: "cancelled while zipping", why: "Transfer is cancelled.", on: func(v *viewer, method string) bool {
			if method == "files.zipping" {
				v.t.Cancel()
			}
			return false
		}},
		{name: "cancelled while moving", why: "Transfer is cancelled.", replied: true, on: func(v *viewer, method string) bool {
			if method == "files.get" {
				v.t.Cancel()
				return true
			}
			return false
		}},
		{name: "channel ended while zipping", why: "Transfer is cancelled.", on: func(v *viewer, method string) bool {
			if method == "files.zipping" {
				v.end()
			}
			return false
		}},
		{name: "channel ended while moving", on: func(v *viewer, method string) bool {
			if method == "files.get" {
				v.end()
				return true
			}
			return false
		}},
		{name: "the direct path dropped", why: files.ErrDropped.Error(), replied: true, on: func(v *viewer, method string) bool {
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
			temp := ownTemp(t)
			folder := folderOf(t, "reports", map[string]string{"a.txt": "first", "b.txt": "second"})
			v := newViewer()
			v.on = func(method string) bool { return c.on(v, method) }
			v.get(t, folder)
			noTemp(t, temp)
			if c.why == "" {
				return
			}
			if !c.replied {
				if why := v.refused(t); why != c.why {
					t.Fatalf("refused %q", why)
				}
				return
			}
			if failed := v.failed(t); failed.Reason != c.why || failed.Name != folder+".zip" {
				t.Fatalf("failed %+v", failed)
			}
		})
	}
}

// A cancel after a download has ended stops nothing that comes after it.
func TestCancelAfterDownload(t *testing.T) {
	ownTemp(t)
	folder := folderOf(t, "reports", map[string]string{"a.txt": "first"})
	v := newViewer()
	v.get(t, folder)
	v.t.Cancel()
	v.t.Cancel()
	v.mu.Lock()
	v.said, v.methods = map[string]any{}, nil
	v.body.Reset()
	v.mu.Unlock()
	v.get(t, folder)
	v.zipped(t)
}

// A folder holding the system's temp files holds the zip being made: it stays
// out of itself, and of what is sent.
func TestFolderHoldingTheTempFiles(t *testing.T) {
	temp := ownTemp(t)
	if err := os.WriteFile(filepath.Join(temp, "a.txt"), []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	v := newViewer()
	v.get(t, temp)
	entries, sending := v.zipped(t)
	if len(entries) != 2 || sending.Skipped != 0 {
		t.Fatalf("entries %v, sending %+v", entries, sending)
	}
	left, err := os.ReadDir(temp)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 {
		t.Fatalf("%d in the temp files", len(left))
	}
}

// A file still goes as a file, and a path with nothing at it is refused.
func TestFileNotZipped(t *testing.T) {
	folder := folderOf(t, "reports", map[string]string{"a.txt": "first"})
	v := newViewer()
	v.get(t, filepath.Join(folder, "a.txt"))
	if v.body.String() != "first" || slices.Contains(v.methods, "files.zipping") {
		t.Fatalf("%q, said %v", v.body.String(), v.methods)
	}
	gone := newViewer()
	gone.get(t, filepath.Join(folder, "no such"))
	if why := gone.refused(t); why != "File not found." {
		t.Fatalf("refused %q", why)
	}
}
