package terminal

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"os/user"
)

// The size a shell starts at before anybody's terminal says its own.
const (
	startCols = 120
	startRows = 32
)

// Shell is the Device's own shell, in a terminal of its own, as the account
// this process runs as: PowerShell on Windows, bash or sh on Linux. It starts
// in that account's home.
func Shell() Start {
	return func(out func([]byte), gone func(error)) (Session, error) {
		return openShell(home(), startCols, startRows, out, gone)
	}
}

// home is the home of the account the shell runs as, or the disk's root where
// it has none here.
func home() string {
	dir := ""
	if account, err := user.Current(); err == nil {
		dir = account.HomeDir
	}
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	if info, err := os.Stat(dir); dir == "" || err != nil || !info.IsDir() {
		return diskRoot()
	}
	return dir
}

// errEnded is the shell exiting by itself.
var errEnded = wire.InState("ended", "Shell", "closed")
