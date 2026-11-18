package files

import (
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
)

// ---- file transfer ---- The whole filesystem, both ways: browse it, take a
// file or a folder off it, put a file on it.

const (
	// Chunks are sealed, framed and then have to cross a WebSocket, which
	// Cloudflare caps at a mebibyte. 64 KiB leaves the overhead irrelevant.
	fileChunk = 64 << 10
	// Both ways, and low enough that a mistake is not an outage.
	fileMax = int64(2) << 30
	// A name written into a directory is one segment.
	fileNameMax = 255
	// How often the receiver of an upload says how much has landed, so the
	// sender can keep its pace.
	fileTell = 256 << 10
	// How long a download waits for the client to ask for more before it gives
	// up as stalled.
	fileStall = 60 * time.Second
	// How long one read of a file about to be sent may produce nothing. A file
	// that never ends -- /proc/kmsg, which waits for the kernel to say something
	// -- would otherwise hold the channel's one download until the channel closed.
	fileQuiet = 10 * time.Second
)

// Why a file on its way fails when the direct path under it drops.
var (
	ErrDropped    = wire.Failed("dropped", "Transfer", "direct path dropped")
	errStalled    = wire.Failed("stalled", "Transfer", "stalled")
	errStopped    = wire.Failed("stopped_reading", "File read", "stopped partway")
	errNotOpened  = wire.Failed("not_read", "File read", "")
)

// errFileTooLarge is a file past fileMax, which is not sent.
var errFileTooLarge = wire.Exceeds(wire.CodeFailed, "File", wire.Size(fileMax))

// A read that produced nothing for fileQuiet, and a download stopped by the
// client or by its channel ending.
var (
	errQuiet     = wire.Failed("file_unreadable", "File read", fmt.Sprintf("no data in %d seconds", int(fileQuiet.Seconds())))
	errCancelled = wire.InState("cancelled", "Transfer", "cancelled")
)

// safePath is a place on this computer: absolute and cleaned. The Device's own
// data folder is not set apart: whoever may use Files here reaches it by a
// command or the screen as well, so refusing it here protected nothing.
func safePath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", wire.Required(wire.CodeFailed, "path")
	}
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		return "", wire.MustBe(wire.CodeFailed, "path", "absolute")
	}
	return clean, nil
}

// errReservedName is a Windows device name, which no file may have.
var errReservedName = wire.MustBe(wire.CodeFailed, "name", "not a reserved device name (CON, PRN, AUX, NUL, COM1-9, LPT1-9)")

// safeName is for a name being written into a directory somebody chose, so that
// "where does this land" has exactly one answer.
func safeName(name string) (string, error) {
	if name == "" || len(name) > fileNameMax {
		return "", wire.MustBe(wire.CodeFailed, "name", fmt.Sprintf("between 1 and %d bytes", fileNameMax))
	}
	if strings.ContainsAny(name, `/\:`) {
		return "", wire.MustBe(wire.CodeFailed, "name", `a file name without /, \\ or :`)
	}
	if name == "." || name == ".." || strings.HasPrefix(name, ".") && len(name) == 1 {
		return "", wire.MustBe(wire.CodeFailed, "name", "a file name, not . or ..")
	}
	// A trailing dot or space is dropped by Windows when the file is created, so
	// "a.txt." and "a.txt" would be the same file under two names.
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return "", wire.MustBe(wire.CodeFailed, "name", "a name not ending in a dot or a space")
	}
	for _, r := range name {
		// The set Windows refuses, plus control characters, which no name anybody
		// typed has in it.
		if r < 0x20 || strings.ContainsRune(`<>:"|?*`, r) {
			return "", wire.MustBe(wire.CodeFailed, "name", `free of control characters and <>:"|?*`)
		}
	}
	// The device names, with or without an extension: CON, PRN, AUX, NUL, COM1-9,
	// LPT1-9.
	stem := strings.ToUpper(name)
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	switch stem {
	case "CON", "PRN", "AUX", "NUL":
		return "", errReservedName
	}
	if len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) &&
		stem[3] >= '1' && stem[3] <= '9' {
		return "", errReservedName
	}
	return name, nil
}

// A listing goes a page at a time, so no answer comes near the 8 MiB a
// message may be: at most ListPage entries, and at most listNames bytes of
// their names, which JSON can make six times longer.
const (
	ListPage  = 5000
	listNames = 512 << 10
)

