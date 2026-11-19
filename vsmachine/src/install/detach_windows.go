package install

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
)

// A session on Windows is not its terminal's: the window is the session from
// the start, so there is nothing to hand over (detach_linux.go).
func HandToWindow(role.Role, *store.Config, []byte) bool { return false }

func RunDetached(Serve) int { return 0 }
