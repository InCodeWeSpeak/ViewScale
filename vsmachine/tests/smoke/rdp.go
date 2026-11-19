package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/tests/xvfb"
)

// RDP sessions are opened by xfreerdp in a container of their own, drawing
// on an Xvfb inside it: this computer needs no RDP client, and nothing the
// session draws reaches its desktop. The image is tests/xvfb's.

// rdp is one RDP session to a Windows VM, as one account, at one size.
type rdp struct {
	v       *vm
	account string
	engine  string
	name    string
	w, h    int
	// The session's id on the VM.
	session int
}

// rdpClient is the container engine RDP runs under, once its image is built,
// or why there is none.
func rdpClient() (string, error) {
	engine := xvfb.Engine()
	if engine == "" {
		return "", skip("no podman or docker on this computer to run xfreerdp in")
	}
	if err := xvfb.Build(engine); err != nil {
		return "", fmt.Errorf("the RDP image did not build: %v", err)
	}
	return engine, nil
}

// labAccountOf is the lab file's account of that name on the VM.
func (v *vm) labAccountOf(name string) (labAccount, error) {
	for _, a := range v.Accounts {
		if strings.EqualFold(a.Name, name) {
			if a.PasswordEnv == "" || secretOf(a.PasswordEnv) == "" {
				return a, skip("no password for " + name + " in the environment or the env file")
			}
			return a, nil
		}
	}
	return labAccount{}, skip("lab: no account " + name)
}

// openRDP signs account in to the VM over RDP at w by h and waits until its
// desktop is up. The password goes from the env file into the container's
// environment, never onto a command line here.
func openRDP(v *vm, account string, w, h int) (*rdp, error) {
	a, err := v.labAccountOf(account)
	if err != nil {
		return nil, err
	}
	engine, err := rdpClient()
	if err != nil {
		return nil, err
	}
	r := &rdp{v: v, account: a.Name, engine: engine, name: "smoke-rdp-" + lower(8), w: w, h: h}
	size := fmt.Sprintf("%dx%d", w, h)
	cmd := exec.Command(engine, "run", "-d", "--name", r.name, "-e", "SMOKE_RDP_PASSWORD", xvfb.Image, "sh", "-c",
		`Xvfb :1 -screen 0 `+size+`x24 -nolisten tcp & sleep 1; `+
			`exec env DISPLAY=:1 xfreerdp3 /v:`+v.Address+` /u:"$0" /p:"$SMOKE_RDP_PASSWORD" /cert:ignore /size:`+size+
			` -grab-keyboard /log-level:ERROR`, a.Name)
	cmd.Env = append(os.Environ(), "SMOKE_RDP_PASSWORD="+secretOf(a.PasswordEnv))
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("starting xfreerdp: %v: %s", err, tail(string(out), 200))
	}
	s, err := v.sessionWhere(a.Name, "rdp-tcp", 60*time.Second)
	if err != nil {
		logs, _ := exec.Command(engine, "logs", r.name).CombinedOutput()
		r.close()
		return nil, fmt.Errorf("%v; xfreerdp said %s", err, rdpWhy(string(logs)))
	}
	r.session = s.id
	if err := v.desktopUp(s.id, 90*time.Second); err != nil {
		r.close()
		return nil, err
	}
	return r, nil
}

// sessionHost is whether the VM has the Remote Desktop Session Host role.
// Without it Windows Server takes two sessions at once, the console's among
// them: a third sign-in waits at session arbitration to disconnect one, and
// is signed out when nobody answers.
func (v *vm) sessionHost() bool {
	out, _ := v.powershell(`(Get-WindowsFeature RDS-RD-Server).InstallState`)
	return strings.TrimSpace(out) == "Installed"
}

// close ends the client and signs the account out of the session it left, so
// the next run starts from nobody signed in over RDP.
func (r *rdp) close() {
	exec.Command(r.engine, "rm", "-f", r.name).Run()
	if r.session > 0 {
		r.v.ssh(fmt.Sprintf("logoff %d", r.session))
		r.session = 0
	}
}

// alive is whether the client still runs.
func (r *rdp) alive() error {
	out, err := exec.Command(r.engine, "inspect", "-f", "{{.State.Running}}", r.name).Output()
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		return errors.New("xfreerdp is no longer running")
	}
	return nil
}

// detach ends the client and leaves the session as it is: one moved to the
// console goes on there.
func (r *rdp) detach() {
	exec.Command(r.engine, "rm", "-f", r.name).Run()
	r.session = 0
}

// consoleSignIn puts account's session on the VM's console, signed in and
// unlocked, without the console's own keyboard: it signs in over RDP, which
// takes over a session left locked or disconnected, and SYSTEM moves that
// session to the console with tscon.
func (v *vm) consoleSignIn(account string) error {
	r, err := openRDP(v, account, 1280, 800)
	if err != nil {
		return err
	}
	defer r.detach()
	id := r.session
	// Moved only once the sign-in over RDP is through: until then the session
	// is still at its own sign-in screen.
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
		out, _ := v.powershell(fmt.Sprintf(`@(Get-Process LogonUI -ErrorAction SilentlyContinue | Where-Object SessionId -eq %d).Count`, id))
		if strings.TrimSpace(out) == "0" {
			break
		}
	}
	var list []winSession
	for try := 0; try < 3; try++ {
		said, err := v.asSystem(fmt.Sprintf("tscon %d /dest:console", id))
		if err != nil {
			return err
		}
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
			list, _ = v.sessions()
			for _, s := range list {
				if s.user == strings.ToLower(account) && s.active && strings.EqualFold(s.name, "console") {
					return v.desktopUp(s.id, 60*time.Second)
				}
			}
		}
		_ = said
	}
	return fmt.Errorf("%s's session %d is not on the console after tscon: %v", account, id, list)
}

// rdpWhy is the line of xfreerdp's log that says why it did not connect,
// past its Kerberos warnings, or its last words.
func rdpWhy(logs string) string {
	lines := strings.Split(strings.TrimSpace(logs), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := lines[i]; strings.Contains(l, "ERRCONNECT") || strings.Contains(l, "LOGON") || strings.Contains(l, "denied") || strings.Contains(l, "freerdp_connect") {
			return tail(l, 300)
		}
	}
	return tail(logs, 300)
}