// List is one page of a directory: its entries from the from'th on, in
// order, and where the next page starts, zero after the last.
func List(path string, from int) (string, []wire.FileEntry, int, error) {
	if strings.TrimSpace(path) == "" {
		return "", roots(), 0, nil
	}
	clean, err := safePath(path)
	if err != nil {
		return "", nil, 0, err
	}
	entries, err := os.ReadDir(clean)
	if err != nil {
		return clean, nil, 0, unreadDir(err)
	}
	rows := make([]wire.FileEntry, len(entries))
	for i, e := range entries {
		rows[i] = wire.FileEntry{Name: e.Name(), Dir: e.IsDir()}
		// A link to a directory should open like one: a symlink, or on Windows
		// a junction ("Documents and Settings"), which Go calls irregular.
		if !rows[i].Dir && e.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			if target, err := os.Stat(filepath.Join(clean, e.Name())); err == nil {
				rows[i].Dir = target.IsDir()
			}
		}
	}
	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := rows[order[i]], rows[order[j]]
		if a.Dir != b.Dir {
			return a.Dir
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	// Only the page's entries are looked at for their size and time.
	from = max(0, min(from, len(order)))
	out, names := []wire.FileEntry{}, 0
	next := from
	for ; next < len(order) && len(out) < ListPage; next++ {
		row := rows[order[next]]
		if names += len(row.Name); names > listNames && len(out) > 0 {
			break
		}
		if info, err := entries[order[next]].Info(); err == nil {
			row.Size, row.At = info.Size(), info.ModTime().Unix()
		}
		out = append(out, row)
	}
	if next == len(order) {
		next = 0
	}
	return clean, out, next, nil
}

// unreadDir is why a directory could not be read, in words.
func unreadDir(err error) error {
	if os.IsNotExist(err) {
		return wire.NotFound("not_found", "Directory")
	}
	if os.IsPermission(err) {
		return wire.PeerRefused("directory_refused", "File system", "directory access denied")
	}
	return wire.Failed(wire.CodeFailed, "Directory read", "")
}

// openForSend is a file on its way to a console, named by its whole path.
func openForSend(path string) (*os.File, int64, error) {
	clean, err := safePath(path)
	if err != nil {
		return nil, 0, err
	}
	info, err := os.Stat(clean)
	if err != nil {
		return nil, 0, wire.NotFound(wire.CodeFailed, "File")
	}
	if !info.Mode().IsRegular() {
		return nil, 0, wire.MustBe(wire.CodeFailed, "path", "a regular file")
	}
	if info.Size() > fileMax {
		return nil, 0, errFileTooLarge
	}
	file, err := os.Open(clean)
	if err != nil {
		if os.IsPermission(err) {
			return nil, 0, wire.PeerRefused("file_refused", "File system", "file access denied")
		}
		return nil, 0, wire.Failed(wire.CodeFailed, "File open", "")
	}
	return file, info.Size(), nil
}

// incoming is a file being written into a directory somebody chose.
type incoming struct {
	path   string
	temp   *os.File
	sum    []byte
	digest string
	got    int64
	size   int64
	// How much the sender was last told had landed.
	told int64
}

func newIncoming(into, name string, size int64, digest string) (*incoming, error) {
	folder, err := safePath(into)
	if err != nil {
		return nil, err
	}
	clean, err := safeName(name)
	if err != nil {
		return nil, err
	}
	if size < 0 || size > fileMax {
		return nil, wire.Exceeds(wire.CodeFailed, "size", wire.Size(fileMax))
	}
	info, err := os.Stat(folder)
	if err != nil {
		return nil, wire.NotFound(wire.CodeFailed, "Directory")
	}
	if !info.IsDir() {
		return nil, wire.MustBe(wire.CodeFailed, "into", "a directory")
	}
	temp, err := os.CreateTemp(folder, ".part-*")
	if err != nil {
		if os.IsPermission(err) {
			return nil, wire.PeerRefused(wire.CodeFailed, "File system", "directory write access denied")
		}
		return nil, wire.Failed(wire.CodeFailed, "File create", "")
	}
	return &incoming{
		path: filepath.Join(folder, clean), temp: temp,
		digest: strings.ToLower(digest), size: size,
	}, nil
}

