package store

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// serviceInstalls is the Devices this computer has a service for, read off the
// services' names, which every account may list.
func serviceInstalls() []string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services`, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer key.Close()
	names, _ := key.ReadSubKeyNames(-1)
	var ids []string
	for _, name := range names {
		if id, ok := strings.CutPrefix(name, "vsmachine-"); ok && CleanInstance(id) == id && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}
