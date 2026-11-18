//go:build windows

package files_test

import (
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"
)

// unreadable locks a file against every other handle until the test ends: it
// opens, and its first read fails.
func unreadable(t *testing.T, path string) {
	t.Helper()
	lockFrom(t, path, 0)
}

// lockFrom locks a file from this far in, so that another handle reads what
// comes before it and fails at it.
func lockFrom(t *testing.T, path string, offset uint32) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	const lockExclusive, lockNoWait = 2, 1
	locked := syscall.Overlapped{Offset: offset}
	ok, _, err := syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx").Call(
		file.Fd(), lockExclusive|lockNoWait, 0, 1<<30, 0, uintptr(unsafe.Pointer(&locked)))
	if ok == 0 {
		t.Fatal(err)
	}
}

// A junction is left out and not counted, as a symlink is.
func TestFolderJunctionNotFollowed(t *testing.T) {
	temp := ownTemp(t)
	outside := folderOf(t, "outside", map[string]string{"secret.txt": "not this"})
	folder := folderOf(t, "reports", map[string]string{"a.txt": "first"})
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(folder, "junction"), outside).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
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

// A file that stops reading partway leaves nothing of itself in the zip: the
// bytes before the fault are not a file anybody asked for.
func TestFolderFileFailsPartway(t *testing.T) {
	temp := ownTemp(t)
	folder := folderOf(t, "reports", map[string]string{"a.txt": "first", "z.txt": "last"})
	path := filepath.Join(folder, "m.bin")
	body := make([]byte, 512<<10)
	rand.Read(body)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	lockFrom(t, path, 256<<10)
	v := newViewer()
	v.get(t, folder)
	entries, sending := v.zipped(t)
	if _, there := entries["reports/m.bin"]; there || len(entries) != 3 {
		t.Fatalf("entries %v", entries)
	}
	if entries["reports/a.txt"] != "first" || entries["reports/z.txt"] != "last" {
		t.Fatalf("entries %v", entries)
	}
	if sending.Skipped != 1 {
		t.Fatalf("%d skipped", sending.Skipped)
	}
	noTemp(t, temp)
}
