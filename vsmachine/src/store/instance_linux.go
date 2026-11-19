package store

import (
	"os"
	"strings"
)

// serviceInstalls is the Devices this computer has a system unit for, read off
// the units' names, which every account may list.
func serviceInstalls() []string {
	entries, _ := os.ReadDir("/etc/systemd/system")
	var ids []string
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".service")
		if !ok {
			continue
		}
		if id, ok := strings.CutPrefix(name, "vsmachine-"); ok && CleanInstance(id) == id && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}
