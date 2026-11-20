// Package store is everything this Device keeps on the computer: its folder
// and config.json (keystore.go), the key it signs with (box.go), which install
// a command acts on (instance.go), and the Policy it holds (policy.go).
package store

// ---- config.json ---- A config.json more than one part of the daemon
// writes: the Device's keys and its Policy share one file, and each part
// writes only its own fields, leaving the others' as they are.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

// ConfigFile is the file's name: the Device's in its folder, and each Jump Device's in
// its own.
const ConfigFile = "config.json"

// JumpDevicesFolder is the folder beside the Device's config.json that holds a
// folder for each Jump Device it is the Jump Server for, and each its own config.json.
const JumpDevicesFolder = "jump-devices"

// Read decodes the JSON object at path into v. Fields v does not have are
// someone else's and are left alone.
func ReadJSON(path string, v any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// Write puts v's fields into the JSON object at path and keeps every other
// field there. A field of v's left out by omitempty is removed. A file that is
// there and does not read as an object is refused rather than replaced, since
// the fields in it that are not v's would be lost. A missing file is made only
// when create is set. The object is written beside the file and moved over it,
// so a reader never sees half of it.
func WriteJSON(path string, v any, create bool) error {
	held := map[string]json.RawMessage{}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if !create {
			return err
		}
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(raw, &held); err != nil {
			return err
		}
	}
	for _, key := range keys(reflect.TypeOf(v)) {
		delete(held, key)
	}
	mine, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(mine, &fields); err != nil {
		return err
	}
	for key, value := range fields {
		held[key] = value
	}
	out, err := json.MarshalIndent(held, "", "  ")
	if err != nil {
		return err
	}
	return Replace(path, out)
}

// Replace writes b to path through a file beside it moved over it. Windows
// refuses the move while another process has the file open, so it is tried a
// few times.
func Replace(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*.part")
	if err != nil {
		return err
	}
	part := f.Name()
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(part)
		return err
	}
	for try := 0; ; try++ {
		if err = os.Rename(part, path); err == nil || try == 9 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		os.Remove(part)
	}
	return err
}

// keys is every JSON field name t's struct has, its embedded structs' too.
func keys(t reflect.Type) []string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			out = append(out, keys(f.Type)...)
			continue
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out = append(out, name)
	}
	return out
}
