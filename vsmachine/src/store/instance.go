package store

import (
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ---- which install this is ----
//
// A computer holds any number of Devices, each installed apart from the others: its own copy of this program, its own
// service, and its own directory of config.json, Jump Devices and log, all named
// after its Device's ID, which never changes. Which one a copy is comes from
// the folder it runs from -- <root>/<device>/ -- or from --device, which an
// install passes to what it starts; a copy that is not installed yet learns it
// from the Device it joins as.

// Instance is this copy's Device's ID; empty for a copy that is none yet.
var Instance string

func SetInstance(id string) { Instance = CleanInstance(id) }

// CleanInstance keeps an ID to what a folder and a service name both take.
func CleanInstance(id string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		}
		return -1
	}, id)
}

// InstanceFromSelf is the Device whose install this copy is, read from the
// folder it runs from; empty for a copy run from anywhere else.
func InstanceFromSelf() string {
	self, err := host.SelfPath()
	if err != nil {
		return ""
	}
	dir := filepath.Dir(self)
	if root := ProgramRoot(); root != "" && strings.EqualFold(filepath.Clean(filepath.Dir(dir)), filepath.Clean(root)) {
		return CleanInstance(filepath.Base(dir))
	}
	return ""
}

// SystemDir is this install's directory.
func SystemDir() string {
	if Instance == "" || SystemRoot() == "" {
		return ""
	}
	return filepath.Join(SystemRoot(), Instance)
}

// InstalledDevices is every Device installed on this computer, by its
// service or the config.json kept for it.
// InstalledServices is serviceInstalls, held where a test can stand in for it.
var InstalledServices = serviceInstalls

func InstalledDevices() []string {
	seen := map[string]bool{}
	var devices []string
	// The computer's own: its folder can be closed to the person running this,
	// its service never is.
	for _, id := range InstalledServices() {
		if !seen[id] {
			seen[id] = true
			devices = append(devices, id)
		}
	}
	if root := SystemRoot(); root != "" {
		entries, _ := os.ReadDir(root)
		for _, entry := range entries {
			if !entry.IsDir() || seen[entry.Name()] {
				continue
			}
			if _, err := os.Stat(filepath.Join(root, entry.Name(), ConfigFile)); err == nil {
				seen[entry.Name()] = true
				devices = append(devices, entry.Name())
			}
		}
	}
	sort.Strings(devices)
	return devices
}

// PickInstance settles which install a command typed at the computer acts on:
// the one it runs from, or else the only one there is. More than one, and
// none named, is refused.
func PickInstance() error {
	if Instance != "" {
		return nil
	}
	switch devices := InstalledDevices(); len(devices) {
	case 0:
	case 1:
		SetInstance(devices[0])
	default:
		return errors.New("This computer has more than one Device: " + strings.Join(devices, ", ") +
			". Run the command from that install's own folder, or add --device <id>.")
	}
	return nil
}