func (in *incoming) write(chunk []byte) error {
	if in.got+int64(len(chunk)) > in.size {
		return wire.Exceeds(wire.CodeFailed, "Upload", "size")
	}
	if _, err := in.temp.Write(chunk); err != nil {
		return wire.Failed(wire.CodeFailed, "File write", "")
	}
	in.got += int64(len(chunk))
	return nil
}

// finish checks what arrived against what was promised and puts it in place.
func (in *incoming) finish(sum []byte) (string, error) {
	defer os.Remove(in.temp.Name())
	if err := in.temp.Close(); err != nil {
		return "", wire.Failed(wire.CodeFailed, "File close", "")
	}
	if in.got != in.size {
		return "", wire.Failed(wire.CodeFailed, "Upload", "incomplete")
	}
	if in.digest != "" && !strings.EqualFold(in.digest, hex.EncodeToString(sum)) {
		return "", wire.Failed(wire.CodeFailed, "Upload", "digest mismatch")
	}
	// A name already there is given a number rather than overwritten.
	final := free(in.path)
	if err := os.Rename(in.temp.Name(), final); err != nil {
		return "", wire.Failed(wire.CodeFailed, "File rename", "")
	}
	// Not 0600.
	in.path = final
	return filepath.Base(final), nil
}

func (in *incoming) abandon() {
	in.temp.Close()
	os.Remove(in.temp.Name())
}

// free is path, or path with a number before its extension, for the first name
// nothing is using.
func free(path string) string {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return path
	}
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	for n := 2; n < 1000; n++ {
		try := stem + " (" + itoa(n) + ")" + ext
		if _, err := os.Stat(try); os.IsNotExist(err) {
			return try
		}
	}
	return stem + " (" + itoa(int(time.Now().Unix())) + ")" + ext
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// sha256Of is the running digest a transfer is checked against at the end.
func newDigest() *digestWriter { return &digestWriter{h: sha256.New()} }

type digestWriter struct{ h io.Writer }

func (d *digestWriter) add(b []byte) { d.h.Write(b) }
func (d *digestWriter) sum() []byte {
	type summer interface{ Sum([]byte) []byte }
	return d.h.(summer).Sum(nil)
}

// ---- on the channel ----

// Transfers is what one channel has moving: a file each way at most.
type Transfers struct {
	client wire.Client
	// Why Files does not stand allowed now, nil when it does, and what tells
	// the people here that a file landed.
	allowed func() error
	landed  func(path string)

	mu sync.Mutex
	// A file on its way in, and the digest of what has landed so far.
	incoming *incoming
	sum      *digestWriter
	name     string
	// The channel has closed: nothing more is taken in.
	closed bool
	// A file on its way out, how far into it the client has asked for, and what
	// closes to stop it.
	Outgoing atomic.Bool
	granted  int64
	more     chan struct{}
	halt     chan struct{}
}

func NewTransfers(client wire.Client, allowed func() error, landed func(path string)) *Transfers {
	return &Transfers{client: client, allowed: allowed, landed: landed, more: make(chan struct{}, 1)}
}

// refused is the refusal while this channel's audience may not use files now,
// or nil. Each ask is let through by Files as it arrives (channelMethods), the
// person at the computer asked first where the Policy says to ask; this holds
// every ask to it again however it arrived, so a level changed mid-session
// takes effect on the next ask.
func (t *Transfers) refused() error {
	if why := t.allowed(); why != nil {
		return wire.RefusedBy(why)
	}
	return nil
}

// List answers one page of a directory.
func (t *Transfers) List(p wire.FilesListParams) (any, error) {
	if err := t.refused(); err != nil {
		return nil, err
	}
	at, entries, next, err := List(p.Path, p.From)
	if err != nil {
		return nil, wire.RefusedBy(err)
	}
	return wire.FilesListedParams{Path: at, Parent: parentOf(at), Files: entries, From: p.From, Next: next}, nil
}

