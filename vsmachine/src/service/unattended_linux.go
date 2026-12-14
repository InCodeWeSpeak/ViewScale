package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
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
	var changed consoleChanges
	defer changed.save()
	if !host.HasDesktop() {
		changed.maskSleep()
		fmt.Println("No desktop: commands and files only.")
		return
	}
	// GNOME 50's GDM has no Xorg to switch to and ignores
	// WaylandEnable=false, so console setup there would change nothing and
	// promise a switch that never comes: it is skipped, and nothing is said.
	if !host.HasX11() {
		return
	}
	onXorg, needed := false, xorgSwitchNeeded()
	if conf := gdmConf(); conf != "" {
		if changed.setKey(conf, "daemon", "WaylandEnable", "false") == nil {
			onXorg = true
		}
	}
	if u := consoleUser(); u != "" {
		path := "/var/lib/AccountsService/users/" + u
		changed.setKey(path, "User", "Session", "gnome-xorg")
		changed.setKey(path, "User", "XSession", "gnome-xorg")
	}
	changed.maskSleep()
	if onXorg {
		// It also does not lock its screen on idle. A locked screen blocks the
		// desktop, and an auto-logged-in user with no password could never unlock it.
		changed.disableScreenLock()
		switched = needed
		if needed {
			fmt.Println("Console access set up (Xorg). Reboot to apply.")
		} else {
			fmt.Println("Console access set up (Xorg).")
		}
	} else {
		fmt.Println("No GDM found; console access needs an Xorg login.")
	}
}

// consoleChanges is what console setup changed on the computer, kept so
// uninstall puts back exactly that: only what was not so already. It is the
// computer's, not one install's, so it is put back when the last install goes.
type consoleChanges struct {
	// Masked is the sleep targets this masked.
	Masked []string `json:"masked,omitempty"`
	// Keys is each INI key set, with the line it replaced ("" for none).
	Keys []keyChange `json:"keys,omitempty"`
	// Profile is the dconf profile line added, and whether the file was made.
	Profile, ProfileMade bool `json:",omitempty"`
	// Dconf is the screen lock default written, and whether its folder was made.
	Dconf, DconfDirMade bool `json:",omitempty"`
}

type keyChange struct {
	Path, Section, Key, Was string
	Made                    bool `json:",omitempty"`
}

// consoleRecord is where consoleChanges is kept.
func consoleRecord() string { return filepath.Join(store.SystemRoot(), "console.json") }

// save adds what this install changed to what earlier ones did.
func (c consoleChanges) save() {
	if len(c.Masked) == 0 && len(c.Keys) == 0 && !c.Profile && !c.Dconf {
		return
	}
	var all consoleChanges
	if data, err := os.ReadFile(consoleRecord()); err == nil {
		json.Unmarshal(data, &all)
	}
	all.Masked = append(all.Masked, c.Masked...)
	all.Keys = append(all.Keys, c.Keys...)
	all.Profile, all.ProfileMade = all.Profile || c.Profile, all.ProfileMade || c.ProfileMade
	all.Dconf, all.DconfDirMade = all.Dconf || c.Dconf, all.DconfDirMade || c.DconfDirMade
	data, _ := json.Marshal(all)
	os.MkdirAll(filepath.Dir(consoleRecord()), 0o755)
	os.WriteFile(consoleRecord(), data, 0o644)
}

// restoreConsole puts back what console setup changed, once no install is
// left that relies on it, in the reverse order it was changed.
func restoreConsole() {
	if len(store.InstalledServices()) > 0 {
		return
	}
	data, err := os.ReadFile(consoleRecord())
	if err != nil {
		return
	}
	var c consoleChanges
	json.Unmarshal(data, &c)
	if c.Dconf {
		os.Remove(dconfDefault)
		if c.DconfDirMade {
			os.Remove(filepath.Dir(dconfDefault))
			os.Remove("/etc/dconf/db/local")
		}
	}
	if c.ProfileMade {
		os.Remove(dconfProfile)
	} else if c.Profile {
		if data, err := os.ReadFile(dconfProfile); err == nil {
			os.WriteFile(dconfProfile, []byte(strings.Replace(string(data), dconfLocal+"\n", "", 1)), 0o644)
		}
	}
	if c.Dconf || c.Profile {
		exec.Command("dconf", "update").Run()
	}
	if len(c.Masked) > 0 {
		exec.Command("systemctl", append([]string{"unmask"}, c.Masked...)...).Run()
	}
	for i := len(c.Keys) - 1; i >= 0; i-- {
		k := c.Keys[i]
		if k.Made {
			os.Remove(k.Path)
		} else {
			editINIKey(k.Path, k.Section, k.Key, k.Was)
		}
	}
	os.Remove(consoleRecord())
}

// setKey is setINIKey, noted.
func (c *consoleChanges) setKey(path, section, key, value string) error {
	set := key + "=" + value
	was, made, err := editINIKey(path, section, key, set)
	if err == nil && was != set {
		c.Keys = append(c.Keys, keyChange{Path: path, Section: section, Key: key, Was: was, Made: made})
	}
	return err
}

