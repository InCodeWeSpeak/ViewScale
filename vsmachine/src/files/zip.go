package files

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ---- a folder, whole ---- A folder leaves as one zip, made in the system's
// temp files and then sent like any other file.

// How the temporary files of a zip begin. Nothing with this name goes into a
// zip: a folder holding the temp files holds the zip being made, which would
// grow by reading itself, and another channel's.
const zipTemp = "vsmachine-zip-"

var (
	errTooLarge = wire.Exceeds("too_large", "Zip", wire.Size(fileMax))
	errZip      = wire.Failed("zip_failed", "Zip creation", "")
)

// zipStem is what a folder's zip is called, before ".zip": the folder's name,
// or for the top of a disk, which has none, the disk's.
func zipStem(folder string) string {
	if stem := strings.Trim(filepath.Base(folder), `/\`); stem != "" {
		return stem
	}
	volume := strings.TrimRight(filepath.VolumeName(folder), `:/\`)
	if stem := volume[strings.LastIndexAny(volume, `/\`)+1:]; stem != "" {
		return stem
	}
	return "root"
}

// capped is a writer that stops at fileMax, counting from n: a zip that could
// not be sent is stopped there rather than filling the disk first.
type capped struct {
	w io.Writer
	n int64
}

func (c *capped) Write(b []byte) (int, error) {
	if c.n += int64(len(b)); c.n > fileMax {
		return 0, errTooLarge
	}
	return c.w.Write(b)
}

// zipper is one zip being made.
type zipper struct {
	// The zip, and how much of it there is.
	zip  *zip.Writer
	size *capped
	// Where each file is compressed before it joins the zip. A file can fail
	// partway through its read, and archive/zip cannot take back an entry it has
	// begun, so an entry joins the zip only once the whole of its file has read.
	stage *os.File
	// Handed to reads, and replaced after one is given up on.
	buffer     []byte
	halt, done <-chan struct{}
	// How many things could not be read and are not in the zip.
	skipped int
}

// zipFolder zips a folder into a temporary file, under a folder called stem in
// the zip, and answers its path, closed, for the caller to remove, and how many
// things were skipped. On an error nothing is left behind.
func zipFolder(folder, stem string, halt, done <-chan struct{}) (path string, skipped int, err error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return "", 0, unreadDir(err)
	}
	info, err := os.Stat(folder)
	if err != nil {
		return "", 0, unreadDir(err)
	}
	temp, err := os.CreateTemp("", zipTemp+"*.zip")
	if err != nil {
		return "", 0, errZip
	}
	defer func() {
		temp.Close()
		if err != nil {
			os.Remove(temp.Name())
		}
	}()
	stage, err := os.CreateTemp("", zipTemp+"*")
	if err != nil {
		return "", 0, errZip
	}
	defer func() {
		stage.Close()
		os.Remove(stage.Name())
	}()
	size := &capped{w: temp}
	z := &zipper{zip: zip.NewWriter(size), size: size, stage: stage, buffer: make([]byte, fileChunk), halt: halt, done: done}
	if err := z.folder(stem, info); err != nil {
		return "", 0, err
	}
	if err := z.walk(folder, stem, entries); err != nil {
		return "", 0, err
	}
	if err := z.zip.Close(); err != nil {
		return "", 0, writeFailed(err)
	}
	return temp.Name(), z.skipped, nil
}

// writeFailed is why a zip could not be written, in words.
func writeFailed(err error) error {
	if errors.Is(err, errTooLarge) {
		return errTooLarge
	}
	return errZip
}

// stopped is whether the client or the channel has ended this download.
func (z *zipper) stopped() bool {
	select {
	case <-z.halt:
		return true
	case <-z.done:
		return true
	default:
		return false
	}
}

// folder is one folder's own entry, so that one with nothing in it still
// arrives.
func (z *zipper) folder(name string, info os.FileInfo) error {
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return errZip
	}
	header.Name = name + "/"
	if _, err := z.zip.CreateHeader(header); err != nil {
		return writeFailed(err)
	}
	return nil
}

// walk adds what one folder holds. Links are left out rather than followed:
// each is somewhere else, which can be above the folder or anywhere on the
// disk. Whatever cannot be read is counted and left out, and only the zip
// itself failing ends it.
func (z *zipper) walk(folder, name string, entries []os.DirEntry) error {
	for _, entry := range entries {
		if z.stopped() {
			return errCancelled
		}
		path, inside := filepath.Join(folder, entry.Name()), name+"/"+entry.Name()
		var err error
		switch {
		case strings.HasPrefix(entry.Name(), zipTemp), isLink(path, entry):
		case entry.IsDir():
			err = z.subfolder(path, inside, entry)
		case entry.Type().IsRegular():
			err = z.file(path, inside, entry)
		default:
			z.skipped++
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// isLink is a symlink, or on Windows a junction, which Go calls irregular: the
// same word as anything else it has no name for, so it is told apart by where
// it leads.
func isLink(path string, entry os.DirEntry) bool {
	if entry.Type()&os.ModeSymlink != 0 {
		return true
	}
	if entry.IsDir() || entry.Type()&os.ModeIrregular == 0 {
		return false
	}
	target, err := os.Stat(path)
	return err != nil || target.IsDir()
}

// subfolder is a folder inside the one being zipped. Part of a listing is
// kept, and counted as one skipped.
func (z *zipper) subfolder(path, name string, entry os.DirEntry) error {
	info, err := entry.Info()
	if err != nil {
		z.skipped++
		return nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		z.skipped++
		if len(entries) == 0 {
			return nil
		}
	}
	if err := z.folder(name, info); err != nil {
		return err
	}
	return z.walk(path, name, entries)
}

// file adds one file, the whole of it or none of it.
func (z *zipper) file(path, name string, entry os.DirEntry) error {
	info, err := entry.Info()
	if err != nil {
		z.skipped++
		return nil
	}
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		z.skipped++
		return nil
	}
	header.Name, header.Method = name, zip.Deflate
	file, err := os.Open(path)
	if err != nil {
		z.skipped++
		return nil
	}
	defer file.Close()

	if _, err := z.stage.Seek(0, io.SeekStart); err != nil {
		return errZip
	}
	if err := z.stage.Truncate(0); err != nil {
		return errZip
	}
	staged := zip.NewWriter(&capped{w: z.stage, n: z.size.n})
	into, err := staged.CreateHeader(header)
	if err != nil {
		return writeFailed(err)
	}
	for {
		n, err := readQuiet(file, z.buffer, z.halt, z.done)
		if n > 0 {
			if _, err := into.Write(z.buffer[:n]); err != nil {
				return writeFailed(err)
			}
		}
		if err == io.EOF {
			break
		}
		if err == errCancelled {
			return err
		}
		if err != nil {
			z.skipped++
			z.buffer = make([]byte, fileChunk)
			return nil
		}
	}
	if err := staged.Close(); err != nil {
		return writeFailed(err)
	}
	size, err := z.stage.Seek(0, io.SeekCurrent)
	if err != nil {
		return errZip
	}
	whole, err := zip.NewReader(z.stage, size)
	if err != nil {
		return errZip
	}
	if err := z.zip.Copy(whole.File[0]); err != nil {
		return writeFailed(err)
	}
	return nil
}
