package input

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
)

// wlPaste reads the clipboard on a wlroots desktop (Hyprland/Sway) through
// wl-clipboard; ok is false where wl-paste is not installed.
func wlPaste() (text string, ok bool, err error) {
	path, lookErr := exec.LookPath("wl-paste")
	if lookErr != nil {
		return "", false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out, said bytes.Buffer
	cmd := exec.CommandContext(ctx, path, "--no-newline", "--type", "text")
	cmd.Stdout, cmd.Stderr = &out, &said
	if cmd.Run() != nil {
		// An empty clipboard is an answer, not a failure.
		if msg := said.String(); strings.Contains(msg, "Nothing is copied") || strings.Contains(msg, "No selection") {
			return "", true, nil
		}
		return "", true, wire.Failed("clipboard_unreadable", "Clipboard read", "wl-paste failed")
	}
	return out.String(), true, nil
}
