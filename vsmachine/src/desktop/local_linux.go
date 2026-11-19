package desktop

import "github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"

// None is a computer with no desktop installed.
func (Local) None() bool { return !screen.DesktopInstalled() }

// Secure is nothing on Linux: nothing stands in front of the session captured.
func (Local) Secure() bool { return false }
