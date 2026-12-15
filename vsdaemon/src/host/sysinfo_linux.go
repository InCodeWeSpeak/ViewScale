package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func IsSystem() bool { return os.Geteuid() == 0 }

func osVersion() string {
	out, err := exec.Command("uname", "-r").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Nothing here is elevated in the Windows sense; root is already SYSTEM's peer.
func elevated() bool { return false }

// HasDesktop is whether the computer has a graphical session to share: a display
// manager, or a display server or compositor somebody could start from a shell.
// The default systemd target says nothing either way -- Debian and Ubuntu servers
// boot to graphical.target with no desktop installed.
func HasDesktop() bool {
	for _, unit := range []string{"display-manager", "gdm", "gdm3", "sddm", "lightdm"} {
		for _, dir := range []string{"/etc/systemd/system", "/lib/systemd/system", "/usr/lib/systemd/system"} {
			if _, err := os.Stat(filepath.Join(dir, unit+".service")); err == nil {
				return true
			}
		}
	}
	for _, server := range []string{"Xorg", "Xwayland", "gnome-shell", "kwin_wayland", "sway", "Hyprland", "weston", "labwc", "wayfire", "river", "niri", "cosmic-comp"} {
		if _, err := exec.LookPath(server); err == nil {
			return true
		}
	}
	return false
}
