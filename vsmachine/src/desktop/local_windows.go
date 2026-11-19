package desktop

import "github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"

// None is never: Windows always has a desktop.
func (Local) None() bool { return false }

func (Local) Secure() bool { return screen.SecureDesktopUp() }
