package input

import "github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/platform"

// ClipboardText is this process's own session's clipboard: Windows' is one
// window station's.
func ClipboardText() (string, error) { return platform.ClipboardText() }
