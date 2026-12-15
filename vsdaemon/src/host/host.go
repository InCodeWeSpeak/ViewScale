package host

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// ElevatedInstall is this copy being an elevated session's service: a
// temporary session that runs as SYSTEM, so it can see and answer UAC. It
// survives a restart, is not listed among the computer's programs, does not
// update itself, and goes -- service, copy, key and Policy -- when the session
// is ended, leaving its log. Install on its Connect page makes it an install
// for this computer.
var ElevatedInstall atomic.Bool

// Split separates the words naming a command from the flags.
func Split(args []string) (words, flags []string) {
	for i, arg := range args {
		if strings.HasPrefix(arg, "-") {
			return words, args[i:]
		}
		words = append(words, arg)
	}
	return words, nil
}

// SelfPath is the file this process is running, with any link resolved: what
// the updater hashes and replaces.
func SelfPath() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(self)
	if err != nil {
		return self, nil
	}
	return resolved, nil
}
