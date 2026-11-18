package input

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
)

// ClipboardText and SetClipboardText are this process's own session's
// clipboard: Windows' is one window station's, whatever the role.
func ClipboardText(role.Role) (string, error)     { return platform.ClipboardText() }
func SetClipboardText(_ role.Role, t string) error { return platform.SetClipboardText(t) }
