package files

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// One root, and it is the whole of it.
func roots() []wire.FileEntry {
	return []wire.FileEntry{{Name: "/", Dir: true}}
}
