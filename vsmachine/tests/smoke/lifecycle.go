package main

import (
	"errors"
	"fmt"
	"image"
	"net/url"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// ---- Lifecycle: the steps that change the install ----

// The VM's own install is never touched: a second install is made beside it
// with a permanent code, as a fleet is seated, rebooted with it, and removed
// again, so each VM ends the run installed and online as it started.

// refresh reads the install's row again.
func (x *target) refresh() error {
	rows, err := x.acc.person.list("/api/devices?id="+url.QueryEscape(x.id), "devices")
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return fmt.Errorf("%s is not listed", x.id)
	}
	x.row, x.online = rows[0], online(rows[0])
	return nil
}

// onlineWithin waits until a Device is online.
func (x *target) onlineWithin(id string, wait time.Duration) error {
	var last map[string]any
	for deadline := time.Now().Add(wait); ; time.Sleep(3 * time.Second) {
		rows, err := x.acc.person.list("/api/devices?id="+url.QueryEscape(id), "devices")
		if err == nil && len(rows) == 1 {
			last = rows[0]
			if online(last) {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s not online within %v (online_since %v, offline_since %v)", id, wait, firstConnection(last)["online_since"], firstConnection(last)["offline_since"])
		}
	}
}

// sshBack waits until ssh reaches the VM again after a reboot: first that it
// went, then that it is back.
func (x *target) sshBack(wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		if _, err := x.v.ssh("echo up"); err != nil {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("the VM did not go down")
		}
		time.Sleep(2 * time.Second)
	}
	for {
		if _, err := x.v.ssh("echo up"); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("ssh did not reach the VM within %v of the reboot", wait)
		}
		time.Sleep(5 * time.Second)
	}
}

