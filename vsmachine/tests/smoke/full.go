package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

// The full tier runs the feature groups of docs/full-test.md against every lab
// VM where each applies, one table a VM. A check that needs something the lab
// or this computer lacks is SKIP with what is missing; a step of the plan not
// yet automated is SKIP saying so, so the gap stays in view.

// target is one VM and its Device, as far as the run has found them.
type target struct {
	v   *vm
	t   *table
	acc *account
	lab *labFile
	// The Device: its id, its row and whether it is connected.
	id     string
	row    map[string]any
	online bool
	// Why ssh does not reach the VM, or nil once it has.
	sshErr error
}

const notAutomated = "not automated yet"

// fullTier runs every VM at once, each into its own table.
func fullTier(lab *labFile, acc *account) []*table {
	var tables []*table
	var runs []func()
	for i := range lab.VMs {
		x := &target{v: &lab.VMs[i], t: &table{title: lab.VMs[i].Name}, acc: acc, lab: lab}
		tables = append(tables, x.t)
		runs = append(runs, x.run)
	}
	together(runs...)
	return tables
}

func (x *target) run() {
	x.lifecycle()
	x.whichScreen()
	x.screen()
	x.clipboard()
	x.elevation()
	x.terminalAndFiles()
	x.policy()
	x.mcp()
	x.guests()
	x.appliances()
	x.network()
}

// ---- what a check needs ----

// needs is the first thing missing for a check, as a skip, or nil. Each
// argument names one: "ssh", "account" (signed in), "device" (found and
// online), "desktop", or a capability of the VM.
func (x *target) needs(what ...string) error {
	// What the lab file says of the VM first: a headless VM has no screen,
	// signed in or not.
	for _, w := range what {
		switch w {
		case "ssh", "account", "device":
		case "desktop":
			if !x.v.Desktop {
				return skip("headless")
			}
		default:
			if !x.v.has(w) {
				return skip("lab: no " + w)
			}
		}
	}
	for _, w := range what {
		switch w {
		case "ssh":
			if x.sshErr != nil {
				return skip("ssh does not reach the VM")
			}
		case "account":
			if x.acc == nil {
				return skip("not signed in")
			}
		case "device":
			if x.acc == nil {
				return skip("not signed in")
			}
			if x.id == "" {
				return skip("no Device found for " + x.v.Hostname)
			}
			if !x.online {
				return skip("offline")
			}
		}
	}
	return nil
}

// check runs a check once what it needs is there.
func (x *target) check(group, name string, needs []string, test func() error) {
	x.t.check(group, name, func() error {
		if err := x.needs(needs...); err != nil {
			return err
		}
		return test()
	})
}

// later records each name as a step of the plan not automated yet, or as
// skipped for the first thing it needs that is missing.
func (x *target) later(group string, needs []string, names ...string) {
	for _, n := range names {
		x.check(group, n, needs, func() error { return skip(notAutomated) })
	}
}

// open opens the run's person's channel to the Device.
func (x *target) open(use func(*channel) error) error {
	return x.acc.person.openDevice(x.id, use)
}

// policy is the Device's Policy, as the person reads it.
func (x *target) policyRow() (map[string]any, error) {
	rows, err := x.acc.person.list("/api/policies?id="+url.QueryEscape(fmt.Sprint(x.row["policy_id"])), "policies")
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, fmt.Errorf("the Device's Policy %v is not listed", x.row["policy_id"])
	}
	return rows[0], nil
}

// level is one setting of the Device's Policy; a check that needs allow skips
// at anything else.
func (x *target) level(field string) (string, error) {
	p, err := x.policyRow()
	if err != nil {
		return "", err
	}
	return fmt.Sprint(p[field]), nil
}

func (x *target) allowed(field string) error {
	l, err := x.level(field)
	if err != nil {
		return err
	}
	if l != "allow" {
		return skip(field + " is " + l)
	}
	return nil
}

// tempDir is a folder anybody may write to on the VM.
func (x *target) tempDir() string {
	if x.v.windows() {
		return `C:\Windows\Temp`
	}
	return "/tmp"
}

// ---- Lifecycle ----