// maskSleep keeps an unattended computer reachable: it does not suspend itself.
func (c *consoleChanges) maskSleep() {
	for _, target := range []string{"sleep.target", "suspend.target", "hibernate.target", "hybrid-sleep.target"} {
		if out, _ := exec.Command("systemctl", "is-enabled", target).Output(); strings.TrimSpace(string(out)) == "masked" {
			continue
		}
		if exec.Command("systemctl", "mask", target).Run() == nil {
			c.Masked = append(c.Masked, target)
		}
	}
}

// disableScreenLock turns the GNOME screen lock and idle blanking off for every
// account, through a system dconf default, so an unattended computer stays
// reachable and an auto-logged-in user with no password is never stranded at a
// lock it cannot clear. A dconf default, not a per-user setting, because the
// install may run before anyone has signed in; a person can still override it.
func (c *consoleChanges) disableScreenLock() {
	data, err := os.ReadFile(dconfProfile)
	if !strings.Contains(string(data), dconfLocal) {
		s := string(data)
		if s == "" {
			s = "user-db:user\n"
		} else if !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		s += dconfLocal + "\n"
		os.MkdirAll(filepath.Dir(dconfProfile), 0o755)
		if os.WriteFile(dconfProfile, []byte(s), 0o644) == nil {
			c.Profile, c.ProfileMade = true, err != nil
		}
	}
	if _, err := os.Stat(dconfDefault); err != nil {
		_, dirErr := os.Stat(filepath.Dir(dconfDefault))
		os.MkdirAll(filepath.Dir(dconfDefault), 0o755)
		if os.WriteFile(dconfDefault, []byte(
			"[org/gnome/desktop/screensaver]\nlock-enabled=false\nidle-activation-enabled=false\n\n"+
				"[org/gnome/desktop/session]\nidle-delay=uint32 0\n"), 0o644) == nil {
			c.Dconf, c.DconfDirMade = true, dirErr != nil
		}
	}
	exec.Command("dconf", "update").Run()
}

// The dconf files the screen lock default is in.
const (
	dconfProfile = "/etc/dconf/profile/user"
	dconfLocal   = "system-db:local"
	dconfDefault = "/etc/dconf/db/local.d/00-viewscale-console"
)

// gdmConfs are the files a GDM build reads its settings from: Debian's gdm3 reads
// daemon.conf, Ubuntu's gdm3 custom.conf, in the same folder, and the others
// /etc/gdm/custom.conf.
var gdmConfs = []string{"/etc/gdm3/daemon.conf", "/etc/gdm3/custom.conf", "/etc/gdm/custom.conf"}

// gdmConf is the GDM configuration file to set WaylandEnable in, or "" when GDM is
// not installed. The path is compiled into GDM, so it is read from the binary:
// the folder alone does not say which file, and Ubuntu ships both, with only
// custom.conf read. Failing that, the first folder that exists.
// xorgSwitchNeeded is whether console access still waits on a switch to Xorg:
// GDM is not yet set to keep off Wayland, or the seat is on Wayland now. An
// install run again on a computer already switched and rebooted needs none.
func xorgSwitchNeeded() bool {
	if !host.HasX11() {
		return false
	}
	if session := host.LoginctlValue("show-seat", "seat0", "ActiveSession"); session != "" &&
		host.LoginctlValue("show-session", session, "Type") == "wayland" {
		return true
	}
	conf := gdmConf()
	if conf == "" {
		return false
	}
	data, _ := os.ReadFile(conf)
	for _, line := range strings.Split(string(data), "\n") {
		if strings.ReplaceAll(strings.TrimSpace(line), " ", "") == "WaylandEnable=false" {
			return false
		}
	}
	return true
}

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

// editINIKey puts line in place of section/key in an INI-style file: it
// replaces the key where it is already under that section (even commented
// out), adds it under the section when it is missing, and creates the section
// or the file as needed. An empty line takes the key out. Only that one key is
// touched; everything else stays as written. It answers the line it replaced,
// "" for none, and whether it made the file.
func editINIKey(path, section, key, line string) (was string, made bool, err error) {
	var lines []string
	data, readErr := os.ReadFile(path)
	if readErr == nil && len(data) > 0 {
		lines = strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	}
	header := "[" + section + "]"
	want := strings.ToLower(key)
	inSection, found, headerAt := false, false, -1
	kept := lines[:0:0]
	for _, raw := range lines {
		t := strings.TrimSpace(raw)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			inSection = t == header
			if inSection {
				headerAt = len(kept)
			}
			kept = append(kept, raw)
			continue
		}
		body := strings.TrimSpace(strings.TrimLeft(t, "#"))
		if eq := strings.Index(body, "="); inSection && eq >= 0 && strings.ToLower(strings.TrimSpace(body[:eq])) == want {
			if !found {
				was = raw
			}
			found = true
			if line != "" {
				kept = append(kept, line)
			}
			continue
		}
		kept = append(kept, raw)
	}
	lines = kept
	if !found && line != "" {
		if headerAt >= 0 {
			rest := append([]string{line}, lines[headerAt+1:]...)
			lines = append(lines[:headerAt+1:headerAt+1], rest...)
		} else {
			if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
				lines = append(lines, "")
			}
			lines = append(lines, header, line)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", false, err
	}
	return was, os.IsNotExist(readErr), os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}
