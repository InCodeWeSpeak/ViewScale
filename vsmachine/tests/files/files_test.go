package files_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/files"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// A directory goes a page at a time: ListPage entries, folders first, and
// where the next page starts; the last page says none.
func TestFilesListPaged(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "zz folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range files.ListPage + 9 {
		if err := os.WriteFile(filepath.Join(dir, "f"+strconv.Itoa(100000+i)), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, first, next, err := files.List(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != files.ListPage || next != files.ListPage || !first[0].Dir || first[1].Size != 1 {
		t.Fatalf("first page: %d entries, next %d, %+v %+v", len(first), next, first[0], first[1])
	}
	_, last, next, err := files.List(dir, next)
	if err != nil {
		t.Fatal(err)
	}
	if len(last) != 10 || next != 0 || last[9].Name != "f"+strconv.Itoa(100000+files.ListPage+8) {
		t.Fatalf("last page: %d entries, next %d", len(last), next)
	}
}