// installBeside installs a second Device on the VM with a permanent code, as
// its join script does over ssh, and answers its id.
func (x *target) installBeside() (string, error) {
	code, err := x.joinCode("permanent", fmt.Sprint(x.row["policy_id"]))
	if err != nil {
		return "", err
	}
	since := time.Now().Unix() - 5
	if x.v.windows() {
		// join.ps1 starts the program and leaves it to ask Windows for an
		// administrator, which nobody answers in an ssh session; already one
		// here, the program's own install is what that copy would run.
		_, err = x.v.powershell(fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$exe = Join-Path $env:TEMP ('vsmachine-' + [guid]::NewGuid().ToString('N').Substring(0, 8) + '.exe')
curl.exe -fsSLk %s -o $exe
if ($LASTEXITCODE -ne 0) { throw 'Download failed.' }
$out = "$exe.out"
# A program built for the window: waited for as a process, not as a command.
$p = Start-Process -FilePath $exe -ArgumentList @('install', '--code', '%s', '--app-server', '%s', '--console=false') -Wait -PassThru -NoNewWindow -RedirectStandardError $out
$said = Get-Content -Raw $out -ErrorAction SilentlyContinue
Remove-Item $exe, $out -ErrorAction SilentlyContinue
if ($p.ExitCode -ne 0) { throw "install answered $($p.ExitCode): $said" }`, psQuote(server+"/api/daemon/downloads/vsmachine-windows-amd64.exe"), code, server))
	} else {
		_, err = x.v.ssh(fmt.Sprintf(`curl -fsSLk '%s/join.sh?code=%s' | VSMACHINE_CONSOLE=no sh`, server, code))
	}
	if err != nil {
		return "", fmt.Errorf("the join script: %v", err)
	}
	for deadline := time.Now().Add(3 * time.Minute); ; time.Sleep(3 * time.Second) {
		rows, err := x.acc.person.list("/api/devices?session=false&q="+url.QueryEscape(x.v.Hostname), "devices")
		if err == nil {
			for _, r := range rows {
				if id := fmt.Sprint(r["id"]); id != x.id && strings.EqualFold(fmt.Sprint(r["hostname"]), x.v.Hostname) &&
					int64(toFloat(r["created_at"])) >= since && online(r) {
					return id, nil
				}
			}
		}
		if time.Now().After(deadline) {
			return "", errors.New("no second install online within 3m of the join script")
		}
	}
}

// serviceState is a Device's service on the VM: running, stopped, or "" for
// none installed.
func (x *target) serviceState(id string) (string, error) {
	if x.v.windows() {
		out, err := x.v.powershell(`$s = Get-Service -Name 'vsmachine-` + id + `' -ErrorAction SilentlyContinue; if ($s) { "$($s.Status)" }; exit 0`)
		return strings.ToLower(strings.TrimSpace(out)), err
	}
	out, err := x.v.ssh(`systemctl show -p LoadState,ActiveState vsmachine-` + id + `.service`)
	if err != nil {
		return "", err
	}
	if strings.Contains(out, "LoadState=not-found") {
		return "", nil
	}
	if strings.Contains(out, "ActiveState=active") {
		return "running", nil
	}
	return "stopped", nil
}

// leftOf is what a Device left on the VM: its program folder and every file
// in its data folder.
func (x *target) leftOf(id string) (program bool, data []string, err error) {
	var out string
	if x.v.windows() {
		out, err = x.v.powershell(fmt.Sprintf(`if (Test-Path 'C:\Program Files\ViewScale\%[1]s') { 'PROGRAM' }
Get-ChildItem -Recurse -File -LiteralPath 'C:\ProgramData\ViewScale\%[1]s' -ErrorAction SilentlyContinue | ForEach-Object { $_.Name }
exit 0`, id))
	} else {
		out, err = x.v.ssh(fmt.Sprintf(`test -e /usr/local/lib/viewscale/%[1]s && echo PROGRAM; sudo -n find /var/lib/viewscale/%[1]s -type f -printf '%%f\n' 2>/dev/null; true`, id))
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		switch line = strings.TrimSpace(line); line {
		case "":
		case "PROGRAM":
			program = true
		default:
			data = append(data, line)
		}
	}
	return program, data, err
}

func (x *target) lifecycleChanges() {
	const group = "Lifecycle"
	x.check(group, "a temporary code session joins, and is gone when it ends", []string{"device", "ssh"}, func() error {
		t, err := x.startTemp(x.person(), fmt.Sprint(x.row["policy_id"]))
		if err != nil {
			return err
		}
		if err := t.open(func(c *channel) error {
			_, err := c.request("channel.ping", map[string]any{}, 15*time.Second)
			return err
		}); err != nil {
			t.end()
			return fmt.Errorf("its channel: %v", err)
		}
		if err := t.end(); err != nil {
			return err
		}
		return note(t.id)
	})

	x.check(group, "an update after a VERSION bump is taken", []string{"device"}, func() error {
		return skip("needs a release deployed after a VERSION bump: the run deploys nothing")
	})

	beside := ""
	names := []string{
		"a permanent install joins as a service",
		"an install made over SSH still shows the seat's console",
		"a reboot keeps it",
		"uninstall leaves only its logs: audit.log and crash.log",
	}
	if x.v.windows() {
		names[1] = "an install made over SSH shows the console"
	}
	x.check(group, names[0], []string{"device", "ssh"}, func() error {
		if why := x.v.quarantined(x.id); why != "" {
			return errors.New(why)
		}
		id, err := x.installBeside()
		if err != nil {
			return err
		}
		beside = id
		x.acc.later(func() { x.acc.deleteDevice(id) })
		state, err := x.serviceState(id)
		if err != nil {
			return err
		}
		if state != "running" {
			return fmt.Errorf("its service vsmachine-%s is %q", id, state)
		}
		return note(id)
	})

	x.check(group, names[1], []string{"device", "desktop"}, func() error {
		if beside == "" {
			return skip("no second install")
		}
		return x.acc.person.openDevice(beside, func(c *channel) error {
			screen, _, err := c.screen(3, 30*time.Second)
			if err != nil {
				return err
			}
			if blank(screen) {
				return errors.New("blank")
			}
			return note(fmt.Sprintf("%dx%d", screen.Bounds().Dx(), screen.Bounds().Dy()))
		})
	})

	x.check(group, names[2], []string{"device", "ssh"}, func() error {
		if beside == "" {
			return skip("no second install")
		}
		if why := x.v.quarantined(x.id); why != "" {
			return errors.New(why)
		}
		at := time.Now()
		if x.v.windows() {
			x.v.ssh("shutdown /r /t 0")
		} else {
			x.v.ssh("sudo -n systemctl reboot")
		}
		if err := x.sshBack(10 * time.Minute); err != nil {
			return err
		}
		for _, id := range []string{x.id, beside} {
			if err := x.onlineWithin(id, 5*time.Minute); err != nil {
				return err
			}
			if state, err := x.serviceState(id); err != nil || state != "running" {
				return fmt.Errorf("vsmachine-%s is %q after the reboot: %v", id, state, err)
			}
		}
		x.refresh()
		took := time.Since(at)
		// Windows signs nobody in at boot: the console's account goes back as
		// it was before the reboot.
		if x.v.windows() {
			if err := x.consoleBack(); err != nil {
				return fmt.Errorf("both back online, but signing the console in again: %v", err)
			}
		}
		return note(fmt.Sprintf("both back online %.0fs after the reboot", took.Seconds()))
	})

	x.check(group, names[3], []string{"device", "ssh"}, func() error {
		if beside == "" {
			return skip("no second install")
		}
		// Remove, as the Device's dialog does: told it is deleted, the Device
		// takes itself off the computer.
		if _, err := x.acc.person.want(204, "DELETE", "/api/devices/"+beside, nil); err != nil {
			return err
		}
		var state string
		var program bool
		var data []string
		var err error
		for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(3 * time.Second) {
			state, err = x.serviceState(beside)
			if err == nil && state == "" {
				program, data, err = x.leftOf(beside)
				// The logs stay: audit.log, and crash.log, which every start
				// writes a line to.
				if err == nil && !program && onlyLogs(data) {
					break
				}
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("2m after Remove: service %q, program folder %v, data folder %v, %v", state, program, data, err)
			}
		}
		if x.refresh(); !x.online {
			return errors.New("the VM's own install went offline with the second one's uninstall")
		}
		return nil
	})
}

// ---- watching the screen ----

// watch starts the screen on a channel and keeps asking for pictures until
// ok says one is what is wanted, or wait runs out. A stop that is not final
// -- the desktop switching under it -- and a start refused for a reason that
// may pass start the screen again, as the page does.
func (c *channel) watch(wait time.Duration, ok func(*image.RGBA) bool) (*image.RGBA, error) {
	deadline := time.Now().Add(wait)
	var screen *image.RGBA
	var why error
	for {
		left := time.Until(deadline)
		if left <= 0 {
			if why != nil {
				return screen, why
			}
			return screen, fmt.Errorf("no picture wanted in %s", wait)
		}
		if _, err := c.request("screen.start", map[string]any{"fps": 5, "quality": 40}, min(20*time.Second, left)); err != nil {
			if codeOf(err) != wire.CodeUnavailable || waylandLimit(err) != err {
				return screen, err
			}
			why = err
			time.Sleep(2 * time.Second)
			continue
		}
		why = nil
		stopped := false
		err := c.until("the picture wanted", left, func(f frame) (bool, error) {
			switch {
			case f.method == "screen.stopped":
				if f.params["final"] == true {
					return true, fmt.Errorf("screen.stopped: %v", f.params["reason"])
				}
				why, stopped = fmt.Errorf("screen.stopped: %v", f.params["reason"]), true
				if waylandLimit(why) != why {
					return true, why
				}
				return true, nil
			case f.kind == wire.FramePicture:
				var err error
				if screen, err = drawPicture(screen, f.body); err != nil {
					return true, err
				}
				c.send("screen.ask", map[string]any{"n": 1})
				if ok(screen) {
					return true, nil
				}
			}
			return false, nil
		})
		if err != nil || !stopped {
			if err != nil && why != nil && !strings.HasPrefix(err.Error(), "closed") {
				err = fmt.Errorf("%v; before that: %v", err, why)
			}
			return screen, err
		}
		time.Sleep(time.Second)
	}
}

// sized is a picture of this size.
func sized(w, h int) func(*image.RGBA) bool {
	return func(s *image.RGBA) bool { return s.Bounds().Dx() == w && s.Bounds().Dy() == h }
}

// differs is a picture that is not blank and differs from before over a
// share of its pixels.
func differs(before *image.RGBA, share float64) func(*image.RGBA) bool {
	return func(s *image.RGBA) bool { return !blank(s) && changed(before, s) >= share }
}

// changed is the share of pixels that differ much between two pictures, all
// of them when the sizes differ.
func changed(a, b *image.RGBA) float64 {
	if a == nil || b == nil || a.Bounds() != b.Bounds() {
		return 1
	}
	n, total := 0, 0
	for i := 0; i+4 <= len(a.Pix); i += 16 {
		total++
		d := 0
		for k := range 3 {
			v := int(a.Pix[i+k]) - int(b.Pix[i+k])
			if v < 0 {
				v = -v
			}
			d += v
		}
		if d > 60 {
			n++
		}
	}
	if total == 0 {
		return 0
	}
	return float64(n) / float64(total)
}

// onlyLogs is whether a data folder holds audit.log and nothing but logs.
func onlyLogs(files []string) bool {
	audit := false
	for _, f := range files {
		switch f {
		case "audit.log":
			audit = true
		case "crash.log":
		default:
			return false
		}
	}
	return audit
}