func (x *target) lifecycle() {
	const group = "Lifecycle"
	x.t.check(group, "ssh reaches the VM", func() error {
		out, err := x.v.ssh("hostname")
		if err != nil {
			x.sshErr = err
			return err
		}
		if x.v.Hostname == "" {
			x.v.Hostname = strings.TrimSpace(out)
		}
		return note(strings.TrimSpace(out))
	})

	x.t.check(group, "its Device is found on the app server by hostname", func() error {
		if x.acc == nil {
			// Signed out, the id is still read from the service installed.
			if x.sshErr != nil {
				return skip("not signed in, and ssh does not reach the VM")
			}
			service, err := x.v.service()
			if err != nil {
				return err
			}
			x.id = strings.TrimPrefix(service, "vsmachine-")
			return skip("not signed in: " + x.id + " is read from its service")
		}
		return x.find()
	})

	x.check(group, "its service is installed and running", []string{"ssh"}, func() error {
		service, err := x.v.service()
		if err != nil {
			return err
		}
		if x.id != "" && service != "vsmachine-"+x.id {
			return fmt.Errorf("the service installed is %s, the Device is %s", service, x.id)
		}
		var state string
		if x.v.windows() {
			state, err = x.v.powershell(`(Get-Service ` + service + `).Status`)
		} else {
			state, err = x.v.ssh("systemctl is-active " + service + " || true")
		}
		if err != nil {
			return err
		}
		state = strings.ToLower(strings.TrimSpace(state))
		if state != "running" && state != "active" {
			return fmt.Errorf("%s is %s", service, state)
		}
		return nil
	})

	x.check(group, "it is online, holds its Policy and runs the released build", []string{"device"}, func() error {
		if x.row["compliant"] != float64(1) {
			return errors.New("not holding the Policy it was assigned")
		}
		m, err := get("/api/daemon/downloads/manifest.json")
		if err != nil {
			return err
		}
		release, _ := m.body["version"].(string)
		running := fmt.Sprint(x.row["vsmachine_version"])
		if release != "" && running != release {
			return fmt.Errorf("runs %s, the release is %s", running, release)
		}
		return note(running)
	})

	x.check(group, "its log is kept in its data folder", []string{"ssh"}, func() error {
		if x.id == "" {
			return skip("no Device id")
		}
		var out string
		var err error
		if x.v.windows() {
			out, err = x.v.powershell(`Test-Path -LiteralPath 'C:\ProgramData\ViewScale\` + x.id + `\audit.log'`)
		} else {
			if !x.v.has("sudo") {
				return skip("lab: no sudo to read /var/lib/viewscale")
			}
			out, err = x.v.ssh("sudo -n test -s /var/lib/viewscale/" + x.id + "/audit.log && echo True || echo False")
		}
		if err != nil {
			return err
		}
		if strings.TrimSpace(out) != "True" {
			return errors.New("no audit.log in its data folder")
		}
		return nil
	})

	const changes = "changes the install: " + notAutomated
	for _, n := range []string{
		"a temporary code session joins, and is gone when it ends",
		"a permanent install joins as a service",
		"a reboot keeps it",
		"an update after a VERSION bump is taken",
		"uninstall leaves only audit.log",
	} {
		x.check(group, n, []string{"ssh"}, func() error { return skip(changes) })
	}
}

// find reads the Device's id and row from the app server: by the lab file's
// id, or by hostname, the newest live one when a reinstall left several.
func (x *target) find() error {
	path := "/api/devices?archived_at=&limit=50&q=" + url.QueryEscape(x.v.Hostname)
	if x.v.DeviceID != "" {
		path = "/api/devices?id=" + url.QueryEscape(x.v.DeviceID)
	} else if x.v.Hostname == "" {
		return skip("no hostname: ssh does not reach the VM, and the lab file names none")
	}
	rows, err := x.acc.person.list(path, "devices")
	if err != nil {
		return err
	}
	var best map[string]any
	for _, r := range rows {
		host := fmt.Sprint(r["hostname"])
		if x.v.DeviceID == "" && !strings.EqualFold(host, x.v.Hostname) && !strings.EqualFold(fmt.Sprint(r["name"]), x.v.Hostname) {
			continue
		}
		if best == nil || toFloat(r["created_at"]) > toFloat(best["created_at"]) {
			best = r
		}
	}
	if best == nil {
		return fmt.Errorf("no live Device with hostname %s", x.v.Hostname)
	}
	x.row, x.id, x.online = best, fmt.Sprint(best["id"]), online(best)
	state := "online"
	if !x.online {
		state = "offline"
	}
	return note(fmt.Sprintf("%s (%s), %s", x.id, best["name"], state))
}

// ---- Which screen ----

// rdpClient is the RDP client on this computer, or "" for none.
func rdpClient() string {
	for _, name := range []string{"xfreerdp3", "xfreerdp", "sdl-freerdp3"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

func (x *target) whichScreen() {
	const group = "Which screen"
	x.check(group, "an install shows the console's desktop, not black", []string{"device", "desktop"}, func() error {
		if err := x.allowed("person_screen_view"); err != nil {
			return err
		}
		return x.open(func(c *channel) error {
			screen, _, err := c.screen(3, 15*time.Second)
			if err != nil {
				return err
			}
			if blank(screen) {
				lit, spread := lightness(screen)
				return fmt.Errorf("blank: %.1f%% not dark, spread %.1f", lit*100, spread)
			}
			return note(fmt.Sprintf("%dx%d", screen.Bounds().Dx(), screen.Bounds().Dy()))
		})
	})

	if x.v.windows() {
		rdp := []string{"device", "rdp"}
		names := []string{
			"a temporary session started inside RDP shows that RDP session",
			"an install shows the console whoever is signed in over RDP",
			"an elevated session stays in its RDP session, then follows the console",
			"two RDP users at once: each temporary session shows its own",
			"console locked while RDP is active: the install shows the lock screen",
		}
		for _, n := range names {
			x.check(group, n, rdp, func() error {
				if rdpClient() == "" {
					return skip("no RDP client (xfreerdp) on this computer")
				}
				return skip(notAutomated)
			})
		}
		return
	}
	x.later(group, []string{"device", "desktop"}, "an install made over SSH still shows the seat's console")
}

// ---- Screen ----

func (x *target) screen() {
	const group = "Screen"
	x.check(group, "view: pictures keep coming as they are asked for", []string{"device", "desktop"}, func() error {
		if err := x.allowed("person_screen_view"); err != nil {
			return err
		}
		return x.open(func(c *channel) error {
			at := time.Now()
			if _, _, err := c.screen(10, 20*time.Second); err != nil {
				return err
			}
			return note(fmt.Sprintf("10 pictures in %.1fs", time.Since(at).Seconds()))
		})
	})

	x.check(group, "control: a pointer move is taken", []string{"device", "desktop"}, func() error {
		if err := x.allowed("person_screen_control"); err != nil {
			return err
		}
		return x.open(func(c *channel) error {
			_, started, err := c.screen(1, 15*time.Second)
			if err != nil {
				return err
			}
			if started["input"] != true {
				return fmt.Errorf("screen.start gave no input: %v", started)
			}
			events, _ := json.Marshal([]map[string]any{{"type": "move", "x": 0.5, "y": 0.5}})
			if err := c.send("channel.input", map[string]any{"events": json.RawMessage(events)}); err != nil {
				return err
			}
			// Taken is nothing said back; refused is channel.input.refused.
			for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
				f, err := c.read(time.Until(deadline))
				if err == errNothingArrived {
					break
				}
				if err != nil {
					return err
				}
				if f.method == "channel.input.refused" {
					return fmt.Errorf("refused: %v", f.params["reason"])
				}
			}
			return nil
		})
	})

	x.check(group, "several monitors", []string{"device", "desktop"}, func() error {
		return x.open(func(c *channel) error {
			got, err := c.request("channel.screens", map[string]any{}, 15*time.Second)
			if err != nil {
				return err
			}
			list, _ := got["screens"].([]any)
			if len(list) < 2 {
				return skip(fmt.Sprintf("lab: %d monitor", len(list)))
			}
			return skip(fmt.Sprintf("%d monitors: %s", len(list), notAutomated))
		})
	})

	x.later(group, []string{"device", "desktop"},
		"a resolution change is sent at the new size",
		"the login screen", "the lock screen", "after logout")
	if x.v.windows() {
		x.later(group, []string{"device", "desktop"}, "fast user switching")
	}
}

// ---- Clipboard ----

func (x *target) clipboard() {
	const group = "Clipboard"
	x.check(group, "written and read back on the desktop", []string{"device", "desktop"}, func() error {
		if err := x.allowed("person_screen_control"); err != nil {
			return err
		}
		return x.open(func(c *channel) error {
			ask := func(params map[string]any) (map[string]any, error) {
				return c.request("channel.clipboard", params, 15*time.Second)
			}
			before, _ := ask(map[string]any{})
			mark := "smoke clipboard " + lower(8)
			written, err := ask(map[string]any{"text": mark})
			if err != nil {
				return fmt.Errorf("writing: %v", err)
			}
			if written["written"] != true {
				return fmt.Errorf("writing answered %v", written)
			}
			if was, _ := before["text"].(string); was != "" {
				defer ask(map[string]any{"text": was})
			}
			read, err := ask(map[string]any{})
			if err != nil {
				return fmt.Errorf("reading back: %v", err)
			}
			if read["text"] != mark {
				return fmt.Errorf("read back %q, wrote %q", read["text"], mark)
			}
			return nil
		})
	})
	x.later(group, []string{"device", "desktop"}, "at the login screen")
	if x.v.windows() {
		x.later(group, []string{"device", "desktop", "uac"}, "during a UAC prompt")
	}
}

// ---- Elevation ----

func (x *target) elevation() {
	const group = "Elevation"
	x.check(group, "an install asked to elevate says it already is, and has no session to end", []string{"device"}, func() error {
		level, err := x.level("person_elevate")
		if err != nil {
			return err
		}
		return x.open(func(c *channel) error {
			// An elevated session says so as the channel opens; ending one
			// archives the Device, so it is never asked to here.
			for deadline := time.Now().Add(1500 * time.Millisecond); time.Now().Before(deadline); {
				f, err := c.read(time.Until(deadline))
				if err != nil {
					break
				}
				if f.method == "device.elevated" && f.params["session"] == true {
					return skip("an elevated session, not an install: ending it would archive the Device")
				}
			}
			_, err := c.request("device.elevate", map[string]any{"mode": "prompt"}, 20*time.Second)
			want := "Session is already elevated."
			if level == "off" {
				want = "Not allowed by Policy: person_elevate is off."
			}
			if err == nil || err.Error() != want {
				return fmt.Errorf("device.elevate answered %v, wanted %q", err, want)
			}
			_, err = c.request("device.unelevate", map[string]any{}, 20*time.Second)
			if err == nil || err.Error() != "Session is not elevated." {
				return fmt.Errorf("device.unelevate answered %v, wanted %q", err, "Session is not elevated.")
			}
			return nil
		})
	})
	elevate := "sudo"
	if x.v.windows() {
		elevate = "uac"
	}
	x.later(group, []string{"device", elevate}, "from a standard user ("+map[string]string{"sudo": "sudo, polkit", "uac": "UAC"}[elevate]+")")
	x.later(group, []string{"device"},
		"an elevated session survives a reboot",
		"an elevated session ends cleanly and leaves nothing")
}

// ---- Terminal and files ----

func (x *target) terminalAndFiles() {
	const group = "Terminal and files"
	commands := func(test func(*channel) error) func() error {
		return func() error {
			if err := x.allowed("person_commands"); err != nil {
				return err
			}
			return x.open(test)
		}
	}

	x.check(group, "the shell runs a command on this VM", []string{"device"}, commands(func(c *channel) error {
		out, err := c.run("hostname", 60*time.Second)
		if err != nil {
			return err
		}
		if !strings.EqualFold(strings.TrimSpace(out), x.v.Hostname) {
			return fmt.Errorf("hostname printed %q, the VM is %s", out, x.v.Hostname)
		}
		return nil
	}))

	x.check(group, "an install's shell has administrator rights", []string{"device"}, commands(func(c *channel) error {
		command, want := "id -u", "0"
		if x.v.windows() {
			command = "([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole('Administrators')"
			want = "True"
		}
		out, err := c.run(command, 60*time.Second)
		if err != nil {
			return err
		}
		if strings.TrimSpace(out) != want {
			return fmt.Errorf("%s printed %q", command, out)
		}
		return nil
	}))

	x.check(group, "a resize reaches the shell", []string{"device"}, commands(func(c *channel) error {
		if err := c.terminalOn(100, 30); err != nil {
			return err
		}
		if err := c.send("session.size", map[string]any{"cols": 132, "rows": 41}); err != nil {
			return err
		}
		time.Sleep(500 * time.Millisecond)
		command, want := "stty size", "41 132"
		if x.v.windows() {
			command, want = "$Host.UI.RawUI.WindowSize.Width", "132"
		}
		out, err := c.run(command, 60*time.Second)
		if err != nil {
			return err
		}
		if strings.TrimSpace(out) != want {
			return fmt.Errorf("%s printed %q, wanted %q", command, out, want)
		}
		return nil
	}))

	x.check(group, "Unicode comes back as it was typed", []string{"device"}, commands(func(c *channel) error {
		text := "smoke-héllo-✓-日本-" + lower(4)
		out, err := c.run("echo "+text, 60*time.Second)
		if err != nil {
			return err
		}
		if strings.TrimSpace(out) != text {
			return fmt.Errorf("echo printed %q", out)
		}
		return nil
	}))

	x.later(group, []string{"device"}, "a temporary session's shell runs as the signed-in person")

	files := func(size int) func() error {
		return func() error {
			if err := x.allowed("person_files"); err != nil {
				return err
			}
			return x.open(func(c *channel) error {
				at := time.Now()
				if err := c.roundTrip(x.tempDir(), size); err != nil {
					return err
				}
				return note(fmt.Sprintf("%.1fs", time.Since(at).Seconds()))
			})
		}
	}
	x.check(group, "a 1 MB file goes up and comes back the same", []string{"device"}, files(1<<20))
	x.check(group, "a 64 MB file goes up and comes back the same", []string{"device"}, files(64<<20))
}

// ---- Policy ----

func (x *target) policy() {
	const group = "Policy"
	names := []string{
		"a new Policy assigned is taken and held",
		"person_commands off refuses a person's Terminal (not_allowed)",
		"agent_commands allow lets an agent type while people are refused",
	}
	if err := x.needs("device"); err != nil {
		x.t.skipAll(group, err.Error(), names...)
	} else {
		x.policySwap(group, names)
	}
	x.later(group, []string{"device"},
		"prompt shows the consent on the device",
		"Policy updates off freezes the Device's and its Appliances' Policies")
}

// policySwap puts the Device on a Policy of the run's own -- its own Policy
// with person_commands off and agents let into the Terminal -- checks what
// follows, and puts the Device back on its own, pass or fail.
func (x *target) policySwap(group string, names []string) {
	p := x.acc.person
	own, err := x.policyRow()
	if err != nil {
		x.t.check(group, names[0], func() error { return err })
		x.t.skipAll(group, "the Device's Policy did not read", names[1:]...)
		return
	}
	ownID := fmt.Sprint(own["id"])
	body := map[string]any{"name": "smoke-policy-" + x.v.Name + "-" + lower(4)}
	for k, v := range own {
		level := fmt.Sprint(v)
		if (strings.HasPrefix(k, "person_") || strings.HasPrefix(k, "agent_")) && (level == "off" || level == "prompt" || level == "allow") {
			body[k] = v
		}
	}
	body["person_commands"], body["agent_connect"], body["agent_commands"] = "off", "allow", "allow"
	var made string
	defer func() {
		if made == "" {
			return
		}
		// Put back, pass or fail; a failure here is said, since it leaves the
		// Device on the run's Policy.
		if _, err := p.want(204, "PATCH", "/api/devices/"+x.id, map[string]any{"policy_id": ownID}); err != nil {
			fmt.Printf("FAIL %s putting its Policy %s back: %v\n", x.v.Name, ownID, err)
			return
		}
		if err := x.held(ownID, time.Minute); err != nil {
			fmt.Printf("FAIL %s taking its Policy %s back: %v\n", x.v.Name, ownID, err)
		}
		if _, err := p.want(204, "DELETE", "/api/policies/"+made, nil); err != nil {
			fmt.Printf("FAIL %s deleting the run's Policy %s: %v\n", x.v.Name, made, err)
		}
	}()

	taken := false
	x.t.check(group, names[0], func() error {
		got, err := p.want(201, "POST", "/api/policies", body)
		if err != nil {
			return err
		}
		made = fmt.Sprint(got["id"])
		if _, err := p.want(204, "PATCH", "/api/devices/"+x.id, map[string]any{"policy_id": made}); err != nil {
			return err
		}
		if err := x.held(made, time.Minute); err != nil {
			return err
		}
		taken = true
		return nil
	})

	x.t.check(group, names[1], func() error {
		if !taken {
			return skip("the run's Policy was not taken")
		}
		return x.open(func(c *channel) error {
			err := c.terminalOn(80, 24)
			if reasonOf(err) != "not_allowed" {
				return fmt.Errorf("session.open answered %v, wanted not_allowed", err)
			}
			return nil
		})
	})

	x.t.check(group, names[2], func() error {
		if !taken {
			return skip("the run's Policy was not taken")
		}
		agent, err := x.acc.agentOf()
		if err != nil {
			return err
		}
		agent = agent.inWindow("policy-" + x.v.Name)
		if _, err := agent.tool("instructions_list", map[string]any{"device": x.id}); err != nil {
			return err
		}
		if _, err := agent.tool("connect", map[string]any{"device": x.id}); err != nil {
			return fmt.Errorf("connect: %v", err)
		}
		mark := "smoke-agent-" + lower(6)
		if _, err := agent.tool("terminal_type", map[string]any{"device": x.id, "text": "echo " + mark}); err != nil {
			return fmt.Errorf("terminal_type: %v", err)
		}
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
			read, err := agent.tool("terminal_read", map[string]any{"device": x.id})
			if err != nil {
				return fmt.Errorf("terminal_read: %v", err)
			}
			raw, _ := json.Marshal(read)
			if strings.Count(string(raw), mark) >= 2 {
				return nil
			}
		}
		return errors.New("what the agent typed did not run")
	})
}

// held waits until the Device is on this Policy and says it holds it.
func (x *target) held(policy string, within time.Duration) error {
	var last map[string]any
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
		rows, err := x.acc.person.list("/api/devices?id="+x.id, "devices")
		if err == nil && len(rows) == 1 {
			last = rows[0]
			if fmt.Sprint(last["policy_id"]) == policy && last["compliant"] == float64(1) {
				return nil
			}
		}
	}
	return fmt.Errorf("not holding %s within %v: on %v, compliant %v", policy, within, last["policy_id"], last["compliant"])
}