// Get starts one file, or one folder as a zip, on its way to the client, read
// and sent in a goroutine of its own. A channel has one on its way at a time,
// since the client's "files.more" and the file's frames name no file. The
// reply is what is coming, sent just ahead of its first bytes, or why nothing
// is; one that stops after that says so in files.failed.
func (t *Transfers) Get(p wire.FilesGetParams, reply wire.Reply) {
	if err := t.refused(); err != nil {
		reply(nil, err)
		return
	}
	if !t.Outgoing.CompareAndSwap(false, true) {
		reply(nil, wire.UnavailableBy(wire.LimitReached("one_file", "Download limit", 1, 1)))
		return
	}
	halt := make(chan struct{})
	t.mu.Lock()
	t.halt = halt
	t.mu.Unlock()
	go t.client.Safely(func() {
		defer t.Outgoing.Store(false)
		// Before the reply a failure is the reply; after it, files.failed.
		fail := func(name string, why error) {
			if !reply(nil, wire.RefusedBy(why)) {
				t.Failed(name, why)
			}
		}
		t.send(p, halt, reply, fail)
	})
}

// Cancel stops the download on its way, whether it is still being zipped or
// its bytes are moving. One that has already ended is left alone.
func (t *Transfers) Cancel() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.halt != nil {
		close(t.halt)
		t.halt = nil
	}
}

// send is one thing on its way off this computer: a folder, or a file.
func (t *Transfers) send(p wire.FilesGetParams, halt <-chan struct{}, reply wire.Reply, fail func(name string, why error)) {
	if clean, err := safePath(p.Name); err == nil {
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			t.sendFolder(clean, halt, reply, fail)
			return
		}
	}
	file, size, err := openForSend(p.Name)
	if err != nil {
		fail(p.Name, err)
		return
	}
	defer file.Close()
	if !t.sendFile(file, size, p.Name, 0, halt, reply, fail) {
		return
	}
	audit.Line(t.client.Who(), "File downloaded: "+p.Name+" ("+audit.SizeOf(size)+")")
	// After the last of the bytes, not ahead of them.
	t.client.SayAfter("files.sent", wire.FilesSentParams{Name: p.Name})
}

// sendFolder zips a folder into the system's temp files and sends the zip as a
// file. The temporary file goes however this ends: sent, failed, cancelled, or
// the channel gone.
func (t *Transfers) sendFolder(folder string, halt <-chan struct{}, reply wire.Reply, fail func(name string, why error)) {
	t.client.Say("files.zipping", wire.FilesZippingParams{Name: folder})
	stem := zipStem(folder)
	temp, skipped, err := zipFolder(folder, stem, halt, t.client.Done())
	if err != nil {
		fail(folder, err)
		return
	}
	defer os.Remove(temp)
	// A large folder takes long enough for the Policy to have changed.
	if err := t.refused(); err != nil {
		fail(folder, err)
		return
	}
	// Closed before it is removed: Windows keeps an open file.
	file, size, err := openForSend(temp)
	if err != nil {
		fail(folder, err)
		return
	}
	defer file.Close()
	name := filepath.Join(filepath.Dir(folder), stem+".zip")
	if !t.sendFile(file, size, name, skipped, halt, reply, fail) {
		return
	}
	line := "Folder downloaded: " + folder + " (" + audit.SizeOf(size)
	if skipped > 0 {
		line += ", " + itoa(skipped) + " skipped"
	}
	audit.Line(t.client.Who(), line+")")
	t.client.SayAfter("files.sent", wire.FilesSentParams{Name: name})
}

// sendFile reads one file and sends it on the channel, sealed by the channel's
// own keys, so the app server never sees any of it, and answers whether all of
// it went. The client sets the pace: it asks for the file a stretch at a time
// ("files.more"), and nothing goes beyond what it has asked for, so a file on
// its way never queues up ahead of the screen anywhere between the two ends.
func (t *Transfers) sendFile(file *os.File, size int64, name string, skipped int, halt <-chan struct{}, reply wire.Reply, fail func(name string, why error)) bool {
	// The digest is taken over the file before a byte of it is sent, so what the
	// console checks is what was on disk when the read started rather than a
	// running sum of whatever happened to be read.
	sum := newDigest()
	if err := digestOf(file, sum, halt, t.client.Done()); err != nil {
		fail(name, err)
		return false
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		fail(name, errNotOpened)
		return false
	}
	t.mu.Lock()
	t.granted = 0
	t.mu.Unlock()
	reply(wire.FilesSendingParams{Name: name, Size: size, Digest: hex.EncodeToString(sum.sum()), Skipped: skipped}, nil)

	buffer := make([]byte, fileChunk)
	drops := t.client.Drops()
	var sent int64
	for {
		// A channel closed part way takes the rest of the file with it, rather than
		// the file being read to the end and sent to nobody.
		if !t.client.Open() {
			return false
		}
		granted, ok := t.awaitMore(sent, drops, halt)
		select {
		case <-halt:
			t.downloadFailed(name, errCancelled)
			return false
		default:
		}
		// And a direct path dropped under it has lost some of what went before,
		// whether it dropped while the file was being read or while the file
		// waited to be asked for more.
		if t.client.Drops() != drops {
			t.downloadFailed(name, ErrDropped)
			return false
		}
		if !ok {
			select {
			case <-t.client.Done():
			default:
				t.downloadFailed(name, errStalled)
			}
			return false
		}
		read, err := file.Read(buffer[:min(int64(len(buffer)), granted-sent)])
		if read > 0 {
			if t.client.Bulk(wire.Framed(wire.FrameFile, buffer[:read])) != nil {
				return false
			}
			sent += int64(read)
		}
		if err == io.EOF || sent == size {
			break
		}
		if err != nil {
			t.downloadFailed(name, errStopped)
			return false
		}
	}
	return true
}

