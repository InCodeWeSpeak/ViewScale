package install

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
)

// A Device installed for the whole computer shares the seat's active X session
// (xsession_linux.go), so the computer has to be on Xorg. GNOME ships on Wayland,
// which hands that session to no outside client, so a fresh computer answers a
// share with "the computer is on Wayland". configureConsole sets the computer up
// the way console access needs -- GDM on Xorg, the sign-in session on Xorg, and no
// idle suspend -- so installing for the computer is enough, with no manual steps.
// It is best-effort: a computer without GDM is left alone, and console access there
// is the operator's to arrange. The switch takes effect at the next sign-in or
// reboot, because restarting the display manager now would end the session the
// install is running in. A computer with no desktop at all -- a server run from a
// shell -- has no console to set up, so only its sleep is turned off.
func configureConsole() {
	if !host.HasDesktop() {
		maskSleep()
		fmt.Println("No desktop: commands and files only.")
		return
	}
	if !hasX11() {
		return
	}
	onXorg := false
	if conf := gdmConf(); conf != "" {
		if err := setINIKey(conf, "daemon", "WaylandEnable", "false"); err == nil {
			onXorg = true
		}
	}
	if u := consoleUser(); u != "" {
		path := "/var/lib/AccountsService/users/" + u
		setINIKey(path, "User", "Session", "gnome-xorg")
		setINIKey(path, "User", "XSession", "gnome-xorg")
	}
	maskSleep()
	if onXorg {
		// It also does not lock its screen on idle. A locked screen blocks the
		// desktop, and an auto-logged-in user with no password could never unlock it.
		disableScreenLock()
		switched = true
		fmt.Println("Console access set up (Xorg). Reboot to apply.")
	} else {
		fmt.Println("No GDM found; console access needs an Xorg login.")
	}
}

// hasX11 is a desktop that can run an Xorg session at all. GNOME 50 -- Ubuntu
// 26.04 -- has none: no Xorg, no X session to sign in to, and its GDM ignores
// WaylandEnable=false, so console setup there would change nothing and promise
// a switch that never comes. It is skipped there, and nothing is said.
func hasX11() bool {
	sessions, _ := filepath.Glob("/usr/share/xsessions/*.desktop")
	_, err := exec.LookPath("Xorg")
	return err == nil && len(sessions) > 0
}

// maskSleep keeps an unattended computer reachable: it does not suspend itself.
func maskSleep() {
	exec.Command("systemctl", "mask", "sleep.target", "suspend.target", "hibernate.target", "hybrid-sleep.target").Run()
}

// disableScreenLock turns the GNOME screen lock and idle blanking off for every
// account, through a system dconf default, so an unattended computer stays
// reachable and an auto-logged-in user with no password is never stranded at a
// lock it cannot clear. A dconf default, not a per-user setting, because the
// install may run before anyone has signed in; a person can still override it.
func disableScreenLock() {
	const profile = "/etc/dconf/profile/user"
	if data, _ := os.ReadFile(profile); !strings.Contains(string(data), "system-db:local") {
		s := string(data)
		if s == "" {
			s = "user-db:user\n"
		} else if !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		s += "system-db:local\n"
		os.MkdirAll(filepath.Dir(profile), 0o755)
		os.WriteFile(profile, []byte(s), 0o644)
	}
	os.MkdirAll("/etc/dconf/db/local.d", 0o755)
	os.WriteFile("/etc/dconf/db/local.d/00-viewscale-console", []byte(
		"[org/gnome/desktop/screensaver]\nlock-enabled=false\nidle-activation-enabled=false\n\n"+
			"[org/gnome/desktop/session]\nidle-delay=uint32 0\n"), 0o644)
	exec.Command("dconf", "update").Run()
}

// gdmConfs are the files a GDM build reads its settings from: Debian's gdm3 reads
// daemon.conf, Ubuntu's gdm3 custom.conf, in the same folder, and the others
// /etc/gdm/custom.conf.
var gdmConfs = []string{"/etc/gdm3/daemon.conf", "/etc/gdm3/custom.conf", "/etc/gdm/custom.conf"}

// gdmConf is the GDM configuration file to set WaylandEnable in, or "" when GDM is
// not installed. The path is compiled into GDM, so it is read from the binary:
// the folder alone does not say which file, and Ubuntu ships both, with only
// custom.conf read. Failing that, the first folder that exists.
func gdmConf() string {
	for _, bin := range []string{"/usr/sbin/gdm3", "/usr/sbin/gdm", "/usr/bin/gdm"} {
		data, err := os.ReadFile(bin)
		if err != nil {
			continue
		}
		for _, p := range gdmConfs {
			if bytes.Contains(data, []byte(p+"\x00")) {
				return p
			}
		}
	}
	for _, p := range []string{"/etc/gdm3/daemon.conf", "/etc/gdm/custom.conf"} {
		if fi, err := os.Stat(filepath.Dir(p)); err == nil && fi.IsDir() {
			return p
		}
	}
	return ""
}

// consoleUser is the account whose sign-in session should be Xorg: the person who
// ran the install through sudo, or the first human account when that is not known.
// Empty when neither can be found.
func consoleUser() string {
	if u := os.Getenv("SUDO_USER"); u != "" && u != "root" {
		return u
	}
	if who, err := user.LookupId("1000"); err == nil {
		return who.Username
	}
	return ""
}

// setINIKey ensures section/key=value in an INI-style file: it replaces the key
// where it is already under that section (even commented out), adds it under the
// section when it is missing, and creates the section or the file as needed. Only
// that one key is touched; everything else stays as written.
func setINIKey(path, section, key, value string) error {
	var lines []string
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		lines = strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	}
	header := "[" + section + "]"
	want := strings.ToLower(key)
	set := key + "=" + value
	inSection, found, headerAt := false, false, -1
	for i, raw := range lines {
		t := strings.TrimSpace(raw)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			inSection = t == header
			if inSection {
				headerAt = i
			}
			continue
		}
		if !inSection {
			continue
		}
		body := strings.TrimSpace(strings.TrimLeft(t, "#"))
		if eq := strings.Index(body, "="); eq >= 0 && strings.ToLower(strings.TrimSpace(body[:eq])) == want {
			lines[i] = set
			found = true
		}
	}
	if !found {
		if headerAt >= 0 {
			rest := append([]string{set}, lines[headerAt+1:]...)
			lines = append(lines[:headerAt+1:headerAt+1], rest...)
		} else {
			if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
				lines = append(lines, "")
			}
			lines = append(lines, header, set)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}