// ---- MCP ----

func (x *target) mcp() {
	const group = "MCP"
	agentIn := func(window string) (caller, error) {
		agent, err := x.acc.agentOf()
		return agent.inWindow(window + "-" + x.v.Name), err
	}
	x.check(group, "connect is refused until the instructions are read", []string{"device"}, func() error {
		if err := x.allowed("agent_connect"); err != nil {
			return err
		}
		agent, err := agentIn("instructions")
		if err != nil {
			return err
		}
		if _, err := agent.tool("connect", map[string]any{"device": x.id}); err == nil {
			return errors.New("connect before instructions_list was let in")
		} else if _, refused := err.(toolRefusal); !refused {
			return err
		}
		if _, err := agent.tool("instructions_list", map[string]any{"device": x.id}); err != nil {
			return err
		}
		if _, err := agent.tool("connect", map[string]any{"device": x.id}); err != nil {
			return fmt.Errorf("connect after instructions_list: %v", err)
		}
		return nil
	})

	x.check(group, "a screenshot comes back as an image", []string{"device", "desktop"}, func() error {
		for _, f := range []string{"agent_connect", "agent_screen_view"} {
			if err := x.allowed(f); err != nil {
				return err
			}
		}
		agent, err := agentIn("screen")
		if err != nil {
			return err
		}
		if _, err := agent.tool("instructions_list", map[string]any{"device": x.id}); err != nil {
			return err
		}
		if _, err := agent.tool("connect", map[string]any{"device": x.id}); err != nil {
			return fmt.Errorf("connect: %v", err)
		}
		got, err := agent.tool("screen_read", map[string]any{"device": x.id})
		if err != nil {
			return err
		}
		if got["image"] != true {
			return fmt.Errorf("screen_read answered %v", got)
		}
		return nil
	})
	// Commands over MCP are checked under Policy, on the run's own Policy
	// that lets an agent type.
}