// downloadFailed is a download that stopped part way, said so. Its chunks
// still waiting to go are taken out first: a channel has one download at a
// time, and those would otherwise arrive behind the failure and be taken for
// the start of the file asked for next.
func (t *Transfers) downloadFailed(name string, why error) {
	t.client.DropBulk(func(plain []byte) bool { return len(plain) > 0 && plain[0] == wire.FrameFile })
	t.Failed(name, why)
}

// Asked is the client asking for a download up to this many bytes in.
func (t *Transfers) Asked(upto int64) {
	t.mu.Lock()
	if upto > t.granted {
		t.granted = upto
	}
	t.mu.Unlock()
	t.wake()
}

func (t *Transfers) wake() {
	select {
	case t.more <- struct{}{}:
	default:
	}
}

// awaitMore waits until the client has asked for more than sent, or a direct
// path under the channel has dropped since drops, and answers how far it has
// asked; false is a client that stopped asking, a channel that closed, or a
// download cancelled.
func (t *Transfers) awaitMore(sent int64, drops int32, halt <-chan struct{}) (int64, bool) {
	stall := time.NewTimer(fileStall)
	defer stall.Stop()
	for {
		t.mu.Lock()
		granted := t.granted
		t.mu.Unlock()
		if granted > sent || t.client.Drops() != drops {
			return granted, true
		}
		select {
		case <-t.more:
		case <-stall.C:
			return 0, false
		case <-t.client.Done():
			return 0, false
		case <-halt:
			return 0, false
		}
	}
}

// Put is the other direction. The reply is the word to start sending; whether
// the whole of it landed is files.received, or files.failed.
func (t *Transfers) Put(p wire.FilesPutParams) (any, error) {
	if err := t.refused(); err != nil {
		return nil, err
	}
	// Into the directory the console is looking at, which it always names.
	if strings.TrimSpace(p.Into) == "" {
		return nil, wire.RefusedBy(wire.Required("choose_folder", "into"))
	}
	in, err := newIncoming(p.Into, p.Name, p.Size, p.Digest)
	if err != nil {
		return nil, wire.RefusedBy(err)
	}
	t.mu.Lock()
	// A channel closed meanwhile has already dropped its upload, under this
	// lock, so this one is dropped too rather than left open on disk.
	if t.closed {
		t.mu.Unlock()
		in.abandon()
		return nil, wire.RefusedBy(wire.ErrDisconnected)
	}
	if t.incoming != nil {
		t.incoming.abandon()
	}
	t.incoming, t.sum, t.name = in, newDigest(), p.Name
	t.mu.Unlock()
	return nil, nil
}

