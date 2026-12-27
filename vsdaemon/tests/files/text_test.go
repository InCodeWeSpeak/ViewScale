package files_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/files"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
)

func TestTextFileTools(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "hello.txt")

	// Create creates parent directories and writes content.
	created, err := files.CreateText("agent", wire.FilesCreateAsk{Path: p, Content: "line1\nline2\nline3\nline2\n"})
	if err != nil || created["bytes"] != 24 {
		t.Fatalf("create: %v %v", created, err)
	}
	// Existing file refused without overwrite.
	if _, err := files.CreateText("agent", wire.FilesCreateAsk{Path: p, Content: "other"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate create: %v", err)
	}
	// Reserved Windows name refused.
	if _, err := files.CreateText("agent", wire.FilesCreateAsk{Path: filepath.Join(dir, "CON.txt"), Content: "x"}); err == nil {
		t.Fatal("reserved name accepted")
	}

	// Read line range returns raw lines without prefixes.
	got, err := files.ReadText(wire.FilesReadAsk{Path: p, StartLine: 2, EndLine: 3})
	if err != nil || got.StartLine != 2 || got.EndLine != 3 || got.TotalLines != 4 || !got.Truncated || got.Content != "line2\nline3\n" {
		t.Fatalf("read range: %+v %v", got, err)
	}
	// Directory refused.
	if _, err := files.ReadText(wire.FilesReadAsk{Path: dir}); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Fatalf("read dir: %v", err)
	}

	// Ambiguous update refused when all is false.
	if _, err := files.UpdateText("agent", wire.FilesUpdateAsk{Path: p, Target: "line2", Replacement: "TWO"}); err == nil || !strings.Contains(err.Error(), "matched 2 times") {
		t.Fatalf("ambiguous update: %v", err)
	}
	// Unique update succeeds.
	upd, err := files.UpdateText("agent", wire.FilesUpdateAsk{Path: p, Target: "line3\n", Replacement: "THREE\n"})
	if err != nil || upd["replacements"] != 1 {
		t.Fatalf("unique update: %v %v", upd, err)
	}
	// all: true replaces all matches, and empty replacement deletes.
	upd, err = files.UpdateText("agent", wire.FilesUpdateAsk{Path: p, Target: "line2\n", Replacement: "", All: true})
	if err != nil || upd["replacements"] != 2 {
		t.Fatalf("all update: %v %v", upd, err)
	}
	all, err := files.ReadText(wire.FilesReadAsk{Path: p})
	if err != nil || all.Content != "line1\nTHREE\n" || all.Truncated {
		t.Fatalf("after edits: %+v %v", all, err)
	}
	// Target not found refused.
	if _, err := files.UpdateText("agent", wire.FilesUpdateAsk{Path: p, Target: "missing", Replacement: "x"}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing target: %v", err)
	}

	// Binary files refused for read and edit.
	bin := filepath.Join(dir, "bin.dat")
	os.WriteFile(bin, []byte("abc\x00def"), 0o644)
	if _, err := files.ReadText(wire.FilesReadAsk{Path: bin}); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("binary read: %v", err)
	}
	if _, err := files.UpdateText("agent", wire.FilesUpdateAsk{Path: bin, Target: "abc", Replacement: "xyz"}); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("binary edit: %v", err)
	}

	// Overwrite replaces existing file.
	if _, err := files.CreateText("agent", wire.FilesCreateAsk{Path: p, Content: "fresh\n", Overwrite: true}); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	after, err := files.ReadText(wire.FilesReadAsk{Path: p})
	if err != nil || after.Content != "fresh\n" {
		t.Fatalf("after overwrite: %+v %v", after, err)
	}
}
