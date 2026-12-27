package files

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
)

// Caps for agent text file tools: large enough for real source files, small
// enough that one call never blows up context or memory.
const (
	textReadLines = 500
	textReadBytes = 64 << 10
	textEditMax   = 2 << 20
	textWriteMax  = 512 << 10
)

// ReadText reads a line range (1-indexed, inclusive) of a UTF-8 text file,
// capped at textReadLines and textReadBytes. Binary files and non-regular
// files (directories, FIFOs, devices) are refused.
func ReadText(p wire.FilesReadAsk) (wire.FilesReadResult, error) {
	clean, err := safePath(p.Path)
	if err != nil {
		return wire.FilesReadResult{}, err
	}
	info, err := os.Stat(clean)
	if err != nil {
		return wire.FilesReadResult{}, textErr("File read", err)
	}
	if info.IsDir() {
		return wire.FilesReadResult{}, wire.InState(wire.CodeFailed, "Path", "a directory")
	}
	if !info.Mode().IsRegular() {
		return wire.FilesReadResult{}, wire.InState(wire.CodeFailed, "Path", "not a regular file")
	}

	start := p.StartLine
	if start < 1 {
		start = 1
	}
	end := p.EndLine
	if end < start {
		end = start + textReadLines - 1
	}
	if end-start+1 > textReadLines {
		end = start + textReadLines - 1
	}

	f, err := os.Open(clean)
	if err != nil {
		return wire.FilesReadResult{}, textErr("File read", err)
	}
	defer f.Close()

	var buf bytes.Buffer
	reader := bufio.NewReaderSize(f, 32<<10)
	lineNo := 0
	lastIncluded := 0
	truncated := false
	for {
		line, rerr := reader.ReadBytes('\n')
		if len(line) > 0 {
			lineNo++
			if lineNo >= start && lineNo <= end && !truncated {
				if bytes.IndexByte(line, 0) >= 0 {
					return wire.FilesReadResult{}, wire.InState("binary_file", "File", "binary")
				}
				if buf.Len()+len(line) > textReadBytes {
					if buf.Len() == 0 {
						buf.Write(line[:textReadBytes])
						lastIncluded = lineNo
					}
					truncated = true
				} else {
					buf.Write(line)
					lastIncluded = lineNo
				}
			} else if lineNo > end {
				truncated = true
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return wire.FilesReadResult{}, textErr("File read", rerr)
		}
	}

	if lastIncluded == 0 {
		start = 0
	}
	return wire.FilesReadResult{
		Path:       clean,
		StartLine:  start,
		EndLine:    lastIncluded,
		TotalLines: lineNo,
		Truncated:  truncated,
		Content:    buf.String(),
	}, nil
}

// UpdateText performs an exact search-and-replace on a regular text file. When
// All is false, Target must occur exactly once so ambiguous edits never
// silently change the wrong place.
func UpdateText(who string, p wire.FilesUpdateAsk) (map[string]any, error) {
	clean, err := safePath(p.Path)
	if err != nil {
		return nil, err
	}
	if p.Target == "" {
		return nil, wire.Required(wire.CodeFailed, "target")
	}
	info, err := os.Stat(clean)
	if err != nil {
		return nil, textErr("File edit", err)
	}
	if info.IsDir() {
		return nil, wire.InState(wire.CodeFailed, "Path", "a directory")
	}
	if !info.Mode().IsRegular() {
		return nil, wire.InState(wire.CodeFailed, "Path", "not a regular file")
	}
	if info.Size() > textEditMax {
		return nil, wire.Exceeds(wire.CodeFailed, "File", wire.Size(textEditMax))
	}

	raw, err := os.ReadFile(clean)
	if err != nil {
		return nil, textErr("File edit", err)
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return nil, wire.InState("binary_file", "File", "binary")
	}

	src := string(raw)
	count := strings.Count(src, p.Target)
	if count == 0 {
		return nil, wire.NotFound("target_not_found", "Target")
	}
	if count > 1 && !p.All {
		return nil, wire.Failed("target_ambiguous", "File edit", fmt.Sprintf("target matched %d times; include more surrounding lines or set all true", count))
	}

	var next string
	replaced := 1
	if p.All {
		next = strings.ReplaceAll(src, p.Target, p.Replacement)
		replaced = count
	} else {
		next = strings.Replace(src, p.Target, p.Replacement, 1)
	}
	if int64(len(next)) > textEditMax {
		return nil, wire.Exceeds(wire.CodeFailed, "File", wire.Size(textEditMax))
	}
	if err := writeTextFile(clean, []byte(next), info.Mode().Perm()); err != nil {
		return nil, textErr("File edit", err)
	}
	audit.Line(who, "File edited: "+clean+".")
	return map[string]any{"path": clean, "replacements": replaced}, nil
}

// CreateText writes a UTF-8 text file, creating parent directories as needed.
// Existing files are refused unless Overwrite is true.
func CreateText(who string, p wire.FilesCreateAsk) (map[string]any, error) {
	clean, err := safePath(p.Path)
	if err != nil {
		return nil, err
	}
	if _, err := safeName(filepath.Base(clean)); err != nil {
		return nil, err
	}
	if len(p.Content) > textWriteMax {
		return nil, wire.Exceeds(wire.CodeFailed, "content", wire.Size(textWriteMax))
	}
	if strings.IndexByte(p.Content, 0) >= 0 {
		return nil, wire.InState("binary_file", "content", "binary")
	}

	perm := os.FileMode(0o644)
	if info, err := os.Stat(clean); err == nil {
		if info.IsDir() {
			return nil, wire.InState(wire.CodeFailed, "Path", "a directory")
		}
		if !p.Overwrite {
			return nil, wire.InState("file_exists", "File", "already exists; set overwrite true to replace it")
		}
		perm = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, textErr("File write", err)
	}

	if err := os.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
		return nil, textErr("File write", err)
	}
	if err := writeTextFile(clean, []byte(p.Content), perm); err != nil {
		return nil, textErr("File write", err)
	}
	audit.Line(who, "File written: "+clean+".")
	return map[string]any{"path": clean, "bytes": len(p.Content)}, nil
}

func writeTextFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".vs-edit-*")
	if err != nil {
		return os.WriteFile(path, data, perm)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		// On Windows, renaming over an existing file fails on some filesystems
		// or locked targets; fall back to writing directly.
		if werr := os.WriteFile(path, data, perm); werr != nil {
			return err
		}
		return nil
	}
	cleanup = false
	return nil
}

func textErr(op string, err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return wire.NotFound(wire.CodeFailed, "File")
	}
	if errors.Is(err, os.ErrPermission) {
		return wire.Failed(wire.CodeFailed, op, "permission denied")
	}
	return wire.Failed(wire.CodeFailed, op, err.Error())
}
