//go:build linux

package host

import (
	"context"
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// A Device installed for the whole computer runs as root with no session of its
// own, so it drives whatever session is live on the seat rather than one it is
// signed in to. On Xorg that session is reachable from outside: the X server for
// the GDM greeter and the one for a signed-in desktop are both processes root can
// find, each started with the virtual terminal it draws on and the -auth file a
// client needs to connect. Resolving the active one lets the same X capture and
// XTEST path a temporary session uses point at the login screen, then at the
// desktop the moment someone signs in.
//
// Wayland gives its screen to no such client (Mutter exposes RemoteDesktop and
// ScreenCast only on the session's own bus, and a wlroots compositor its
// screencopy only on the session's own socket). A signed-in Wayland session is
// reached from inside it instead, through the copy the service starts there
// (helper); a Wayland sign-in screen is not reached at all, which is
// why a console Device wants the computer on Xorg -- GDM's WaylandEnable=false.

// SystemService reports whether this Device runs for the whole computer, as
// root, rather than as a signed-in person. Only there is the console path --
// following the seat's active session -- taken.

// ActiveX11 finds the X server on the seat's active virtual terminal and returns
// the display it serves and the authority file a client needs to reach it. Both
// the greeter's server and a signed-in Xorg session carry `vtN` and `-auth
// <file>` on their command line; the display number is read from the socket the
// server holds open, because modern GDM lets the server pick it over -displayfd
// rather than passing `:N`.
func ActiveX11() (display, xauth string, err error) {
	vt, err := activeVT()
	if err != nil {
		return "", "", err
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return "", "", err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		args := procCmdline(e.Name())
		if len(args) == 0 || !isXorg(args[0]) {
			continue
		}
		d, a, onVT := parseXorgArgs(args)
		if !onVT(vt) || !seatsXorg(e.Name()) {
			continue
		}
		if a == "" {
			return "", "", errors.New("the active X server has no -auth file")
		}
		if d == "" {
			if d = displayForXorg(e.Name()); d == "" {
				return "", "", errors.New("could not tell which display the active X server serves")
			}
		}
		return d, a, nil
	}
	if !HasX11() {
		return "", "", errors.New("the seat is on Wayland, and a Wayland sign-in screen is reached by nothing outside it")
	}
	if xorgAtNextBoot() {
		return "", "", errors.New("reboot required: the computer is set up for Xorg, which it switches to at its next boot")
	}
	return "", "", errors.New("the computer is on Wayland, which console sharing cannot reach; install for the whole computer to switch it to Xorg, then reboot")
}

// xorgAtNextBoot is whether GDM is set to Xorg, as an install for the whole
// computer sets it, while the seat's active session is still on Wayland: the
// switch waits for a reboot. A seat between sessions, as at a sign-out, is
// not that.
func xorgAtNextBoot() bool {
	session := LoginctlValue("show-seat", "seat0", "ActiveSession")
	if session == "" || LoginctlValue("show-session", session, "Type") != "wayland" {
		return false
	}
	for _, p := range []string{"/etc/gdm3/daemon.conf", "/etc/gdm3/custom.conf", "/etc/gdm/custom.conf"} {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.ReplaceAll(strings.TrimSpace(line), " ", "") == "WaylandEnable=false" {
				return true
			}
		}
	}
	return false
}

// seatsXorg is whether a process calling itself Xorg on the active virtual
// terminal is one the seat started: it runs as root, as a setuid or
// display-manager server does, or as the account of the seat's active session,
// the greeter's own included, as a rootless one does. Any account can start a
// program by that name with those arguments, and the screen and the keys of
// the seat would then be its.
func seatsXorg(pid string) bool {
	info, err := os.Stat("/proc/" + pid)
	if err != nil {
		return false
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	if owner.Uid == 0 {
		return true
	}
	session := LoginctlValue("show-seat", "seat0", "ActiveSession")
	if session == "" {
		return false
	}
	return LoginctlValue("show-session", session, "User") == strconv.FormatUint(uint64(owner.Uid), 10)
}

// Notifying is whether a notification is being raised now.
var Notifying atomic.Bool

// seatCallLimit is the longest one loginctl, runuser or gdbus call on the way
// to the seat may take.
const seatCallLimit = 5 * time.Second

// Limited is a program that is ended, with everything it started, once
// seatCallLimit has passed.
func Limited(name string, args ...string) (*exec.Cmd, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), seatCallLimit)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// A program that left the group and kept a pipe open does not hold Wait.
	cmd.WaitDelay = time.Second
	return cmd, cancel
}

