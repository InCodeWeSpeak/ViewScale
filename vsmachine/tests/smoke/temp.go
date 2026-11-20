package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// A temporary session started on a lab VM the way a person there starts one:
// the Device's own program run with a temporary code, consent given at the
// computer. On Linux it runs in a terminal of its own over ssh, where the
// consent and every approval are typed; on Windows it runs in an account's
// own session, where they are buttons on its window.

// temp is one temporary session and its Device.
type temp struct {
	x       *target
	account string
	// The Device the session joined as.
	id string
	// Linux: ssh holding the session's terminal, and what that terminal shows.
	cmd   *exec.Cmd
	stdin io.WriteCloser
	shown *syncBuffer
	exit  chan error
	// The folder the program was copied to, and on Windows the task that
	// started it.
	dir, task string
}

// syncBuffer is a buffer written by one goroutine and read by another.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func (s *syncBuffer) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Len()
}

// program is where the install's own program is on the VM.
func (x *target) program() string {
	if x.v.windows() {
		return `C:\Program Files\ViewScale\` + x.id + `\vsmachine.exe`
	}
	return "/usr/local/lib/viewscale/" + x.id + "/vsmachine"
}

// joinCode issues a code of this kind into the install's Segment on policy,
// cancelled at the end of the run if nothing spent it.
func (x *target) joinCode(kind, policy string) (string, error) {
	segment := x.row["segment_id"]
	if segment == nil {
		return "", errors.New("the install is in no Segment, so a code has nowhere to put its Devices")
	}
	made, err := x.acc.person.want(201, "POST", "/api/join-codes", map[string]any{
		"segment_id": segment, "policy_id": policy, "kind": kind, "label": "smoke-" + x.v.Name})
	if err != nil {
		return "", err
	}
	code := fmt.Sprintf("%.0f", toFloat(made["code"]))
	if code == "0" {
		code = fmt.Sprint(made["code"])
	}
	x.acc.later(func() { x.acc.person.do("DELETE", "/api/join-codes/"+code, nil) })
	return code, nil
}

// startTemp starts a temporary session as account on the code's Policy, gives
// consent at the computer, and waits until its Device is online.
func (x *target) startTemp(account, policy string) (*temp, error) {
	code, err := x.joinCode("temporary", policy)
	if err != nil {
		return nil, err
	}
	t := &temp{x: x, account: account}
	if x.v.windows() {
		err = t.startWindows(code)
	} else {
		err = t.startLinux(code)
	}
	if err != nil {
		t.end()
		return nil, err
	}
	if err := t.found(code, 90*time.Second); err != nil {
		t.end()
		return nil, err
	}
	return t, nil
}

func (t *temp) startLinux(code string) error {
	x := t.x
	t.dir = "/tmp/smoke-" + lower(8)
	if _, err := x.v.ssh(fmt.Sprintf("sudo -n install -d -m 755 %s && sudo -n install -m 755 %s %s/vsmachine", t.dir, x.program(), t.dir)); err != nil {
		return err
	}
	run := fmt.Sprintf("cd /tmp && exec %s/vsmachine --code %s --app-server %s", t.dir, code, server)
	if t.account != x.v.SSHUser {
		run = fmt.Sprintf("cd /tmp && exec sudo -n -u %s -H %s/vsmachine --code %s --app-server %s", t.account, t.dir, code, server)
	}
	t.cmd = exec.Command("ssh", "-tt", "-i", home(sshKey), "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes",
		"-o", "ConnectTimeout=15", "-o", "LogLevel=ERROR", "-o", "ServerAliveInterval=15", x.v.SSHUser+"@"+x.v.Address, run)
	t.shown = &syncBuffer{}
	t.cmd.Stdout, t.cmd.Stderr = t.shown, t.shown
	var err error
	if t.stdin, err = t.cmd.StdinPipe(); err != nil {
		return err
	}
	if err := t.cmd.Start(); err != nil {
		return err
	}
	t.exit = make(chan error, 1)
	go func() { t.exit <- t.cmd.Wait() }()
	if err := t.sees("Allow remote access to this computer?", 0, 60*time.Second); err != nil {
		return err
	}
	return t.type_("y")
}

func (t *temp) startWindows(code string) error {
	x := t.x
	// As a person starts one: join.ps1 run in their own session, which
	// downloads the program into their own folder and starts it.
	t.dir = `C:\Users\` + t.account + `\AppData\Local\ViewScale`
	out, err := x.v.inSession(t.account, fmt.Sprintf(`$env:VSMACHINE_CODE = %s; $env:VSMACHINE_APP_SERVER = %s
curl.exe -fsSLk %s | Out-String | Invoke-Expression`, psQuote(code), psQuote(server), psQuote(server+"/api/daemon/downloads/join.ps1")), 90*time.Second)
	if err != nil {
		return fmt.Errorf("join.ps1: %v: %s", err, tail(out, 200))
	}
	if err := x.v.press(t.account, "Allow", 60*time.Second); err != nil {
		if why := x.v.quarantined(x.id); why != "" {
			return fmt.Errorf("%v; %s", err, why)
		}
		return err
	}
	return nil
}

// found waits for the session's Device: the newest session on this VM's
// hostname joined since the code was issued, online.
func (t *temp) found(code string, wait time.Duration) error {
	x := t.x
	for deadline := time.Now().Add(wait); ; time.Sleep(2 * time.Second) {
		rows, err := x.acc.person.list("/api/devices?session=true&archived_at=&q="+url.QueryEscape(x.v.Hostname), "devices")
		if err == nil {
			for _, r := range rows {
				// Told by the code it joined with: this computer's clock and the
				// app server's need not agree on when it did.
				if fmt.Sprintf("%.0f", toFloat(r["join_code"])) == code && online(r) {
					t.id = fmt.Sprint(r["id"])
					return nil
				}
			}
		}
		if t.exit != nil {
			select {
			case err := <-t.exit:
				t.exit <- err
				return fmt.Errorf("the session ended before it joined: %v: %s", err, tail(t.shown.String(), 300))
			default:
			}
		}
		if time.Now().After(deadline) {
			said := ""
			if t.shown != nil {
				said = ": " + tail(t.shown.String(), 300)
			}
			return fmt.Errorf("no temporary session from %s online within %v%s", x.v.Hostname, wait, said)
		}
	}
}

// open is a channel to the session's Device, as the person who issued its
// code.
func (t *temp) open(use func(*channel) error) error {
	return t.x.acc.person.openDevice(t.id, use)
}

// mark is how much the session's terminal has shown, for sees to look past.
func (t *temp) mark() int {
	if t.shown == nil {
		return 0
	}
	return t.shown.Len()
}

// sees waits until the session's terminal shows text past from.
func (t *temp) sees(text string, from int, wait time.Duration) error {
	for deadline := time.Now().Add(wait); ; time.Sleep(200 * time.Millisecond) {
		if strings.Contains(t.shown.String()[from:], text) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the session's terminal did not show %q within %v: %s", text, wait, tail(t.shown.String()[from:], 300))
		}
	}
}

// type_ types a line at the session's terminal.
func (t *temp) type_(line string) error {
	_, err := io.WriteString(t.stdin, line+"\r")
	return err
}

// answer answers the question the session puts at the computer: question is
// how it opens on a Linux terminal, key the key typed there, and label the
// button pressed on Windows. It waits for the question to be shown.
func (t *temp) answer(from int, question, key, label string) error {
	if t.x.v.windows() {
		return t.x.v.press(t.account, label, 45*time.Second)
	}
	if err := t.sees(question, from, 45*time.Second); err != nil {
		return err
	}
	return t.type_(key)
}

// asked runs do, which waits on a question at the computer, answers that
// question as answer says, and answers what do did.
func (t *temp) asked(do func() error, question, key, label string) error {
	from := t.mark()
	done := make(chan error, 1)
	go func() { done <- do() }()
	if err := t.answer(from, question, key, label); err != nil {
		select {
		case got := <-done:
			return fmt.Errorf("%v; the call answered %v", err, got)
		case <-time.After(70 * time.Second):
			return err
		}
	}
	select {
	case err := <-done:
		return err
	case <-time.After(90 * time.Second):
		return errors.New("no answer 90s after the question was answered")
	}
}

// end ends the session as its Connect page's End session does, and waits for
// the program to be gone from the computer. It answers what was left.
func (t *temp) end() error {
	x := t.x
	var why []string
	if t.id != "" {
		if _, err := x.acc.person.want(204, "PATCH", "/api/devices/"+t.id, map[string]any{"archived": true}); err != nil {
			why = append(why, err.Error())
		}
	}
	if err := t.gone(60 * time.Second); err != nil {
		why = append(why, err.Error())
	}
	// Ending archives the Device. An archived Device keeps its Policy, which
	// the run could then not delete at the end, so it is deleted too.
	if t.id != "" {
		rows, err := x.acc.person.list("/api/devices?id="+t.id, "devices")
		if err != nil || len(rows) != 1 {
			why = append(why, fmt.Sprintf("%s does not read after it ended: %v", t.id, err))
		} else if rows[0]["archived_at"] == nil {
			why = append(why, t.id+" is not archived after it ended")
		}
		if err := x.acc.deleteDevice(t.id); err != nil {
			why = append(why, err.Error())
		}
	}
	if t.task != "" {
		x.v.endTask(t.task)
	}
	if t.dir != "" && !x.v.windows() {
		x.v.ssh("sudo -n rm -rf " + t.dir)
	}
	if len(why) > 0 {
		return errors.New(strings.Join(why, "; "))
	}
	return nil
}

// gone waits until the session's program no longer runs.
func (t *temp) gone(wait time.Duration) error {
	x := t.x
	if t.cmd != nil {
		select {
		case err := <-t.exit:
			t.exit <- err
			return nil
		case <-time.After(wait):
			t.cmd.Process.Kill()
			return fmt.Errorf("the session's program still ran %v after it was ended", wait)
		}
	}
	if t.dir == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	for ctx.Err() == nil {
		out, err := x.v.powershell(fmt.Sprintf(`@(Get-Process vsmachine -ErrorAction SilentlyContinue | Where-Object Path -like %s).Count`, psQuote(t.dir+`\*`)))
		if err == nil && strings.TrimSpace(out) == "0" {
			return nil
		}
		time.Sleep(2 * time.Second)
	}
	x.v.powershell(fmt.Sprintf(`Get-Process vsmachine -ErrorAction SilentlyContinue | Where-Object Path -like %s | Stop-Process -Force`, psQuote(t.dir+`\*`)))
	return fmt.Errorf("the session's program still ran %v after it was ended", wait)
}
