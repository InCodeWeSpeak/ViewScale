package store

import (
	"os"
	"os/user"
	"path/filepath"
)

// systemRoot holds the installs' config.json, Jump Devices and log, one folder a
// Device; their copies of this program are under ProgramRoot.
func SystemRoot() string { return "/var/lib/viewscale" }

// sessionRoot holds the temporary sessions' logs, one folder a Device, in the
// home of the account the session runs as, read from the account rather than
// from $HOME, which a copy started through sudo can inherit from root.
func sessionRoot() string {
	u, err := user.Current()
	if err != nil || u.HomeDir == "" {
		return ""
	}
	return filepath.Join(u.HomeDir, ".local", "share", "viewscale", "sessions")
}

// ProgramRoot is where the installs keep their copies, one folder a Device.
func ProgramRoot() string { return "/usr/local/lib/viewscale" }

// ClaimDir needs no more than making it: only root can create under /var/lib.
func ClaimDir(dir string) error { return os.MkdirAll(dir, 0o700) }

// No platform key store here: mode 0600 in a 0700 directory is the protection.
func protect(seed []byte) ([]byte, error) { return seed, nil }

func unprotect(stored []byte) ([]byte, error) { return stored, nil }

// AdoptDir is a private temp file: os.CreateTemp makes it readable only by this
// user, which is root for an install, so ProtectAdopt needs nothing more.
func AdoptDir() string { return os.TempDir() }

func ProtectAdopt(string) error { return nil }
