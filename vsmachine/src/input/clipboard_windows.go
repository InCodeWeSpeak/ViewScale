package input

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
)

// ClipboardText and SetClipboardText are this process's own session's
// clipboard: Windows' is one window station's.
func ClipboardText() (string, error)  { return platform.ClipboardText() }
func SetClipboardText(t string) error { return platform.SetClipboardText(t) }
