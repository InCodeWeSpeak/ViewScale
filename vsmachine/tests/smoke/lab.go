package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
)

// The lab is the VMs the full tier runs against, read from a JSON file kept
// outside the repository (lab.example.json shows its shape). Secrets -- the
// Windows accounts' passwords, the smoke account's -- are never in it: they
// come from the environment, or from an env file beside it, and are never
// printed.

// vm is one lab VM.
type vm struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	SSHUser string `json:"ssh_user"`
	// linux or windows, amd64 or arm64.
	OS   string `json:"os"`
	Arch string `json:"arch"`
	// Whether somebody's desktop is there to see; false is headless.
	Desktop bool `json:"desktop"`
	// The Device on the app server: by id when given, otherwise by the
	// hostname, which is otherwise read from the VM over ssh.
	DeviceID string `json:"device_id"`
	Hostname string `json:"hostname"`
	// What the VM offers, which decides the checks that apply: rdp,
	// multi-session, uac, sudo, gnome, jump-device-host.
	Capabilities []string `json:"capabilities"`
	// The accounts on it besides the ssh user.
	Accounts []labAccount `json:"accounts"`
}

type labAccount struct {
	Name  string `json:"name"`
	Admin bool   `json:"admin"`
	// The env key holding its password, where one is needed (RDP).
	PasswordEnv string `json:"password_env"`
}

type labFile struct {
	SSHKey string `json:"ssh_key"`
	VMs    []vm   `json:"vms"`
}

// has is whether the VM offers a capability.
func (v *vm) has(capability string) bool { return slices.Contains(v.Capabilities, capability) }

func (v *vm) windows() bool { return v.OS == "windows" }

// home reads ~ as this account's home folder.
func home(path string) string {
	if rest, ok := strings.CutPrefix(path, "~"); ok {
		dir, _ := os.UserHomeDir()
		return filepath.Join(dir, rest)
	}
	return path
}

func readLab(path string) (*labFile, error) {
	raw, err := os.ReadFile(home(path))
	if err != nil {
		return nil, err
	}
	var lab labFile
	if err := json.Unmarshal(raw, &lab); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	for i, v := range lab.VMs {
		if v.Name == "" || v.Address == "" || v.SSHUser == "" || (v.OS != "linux" && v.OS != "windows") {
			return nil, fmt.Errorf("%s: VM %d needs name, address, ssh_user and os (linux or windows)", path, i)
		}
	}
	return &lab, nil
}

// envFile is the secrets file's keys and values, read once. A missing file is
// no secrets, not an error.
var envFile map[string]string

func loadEnv(path string) {
	envFile = map[string]string{}
	f, err := os.Open(home(path))
	if err != nil {
		return
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		if ok {
			envFile[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
}

// secretOf is a secret by its key: the environment first, then the env file.
func secretOf(key string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return envFile[key]
}

// ---- ssh ----

var sshKey string

// ssh runs one command on the VM and answers what it printed.
func (v *vm) ssh(command string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", "-i", home(sshKey), "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes",
		"-o", "ConnectTimeout=15", "-o", "LogLevel=ERROR", "-o", "StrictHostKeyChecking=accept-new",
		v.SSHUser+"@"+v.Address, command)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("ssh %s: %v: %s", v.Name, err, tail(stderr.String()+stdout.String(), 300))
	}
	return strings.ReplaceAll(stdout.String(), "\r", ""), nil
}

// powershell runs a PowerShell script on a Windows VM, sent encoded so no
// quoting is lost on the way.
func (v *vm) powershell(script string) (string, error) {
	var le []byte
	for _, u := range utf16.Encode([]rune(script)) {
		le = append(le, byte(u), byte(u>>8))
	}
	encoded := base64.StdEncoding.EncodeToString(le)
	// Windows' command line stops at 8191 characters: a longer script is
	// copied over as a file, which deletes itself once it has started.
	if len(encoded) < 7000 {
		return v.ssh("powershell -NoProfile -NonInteractive -EncodedCommand " + encoded)
	}
	return v.powershellFile(script)
}

// powershellFile runs script from a file copied to the VM.
func (v *vm) powershellFile(script string) (string, error) {
	local, err := os.CreateTemp("", "smoke-*.ps1")
	if err != nil {
		return "", err
	}
	defer os.Remove(local.Name())
	// A byte-order mark, so PowerShell reads the file as UTF-8.
	local.WriteString("\ufeffRemove-Item -LiteralPath $PSCommandPath\r\n" + script)
	local.Close()
	remote := `C:\Windows\Temp\` + filepath.Base(local.Name())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cp := exec.CommandContext(ctx, "scp", "-q", "-i", home(sshKey), "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes",
		"-o", "ConnectTimeout=15", "-o", "LogLevel=ERROR", "-o", "StrictHostKeyChecking=accept-new",
		local.Name(), v.SSHUser+"@"+v.Address+":"+strings.ReplaceAll(remote, `\`, "/"))
	if out, err := cp.CombinedOutput(); err != nil {
		return "", fmt.Errorf("scp %s: %v: %s", v.Name, err, tail(string(out), 300))
	}
	return v.ssh("powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File " + remote)
}

// shell runs a line in the VM's own shell: PowerShell on Windows, sh elsewhere.
func (v *vm) shell(line string) (string, error) {
	if v.windows() {
		return v.powershell(line)
	}
	return v.ssh(line)
}

// service is the Device's service on the VM, vsmachine-<device id>, read
// over ssh: the one installed there, whatever the app server says. A computer
// can hold several installs, each its own service, so with id given it is
// that Device's; without, the first there is.
func (v *vm) service(id string) (string, error) {
	pattern := "vsmachine-*"
	if id != "" {
		pattern = "vsmachine-" + id
	}
	var out string
	var err error
	if v.windows() {
		out, err = v.powershell(`(Get-Service '` + pattern + `' -ErrorAction SilentlyContinue | Select-Object -First 1).Name`)
	} else {
		// The unit's suffix too: systemd 257 matches a pattern against the
		// whole unit name.
		out, err = v.ssh(`systemctl list-units --all --plain --no-legend '` + pattern + `.service' | awk '{print $1}' | head -n1`)
	}
	if err != nil {
		return "", err
	}
	name := strings.TrimSuffix(strings.TrimSpace(out), ".service")
	if !regexp.MustCompile(`^vsmachine-mch_\w+$`).MatchString(name) {
		if id != "" {
			return "", fmt.Errorf("service vsmachine-%s not installed", id)
		}
		return "", skip("no vsmachine service installed")
	}
	return name, nil
}
