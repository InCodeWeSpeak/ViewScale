package input

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"bytes"
	"context"
	"os/exec"
	"strings"
	"time"
)

// ---- the clipboard on a wlroots desktop ---- GNOME's clipboard is reached
// through Mutter's RemoteDesktop session (wayland_linux.go). Hyprland and Sway
// have no Mutter, so there the clipboard goes through wl-clipboard's wl-copy
// and wl-paste where they are installed, as Omarchy ships them.

// wlPaste reads the clipboard; ok is false where wl-paste is not installed.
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

// wlCopy writes the clipboard; ok is false where wl-copy is not installed.
// wl-copy leaves a copy of itself behind to hand the text to whoever pastes,
// and returns at once.
func wlCopy(text string) (ok bool, err error) {
	path, lookErr := exec.LookPath("wl-copy")
	if lookErr != nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--type", "text/plain;charset=utf-8")
	cmd.Stdin = strings.NewReader(text)
	if cmd.Run() != nil {
		return true, wire.Failed("clipboard_not_written", "Clipboard write", "wl-copy failed")
	}
	return true, nil
}
