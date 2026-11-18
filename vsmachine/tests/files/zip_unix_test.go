//go:build !windows

package files_test

import (
	"os"
	"testing"
)

// unreadable takes a file's permissions away until the test ends. Root reads
// past them, so as root there is nothing to test.
func unreadable(t *testing.T, path string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o600) })
}