// ---- Guests ----

func (x *target) guests() {
	const group = "Guests"
	x.check(group, "a guest link from an open channel is joined, and the guest is dropped once the host leaves", []string{"device"}, func() error {
		if r := x.acc.role; r != "power" && r != "admin" && r != "owner" {
			return skip("a guest link needs a Power User or above; the run's account is " + r)
		}
		type invite struct {
			id, token string
			err       error
		}
		ready := make(chan invite, 1)
		leave := make(chan struct{})
		hostDone := make(chan error, 1)
		go func() {
			hostDone <- x.open(func(c *channel) error {
				made, err := x.acc.person.want(201, "POST", "/api/devices/"+x.id+"/invites", map[string]any{"name": "smoke guest"})
				if err != nil {
					ready <- invite{err: err}
					return err
				}
				link, _ := made["link"].(string)
				parts := strings.Split(link, "/")
				if len(parts) < 3 {
					ready <- invite{err: fmt.Errorf("the invite's link is %q", link)}
					return nil
				}
				ready <- invite{id: parts[len(parts)-2], token: parts[len(parts)-1]}
				<-leave
				return nil
			})
		}()
		var in invite
		select {
		case in = <-ready:
		case err := <-hostDone:
			return fmt.Errorf("the host's channel: %v", err)
		}
		if in.err != nil {
			close(leave)
			return in.err
		}
		defer x.acc.person.do("DELETE", "/api/devices/"+x.id+"/invites/"+in.id, nil)
		joined, err := nobody.do("POST", "/api/guests/"+in.id+"/join", map[string]any{"token": in.token})
		if err != nil || joined.status != 200 {
			close(leave)
			return fmt.Errorf("joining answered %d %s %v", joined.status, joined.said(), err)
		}
		guest := caller{who: "guest", cookie: strings.SplitN(joined.header.Get("Set-Cookie"), ";", 2)[0]}
		return guest.open("/api/guests/"+in.id+"/connect", func(c *channel) error {
			if _, err := c.request("channel.ping", map[string]any{}, 15*time.Second); err != nil {
				close(leave)
				return fmt.Errorf("the guest's ping: %v", err)
			}
			close(leave)
			left := time.Now()
			err := c.until("channel.close", 100*time.Second, func(frame) (bool, error) { return false, nil })
			if err == nil || !strings.HasPrefix(err.Error(), "closed") {
				if err != nil && strings.Contains(err.Error(), "EOF") {
					return note(fmt.Sprintf("dropped %.0fs after the host left", time.Since(left).Seconds()))
				}
				return fmt.Errorf("the guest after the host left: %v", err)
			}
			return note(fmt.Sprintf("dropped %.0fs after the host left: %s", time.Since(left).Seconds(), err))
		})
	})
}

