package children

import "github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"

// managed is a service started by systemd rather than at a terminal.
func managed() bool { return !window.Interactive() }
