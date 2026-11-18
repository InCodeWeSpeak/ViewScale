package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ---- the lab Devices over ssh ----
//
// The full tier reaches each lab Device's computer over ssh: to read its log,
// and to restart its service.
// Where the install lives is read from the computer, never assumed: the
// service is vsmachine-<device id>, and its copy and data folder are what the
// service and the folder say.

// lab is one lab Device with the computer behind it.
type lab struct {
	device
	target  string
	windows bool
	// The service, the install's own copy, and its data folder.
	service, exe, data string
}

// sshTargets is -ssh: a lab Device's name to the ssh target for it.
func sshTargets() map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(*sshHosts, ",") {
		if name, target, ok := strings.Cut(strings.TrimSpace(pair), "="); ok {
			out[name] = target
		}
	}
	return out
}

// sshKeyPath is -ssh-key with ~ read as this account's home.
func sshKeyPath() string {
	key := *sshKey
	if strings.HasPrefix(key, "~") {
		home, _ := os.UserHomeDir()
		key = filepath.Join(home, key[1:])
	}
	return key
}

// labOf finds where a lab Device's install lives, read only.
func labOf(n device) (*lab, error) {
	target, ok := sshTargets()[n.Name]
	if !ok {
		return nil, skip("no -ssh target for " + n.Name)
	}
	l := &lab{device: n, target: target, windows: n.OS == "windows", service: "vsmachine-" + n.ID}
	if l.windows {
		out, err := l.ssh(`sc qc ` + l.service)
		if err != nil {
			return nil, err
		}
		m := regexp.MustCompile(`BINARY_PATH_NAME\s*:\s*"([^"]+)"`).FindStringSubmatch(out)
		if m == nil {
			return nil, fmt.Errorf("sc qc %s names no program: %.200s", l.service, out)
		}
		l.exe = m[1]
		l.data = `C:\ProgramData\ViewScale\` + n.ID
	} else {
		out, err := l.ssh(`systemctl show -p ExecStart --value ` + l.service)
		if err != nil {
			return nil, err
		}
		m := regexp.MustCompile(`path=(\S+)`).FindStringSubmatch(out)
		if m == nil {
			return nil, fmt.Errorf("%s names no program: %.200s", l.service, out)
		}
		l.exe = m[1]
		l.data = "/var/lib/viewscale/" + n.ID
	}
	// The log has to be there to be read.
	if _, err := l.logCount(); err != nil {
		return nil, fmt.Errorf("the log in %s: %v", l.data, err)
	}
	return l, nil
}

// ssh runs one command on the computer and answers what it printed.
func (l *lab) ssh(command string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", "-i", sshKeyPath(), "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes",
		"-o", "ConnectTimeout=15", "-o", "LogLevel=ERROR", l.target, command)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil {
		return stdout.String(), fmt.Errorf("ssh %s: %v: %.300s", l.target, err, strings.TrimSpace(stderr.String()+stdout.String()))
	}
	return stdout.String(), nil
}

// powershell runs a PowerShell line on the Windows Device.
func (l *lab) powershell(script string) (string, error) {
	return l.ssh(`powershell -NoProfile -NonInteractive -Command "` + strings.ReplaceAll(script, `"`, `\"`) + `"`)
}

// logCount is how many lines the Device's log holds.
func (l *lab) logCount() (int, error) {
	var out string
	var err error
	if l.windows {
		out, err = l.powershell(`(Get-Content -LiteralPath '` + l.data + `\audit.log').Count`)
	} else {
		out, err = l.ssh(`sudo cat ` + l.data + `/audit.log | wc -l`)
	}
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}

// logSince is every line the log gained after the first count lines, each as
// [time, who, what].
func (l *lab) logSince(count int) ([][3]string, error) {
	var out string
	var err error
	if l.windows {
		out, err = l.powershell(fmt.Sprintf(`Get-Content -LiteralPath '%s\audit.log' -Encoding UTF8 | Select-Object -Skip %d`, l.data, count))
	} else {
		out, err = l.ssh(fmt.Sprintf(`sudo tail -n +%d %s/audit.log`, count+1, l.data))
	}
	if err != nil {
		return nil, err
	}
	var lines [][3]string
	for _, raw := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if raw == "" {
			continue
		}
		parts := strings.SplitN(raw, "\t", 3)
		for len(parts) < 3 {
			parts = append(parts, "")
		}
		lines = append(lines, [3]string{parts[0], parts[1], parts[2]})
	}
	return lines, nil
}

// logged is whether the log gained a line from who saying what, and how many.
func countLines(lines [][3]string, who, what string) int {
	n := 0
	for _, l := range lines {
		if (who == "" || isWho(l[1], who)) && strings.Contains(l[2], what) {
			n++
		}
	}
	return n
}

// isWho is whether a log line's who is this one. An account is written by its
// name beside its address, "Kevin Duarte <kevin@example.com>", and by its
// address alone when it has no name; its agent adds " (agent)" either way.
func isWho(field, who string) bool {
	if field == who {
		return true
	}
	if base, agent := strings.CutSuffix(who, " (agent)"); agent {
		return strings.HasSuffix(field, " <"+base+"> (agent)")
	}
	return strings.HasSuffix(field, " <"+who+">")
}

// restart restarts the Device's service.
func (l *lab) restart() error {
	var err error
	if l.windows {
		_, err = l.powershell("Restart-Service -Name " + l.service + " -Force")
	} else {
		_, err = l.ssh("sudo systemctl restart " + l.service)
	}
	return err
}

// processes counts the programs called name running with marker in their
// command line. The pattern on Linux is written so that it does not match the
// shell running it.
func (l *lab) processes(name, marker string) (int, error) {
	var out string
	var err error
	if l.windows {
		out, err = l.powershell(`@(Get-CimInstance Win32_Process -Filter "Name='` + name + `'" | Where-Object { $_.CommandLine -like '*` + marker + `*' }).Count`)
	} else {
		out, err = l.ssh(`pgrep -c -f '[` + marker[:1] + `]` + marker[1:] + `' || true`)
	}
	if err != nil {
		return 0, err
	}
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	return n, nil
}