// ErrNobodyOnSeat is why a program for the person on the seat did not start:
// nobody is signed in, or only the login screen is up.
var ErrNobodyOnSeat = wire.ErrNobodySignedIn

// seatEnv is what a program run as the person on the seat is given of their
// session beyond its runtime directory.
type seatEnv int

const (
	// Their session bus.
	SeatBus seatEnv = 1 << iota
	// Their display: the X server on the seat's virtual terminal, and the socket
	// their Wayland compositor listens on where they have one.
	SeatDisplay
)

// SeatCommand is a program run as whoever is signed in on the seat, and the
// account that is. The computer's Device runs as root with no session of its
// own, so the program runs through runuser as them, given their runtime
// directory and what extra names of their session.
func SeatCommand(extra seatEnv, name string, args ...string) (*exec.Cmd, string, error) {
	uid, account := ActiveSeatUser()
	if uid == "" {
		return nil, "", ErrNobodyOnSeat
	}
	return exec.Command("runuser", SeatLine(uid, account, extra, name, args...)...), account, nil
}

// SeatLine is what SeatCommand hands runuser.
func SeatLine(uid, account string, extra seatEnv, name string, args ...string) []string {
	return RunAs(account, SeatEnvironment(uid, extra), name, args...)
}

// RunAs is runuser's line for a program run as account, with env in front of
// it.
func RunAs(account string, env []string, name string, args ...string) []string {
	line := append([]string{"-u", account, "--", "env"}, env...)
	return append(append(line, name), args...)
}

// SeatEnvironment is what a program run as the person on the seat is given of
// their session: their runtime directory, and what extra names.
func SeatEnvironment(uid string, extra seatEnv) []string {
	env := []string{"XDG_RUNTIME_DIR=/run/user/" + uid}
	if extra&SeatBus != 0 {
		env = append(env, "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/"+uid+"/bus")
	}
	if extra&SeatDisplay != 0 {
		if display, xauth, err := ActiveX11(); err == nil {
			env = append(env, "DISPLAY="+display, "XAUTHORITY="+xauth)
		}
		if socket := seatWayland(uid); socket != "" {
			env = append(env, "WAYLAND_DISPLAY="+socket)
		}
	}
	return env
}

// seatWayland is the socket a Wayland compositor of the account's listens on,
// in their runtime directory, or "" for none. Which one is the compositor's to
// pick -- GNOME's Mutter takes wayland-0, Hyprland wayland-1 -- so whichever
// is bound now is taken, the lowest first: a compositor that went leaves its
// socket file behind, and a nested one started later takes a higher number.
func seatWayland(uid string) string {
	dir := "/run/user/" + uid
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	// Read only once there is a socket to look for: a text console is looked at
	// every couple of seconds for as long as somebody sits at it.
	var bound map[string]bool
	return LowestWayland(names, func(name string) bool {
		if bound == nil {
			bound = boundSockets()
		}
		return bound[dir+"/"+name]
	})
}

// LowestWayland is the lowest-numbered wayland-N among names that is bound.
func LowestWayland(names []string, bound func(name string) bool) string {
	found, lowest := "", -1
	for _, name := range names {
		n, ok := strings.CutPrefix(name, "wayland-")
		if !ok || !allDigits(n) || !bound(name) {
			continue
		}
		if at, err := strconv.Atoi(n); err == nil && (lowest < 0 || at < lowest) {
			found, lowest = name, at
		}
	}
	return found
}

// boundSockets is the path of every Unix socket something holds bound, from
// /proc/net/unix.
func boundSockets() map[string]bool {
	bound := map[string]bool{}
	data, err := os.ReadFile("/proc/net/unix")
	if err != nil {
		return bound
	}
	for _, line := range strings.Split(string(data), "\n") {
		if fields := strings.Fields(line); len(fields) >= 8 && strings.HasPrefix(fields[7], "/") {
			bound[fields[7]] = true
		}
	}
	return bound
}

// ActiveSeatUser is the uid and name of the person signed in on seat0, or empty
// when it is the greeter or nobody.
func ActiveSeatUser() (uid, name string) {
	session := LoginctlValue("show-seat", "seat0", "ActiveSession")
	if session == "" {
		return "", ""
	}
	name = LoginctlValue("show-session", session, "Name")
	uid = LoginctlValue("show-session", session, "User")
	if !SeatPerson(session, uid) {
		return "", ""
	}
	return uid, name
}