// Write is a frame that arrived on a files channel: part of whatever put said
// was coming.
func (t *Transfers) Write(payload []byte) {
	t.mu.Lock()
	in, sum, name := t.incoming, t.sum, t.name
	t.mu.Unlock()
	if in == nil {
		return
	}
	sum.add(payload)
	if err := in.write(payload); err != nil {
		t.drop()
		t.Failed(name, err)
		return
	}
	if in.got < in.size {
		// The sender keeps its pace by these.
		if in.got-in.told >= fileTell {
			in.told = in.got
			t.client.Say("files.got", wire.FilesGotParams{Got: in.got})
		}
		return
	}
	landed, err := in.finish(sum.sum())
	t.mu.Lock()
	t.incoming, t.sum, t.name = nil, nil, ""
	t.mu.Unlock()
	if err != nil {
		t.Failed(name, err)
		return
	}
	audit.Line(t.client.Who(), "File uploaded: "+in.path+" ("+audit.SizeOf(in.size)+")")
	t.client.Say("files.received", wire.FilesReceivedParams{Name: landed, Path: in.path})
	// Whoever is at this computer is told where it went, which matters more now
	// that it can go anywhere.
	t.landed(in.path)
}

// parentOf is the directory above this one, or empty at the top.
func parentOf(path string) string {
	if path == "" {
		return ""
	}
	up := filepath.Dir(path)
	if up == path {
		return ""
	}
	return up
}

// Remove takes away one file, or one directory with nothing in it, and
// answers the path it was at.
func (t *Transfers) Remove(p wire.FilesDeleteParams) (any, error) {
	if err := t.refused(); err != nil {
		return nil, err
	}
	path, err := t.removeFile(p.Name)
	if err != nil {
		return nil, wire.RefusedBy(err)
	}
	return wire.FilesGoneParams{Name: path}, nil
}

// removeFile removes one file, or one directory with nothing in it, for
// whoever is on a channel, and answers the path it was at.
func (t *Transfers) removeFile(name string) (string, error) {
	path, err := safePath(name)
	if err != nil {
		return "", err
	}
	if err := os.Remove(path); err != nil {
		if info, statErr := os.Stat(path); statErr == nil && info.IsDir() {
			return "", wire.InState(wire.CodeFailed, "Directory", "not empty")
		}
		return "", err
	}
	audit.Line(t.client.Who(), "File deleted: "+path)
	return path, nil
}

// drop lets go of an upload.
func (t *Transfers) drop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.dropLocked()
}

func (t *Transfers) dropLocked() {
	if t.incoming != nil {
		t.incoming.abandon()
	}
	t.incoming, t.sum, t.name = nil, nil, ""
}

// Close is the channel ending: an upload cut off part way is closed and
// removed with it, or its file stays open in this process until it restarts.
func (t *Transfers) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	t.dropLocked()
}

// PathDropped is the direct path lost under the channel. A download waiting
// to be asked for more is woken to fail: its bytes are queued rather than
// waited on, so all it was asked for may have gone before the drop. An upload
// fails here.
func (t *Transfers) PathDropped() {
	t.wake()
	t.mu.Lock()
	name, in := t.name, t.incoming != nil
	t.mu.Unlock()
	if in {
		t.drop()
		t.Failed(name, ErrDropped)
	}
}

func (t *Transfers) Failed(name string, why error) {
	t.client.Say("files.failed", wire.FilesFailedParams{Name: name, Why: wire.WhyOf(why)})
}

// digestOf reads the whole of a file into its digest. Each read has fileQuiet
// to produce something and the whole of it fileMax, so a file that never ends is
// refused in words and the channel's download is free again.
func digestOf(file *os.File, sum *digestWriter, halt, done <-chan struct{}) error {
	buffer := make([]byte, fileChunk)
	var total int64
	for {
		n, err := readQuiet(file, buffer, halt, done)
		sum.add(buffer[:n])
		if total += int64(n); total > fileMax {
			return errFileTooLarge
		}
		switch err {
		case nil:
		case io.EOF:
			return nil
		case errQuiet, errCancelled:
			return err
		default:
			return wire.Failed(wire.CodeFailed, "File read", "")
		}
	}
}

// readQuiet is one read, given fileQuiet to produce something and stopped by
// halt or done. A read given up on is left behind, and ends when the file is
// closed under it or next has something, so nothing reads its buffer again.
func readQuiet(file *os.File, buffer []byte, halt, done <-chan struct{}) (int, error) {
	type got struct {
		n   int
		err error
	}
	result := make(chan got, 1)
	go func() {
		n, err := file.Read(buffer)
		result <- got{n, err}
	}()
	select {
	case r := <-result:
		return r.n, r.err
	case <-time.After(fileQuiet):
		return 0, errQuiet
	case <-halt:
		return 0, errCancelled
	case <-done:
		return 0, errCancelled
	}
}
