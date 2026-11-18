package files

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"

)

// The drives, for the top of the tree.
func roots() []wire.FileEntry {
	out := []wire.FileEntry{}
	for letter := 'A'; letter <= 'Z'; letter++ {
		path := string(letter) + `:\`
		if f, err := os.Open(path); err == nil {
			f.Close()
			out = append(out, wire.FileEntry{Name: path, Dir: true})
		}
	}
	return out
}