// ---- Appliances ----

func (x *target) appliances() {
	const group = "Appliances"
	why := "lab: no appliance-host"
	for _, v := range x.lab.VMs {
		if v.has("appliance-host") {
			why = ""
		}
	}
	names := []string{
		"SSH: the host key is pinned, and a changed key is refused",
		"Web: a sign-in is kept between openings, and Reset clears it",
		"an Appliance's Policy is frozen with updates off",
	}
	if why != "" {
		x.t.skipAll(group, why, names...)
		return
	}
	x.later(group, []string{"device", "appliance-host"}, names...)
}

// ---- Network ----

func (x *target) network() {
	const group = "Network"
	x.check(group, "relayed: a channel through the app server answers a ping", []string{"device"}, func() error {
		return x.open(func(c *channel) error {
			at := time.Now()
			if _, err := c.request("channel.ping", map[string]any{}, 15*time.Second); err != nil {
				return err
			}
			return note(fmt.Sprintf("%.0f ms", time.Since(at).Seconds()*1000))
		})
	})
	x.check(group, "direct: the channel moves onto a direct path and answers there", []string{"device"}, func() error {
		return x.open(func(c *channel) error {
			if err := c.goDirect(15 * time.Second); err != nil {
				return err
			}
			at := time.Now()
			if _, err := c.request("channel.ping", map[string]any{}, 15*time.Second); err != nil {
				return err
			}
			return note(fmt.Sprintf("%.0f ms", time.Since(at).Seconds()*1000))
		})
	})
	x.later(group, []string{"device"}, "the network dropped and back", "the app server restarted", "sleep and resume")
}
