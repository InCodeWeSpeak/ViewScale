package screen

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
)

// On Linux a Device in somebody's session captures and drives that session. A
// Wayland session goes through the compositor (wlr-screencopy and virtual input
// devices on Hyprland and Sway; PipeWire + Mutter RemoteDesktop on GNOME); an
// X11 one is grabbed and driven directly. The frame pipeline above both is
// shared, so only the source and the injector differ.
//
// The computer's Device, root with no session of its own, reaches an Xorg
// session and the sign-in screen from outside over X (xsession_linux.go); a
// Wayland seat it reaches through a copy, which desktop chooses.

// secureDesktopUp is a Windows concern: nothing on Linux stands in front of
// the session the Device captures.
func secureDesktopUp(role.Role) bool { return false }

// DesktopInstalled is HasDesktop, which a test of the seat on a runner with
// nothing graphical installed stands in for.
var DesktopInstalled = host.HasDesktop
