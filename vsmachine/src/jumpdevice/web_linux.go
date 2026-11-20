package jumpdevice

import (
	"context"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var browserNames = []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "microsoft-edge"}

// One attempt to install at a time, and none for ten minutes after one failed.
var installing sync.Mutex
var installFailed time.Time

func findBrowser() (string, error) {
	if path, ok := browserOnPath(); ok {
		return path, nil
	}
	installing.Lock()
	defer installing.Unlock()
	if path, ok := browserOnPath(); ok {
		return path, nil
	}
	if time.Since(installFailed) < 10*time.Minute || os.Geteuid() != 0 {
		return "", errNoBrowser
	}
	// From the system's own packages, so it is kept patched with everything else.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	run := func(line ...string) bool {
		cmd := exec.CommandContext(ctx, line[0], line[1:]...)
		cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
		out, err := cmd.CombinedOutput()
		if err != nil {
			// The service's log is where somebody looks for why.
			fmt.Println("Browser not installed: " + strings.Join(line, " ") + ": " + lastLine(out, err))
		}
		return err == nil
	}
	switch {
	case has("apt-get"):
		// A computer installed a while ago knows of no package by that name until
		// its lists are read again.
		_ = run("apt-get", "install", "-y", "--no-install-recommends", "chromium") ||
			(run("apt-get", "update") && run("apt-get", "install", "-y", "--no-install-recommends", "chromium"))
	case has("dnf"):
		run("dnf", "install", "-y", "chromium")
	case has("pacman"):
		run("pacman", "-S", "--noconfirm", "chromium")
	}
	if path, ok := browserOnPath(); ok {
		return path, nil
	}
	installFailed = time.Now()
	return "", errNoBrowser
}

func has(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// lastLine is the last thing a command said, or how it ended.
func lastLine(out []byte, err error) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return last
	}
	return err.Error()
}

func browserOnPath() (string, bool) {
	for _, name := range browserNames {
		if path, err := exec.LookPath(name); err == nil {
			return path, true
		}
	}
	return "", false
}

// nobody is the account with nothing, as its ids.
func nobody() (uint32, uint32, error) {
	u, err := user.Lookup("nobody")
	if err != nil {
		return 0, 0, err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return 0, 0, err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return 0, 0, err
	}
	return uint32(uid), uint32(gid), nil
}

// openToBrowser gives dir to the account the browser runs as. Every folder
// above it that only root may pass through -- the Jump Device's own, the
// jump-devices folder and the Device's, which are made 0700 -- is opened to
// passing through (0711) and nothing more: nobody can reach dir without being
// able to list what else is there, and every file beside it is root's, 0600.
// The first folder up that anybody may pass through already ends it.
func openToBrowser(dir string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	uid, gid, err := nobody()
	if err != nil {
		return err
	}
	for up := filepath.Dir(dir); up != filepath.Dir(up); up = filepath.Dir(up) {
		info, err := os.Stat(up)
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o001 != 0 {
			break
		}
		if err := os.Chmod(up, info.Mode().Perm()|0o011); err != nil {
			return err
		}
	}
	return os.Chown(dir, int(uid), int(gid))
}

// lowerRights starts cmd as nobody, in a group of its own to be ended with,
// and killed if this process dies first. Run by anybody but root, it keeps
// what it has, which is already little.
func lowerRights(cmd *exec.Cmd, dir string) error {
	cmd.Env = []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH")}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if os.Geteuid() != 0 {
		return nil
	}
	uid, gid, err := nobody()
	if err != nil {
		return wire.Failed("browser_not_started", "Browser start", "user nobody not found")
	}
	cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uid, Gid: gid}
	return nil
}

// holdTree is the browser's group, ended by the answer. Pdeathsig ends the
// browser with this process; its renderers go with it.
func holdTree(cmd *exec.Cmd) func() {
	return func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

// EndLeftovers ends every process whose command line names profile: a
// browser an earlier build left running holds it, and the next one started on
// it hands its page over and exits.
func EndLeftovers(profile string) {
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		line, err := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		if err == nil && strings.Contains(string(line), profile) {
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}