// SeatPerson is whether a session on the seat, run as uid, is a person's --
// root's desktop included -- and never the greeter's, which logind tells by
// its class whatever the display manager names its account (gdm, Debian-gdm,
// GDM 50's gdm-greeter, lightdm).
func SeatPerson(session, uid string) bool {
	if uid == "" {
		return false
	}
	return LoginctlValue("show-session", session, "Class") == "user"
}

// HasX11 is a desktop that can run an Xorg session at all. GNOME 50 -- Ubuntu
// 26.04 -- has none: no Xorg, and no X session to sign in to.
func HasX11() bool {
	sessions, _ := filepath.Glob("/usr/share/xsessions/*.desktop")
	_, err := exec.LookPath("Xorg")
	return err == nil && len(sessions) > 0
}

func LoginctlValue(command, arg, property string) string {
	cmd, cancel := Limited("loginctl", command, arg, "-p", property, "--value")
	defer cancel()
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// CurrentVT is the active virtual terminal, or "" if it cannot be read. A
// capture or an injector opened on one VT compares against this to notice the
// seat switching to another session -- a sign-in, a sign-out, a lock -- even
// while the server it was on lingers and its own connection still answers.
func CurrentVT() string {
	vt, _ := activeVT()
	return vt
}

// activeVT is the virtual terminal the seat is showing, as the number in "ttyN".
func activeVT() (string, error) {
	raw, err := os.ReadFile("/sys/class/tty/tty0/active")
	if err != nil {
		return "", err
	}
	vt := strings.TrimPrefix(strings.TrimSpace(string(raw)), "tty")
	if vt == "" {
		return "", errors.New("no active virtual terminal")
	}
	return vt, nil
}

// procCmdline reads a process's argument vector, dropping the empty field the
// trailing NUL leaves.
func procCmdline(pid string) []string {
	raw, err := os.ReadFile("/proc/" + pid + "/cmdline")
	if err != nil {
		return nil
	}
	var args []string
	for _, p := range strings.Split(string(raw), "\x00") {
		if p != "" {
			args = append(args, p)
		}
	}
	return args
}

func isXorg(path string) bool {
	switch filepath.Base(path) {
	case "Xorg", "X":
		return true
	}
	return false
}

// parseXorgArgs pulls the display and the -auth file out of an Xorg command line,
// and returns a test for whether the server is on a given VT. The display may be
// absent when GDM used -displayfd.
func parseXorgArgs(args []string) (display, xauth string, onVT func(vt string) bool) {
	vt := ""
	for i, a := range args {
		switch {
		case a == "-auth" && i+1 < len(args):
			xauth = args[i+1]
		case strings.HasPrefix(a, "vt"):
			vt = strings.TrimPrefix(a, "vt")
		case len(a) >= 2 && a[0] == ':' && allDigits(a[1:]):
			display = a
		}
	}
	return display, xauth, func(want string) bool { return vt != "" && vt == want }
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// displayForXorg reads the display an Xorg process serves from the X socket it
// holds open, for when the number was not on the command line (GDM's -displayfd).
// A socket shows in /proc/<pid>/fd only as "socket:[inode]", so the inode is
// matched against /proc/net/unix to recover the /tmp/.X11-unix/XN path it is
// bound to; the abstract form carries a leading '@'.
func displayForXorg(pid string) string {
	inodes := socketInodes(pid)
	if len(inodes) == 0 {
		return ""
	}
	data, err := os.ReadFile("/proc/net/unix")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 8 || !inodes[fields[6]] {
			continue
		}
		path := strings.TrimPrefix(fields[7], "@")
		if n, ok := strings.CutPrefix(path, "/tmp/.X11-unix/X"); ok && allDigits(n) {
			return ":" + n
		}
	}
	return ""
}

// socketInodes is the set of socket inode numbers a process holds open, read
// from the "socket:[inode]" links in its fd directory.
func socketInodes(pid string) map[string]bool {
	fds, err := os.ReadDir("/proc/" + pid + "/fd")
	if err != nil {
		return nil
	}
	inodes := map[string]bool{}
	for _, fd := range fds {
		target, err := os.Readlink("/proc/" + pid + "/fd/" + fd.Name())
		if err != nil {
			continue
		}
		if n, ok := strings.CutPrefix(target, "socket:["); ok {
			inodes[strings.TrimSuffix(n, "]")] = true
		}
	}
	return inodes
}

// HasDisplay is a desktop this process can draw on.
func HasDisplay() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}
