package policy

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/configfile"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// Level is the held Policy's, read as each use arrives, so a level changed a
// moment ago is the one held to.
func (f File) Level(a wire.Audience, k wire.Kind) wire.Level { return f.Policy.Level(a, k) }

// File is the Policy's part of the Device's config.json: what the app server
// handed over, and the one switch this Device has over it. The Device never
// narrows or widens the Policy itself; it only decides whether a new one is
// taken. The switch holds every Appliance's Policy too (package appliance).
type File struct {
	Policy *wire.PolicyForDevice `json:"policy"`
	Hash   string                  `json:"hash"`
	// The hash of the Policy the app server last offered, taken or not: whether this
	// Device holds what it is assigned is compared here, against it.
	Offered string `json:"offered,omitempty"`
	// Off keeps the Policies held now, this Device's and each Appliance's,
	// whatever is edited elsewhere, until somebody at the computer gets the
	// new ones.
	AcceptsUpdates bool `json:"accepts_updates"`
	// GetPolicy is Get Policy pressed: the next Policies offered are taken
	// even with updates off, and the app server is asked for them.
	GetPolicy bool `json:"get_policy,omitempty"`
}

func DefaultPolicyFile() File {
	return File{AcceptsUpdates: true}
}

type Store struct {
	mu   sync.Mutex
	dir  string
	path string
	file File
	// When the file this was read from was last written.
	read time.Time
}

// Open is the Policy in dir's config.json. A temporary session has no
// directory: its switches live as long as it does.
func Open(dir string) *Store {
	store := &Store{dir: dir, file: DefaultPolicyFile()}
	if dir == "" {
		return store
	}
	store.path = filepath.Join(dir, configfile.Name)
	store.reload()
	return store
}

// reload takes the file if it has been written since it was last read.
func (s *Store) reload() {
	if s.path == "" {
		return
	}
	info, err := os.Stat(s.path)
	if err != nil || !info.ModTime().After(s.read) {
		return
	}
	next := DefaultPolicyFile()
	if configfile.Read(s.path, &next) != nil {
		return
	}
	s.file, s.read = next, info.ModTime()
}

func (s *Store) Get() File {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reload()
	return s.file
}

// Change runs f over the file as it is on disk now and writes it back. The
// daemon, the tray and the command line each write it, so it is read again
// first, whatever was last noticed: a change another made a moment ago is
// changed further, never undone. It is written only into a config.json that is
// there: install writes the Device's keys first, and a Device being
// uninstalled writes nothing back.
func (s *Store) Change(f func(*File)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.read = time.Time{}
	s.reload()
	f(&s.file)
	if s.path == "" {
		return
	}
	if configfile.Write(s.path, s.file, false) == nil {
		// Its own write is not a change to notice on the next read.
		if info, err := os.Stat(s.path); err == nil {
			s.read = info.ModTime()
		}
	}
}

// HeldHash is the hash this Device says it holds.
func (f File) HeldHash() *string {
	if f.Policy == nil {
		return nil
	}
	hash := f.Hash
	return &hash
}

// Compliant is whether this Device holds the Policy it was last offered.
func (f File) Compliant() bool {
	return f.Policy != nil && f.Offered != "" && f.Hash == f.Offered
}

// AskWait is how long a question to the person at the computer waits for an
// answer before it is refused "No answer.", from when it is asked: the wait
// behind another question included. The app server waits for it this long and a
// few seconds more. A variable so a test can wait less.
var AskWait = time.Minute
