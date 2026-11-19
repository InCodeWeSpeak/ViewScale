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
	s, err := v.sessionOf(a.Name, 60*time.Second)
	if err != nil || !strings.HasPrefix(strings.ToLower(s.name), "rdp-tcp") {
		logs, _ := exec.Command(engine, "logs", r.name).CombinedOutput()
		r.close()
		if err == nil {
			err = fmt.Errorf("%s is signed in on %s, not over RDP", a.Name, s.name)
		}
		return nil, fmt.Errorf("%v; xfreerdp said %s", err, tail(string(logs), 300))
	}
	r.session = s.id
	if err := v.desktopUp(s.id, 90*time.Second); err != nil {
		r.close()
		return nil, err
	}
	return r, nil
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
