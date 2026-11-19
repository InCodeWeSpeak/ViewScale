package screen

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
)

// SecureDesktopUp is whether a UAC prompt or the lock screen is in front of
// this process's own capture: the input desktop is then Winlogon's, which only
// SYSTEM may open.
func SecureDesktopUp() bool {
	const desktopSwitchDesktop = 0x0100
	h, _, _ := platform.OpenInputDesktop.Call(0, 0, desktopSwitchDesktop)
	if h == 0 {
		return true
	}
	platform.CloseDesktop.Call(h)
	return false
}
