package screen

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
)

var (
)

// secureDesktopUp is whether a UAC prompt or the lock screen is in front: the
// input desktop is then Winlogon's, which only SYSTEM may open. A SYSTEM copy
// follows it and shows it, so for it nothing is in the way.
func secureDesktopUp(r role.Role) bool {
	if r.Service() {
		return false
	}
	const desktopSwitchDesktop = 0x0100
	h, _, _ := platform.OpenInputDesktop.Call(0, 0, desktopSwitchDesktop)
	if h == 0 {
		return true
	}
	platform.CloseDesktop.Call(h)
	return false
}
