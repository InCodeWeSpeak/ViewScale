package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ---- Policy ----

// The levels a Policy holds for each audience.
var (
	personLevels = []string{"person_connect", "person_commands", "person_screen_view", "person_screen_control", "person_files", "person_elevate"}
	agentLevels  = []string{"agent_connect", "agent_commands", "agent_screen_view", "agent_screen_control", "agent_files", "agent_elevate"}
)

// levels is every person and agent level at one value, with these changed.
func levels(all string, changed map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range append(append([]string{}, personLevels...), agentLevels...) {
		out[k] = all
	}
	for k, v := range changed {
		out[k] = v
	}
	return out
}

// newPolicy makes a Policy of the run's own from the Device's own levels with
// these changed, deleted at the end of the run.
func (x *target) newPolicy(changed map[string]any) (string, error) {
	own, err := x.policyRow()
	if err != nil {
		return "", err
	}
	body := map[string]any{"name": "smoke-policy-" + x.v.Name + "-" + lower(4)}
	for k, v := range own {
		level := fmt.Sprint(v)
		if (strings.HasPrefix(k, "person_") || strings.HasPrefix(k, "agent_")) && (level == "disabled" || level == "prompt" || level == "allow") {
			body[k] = v
		}
	}
	for k, v := range changed {
		body[k] = v
	}
	got, err := x.acc.person.want(201, "POST", "/api/policies", body)
	if err != nil {
		return "", err
	}
	id := fmt.Sprint(got["id"])
	x.acc.later(func() { x.acc.person.do("DELETE", "/api/policies/"+id, nil) })
	return id, nil
}

// setLevels changes a Policy of the run's and waits until device, on it,
// holds it as it now stands.
func (x *target) setLevels(policy, device string, changed map[string]any) error {
	if _, err := x.acc.person.want(204, "PATCH", "/api/policies/"+policy, changed); err != nil {
		return err
	}
	return x.heldBy(device, policy, time.Minute)
}

// held waits until the install is on this Policy and says it holds it.
func (x *target) held(policy string, within time.Duration) error {
	return x.heldBy(x.id, policy, within)
}

// heldBy waits until a Device is on this Policy and says it holds it.
func (x *target) heldBy(device, policy string, within time.Duration) error {
	var last map[string]any
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
		rows, err := x.acc.person.list("/api/devices?id="+device, "devices")
		if err == nil && len(rows) == 1 {
			last = rows[0]
			if fmt.Sprint(last["policy_id"]) == policy && last["compliant"] == float64(1) {
				return nil
			}
		}
	}
	return fmt.Errorf("%s not holding %s within %v: on %v, compliant %v", device, policy, within, last["policy_id"], last["compliant"])
}

// refusedAs is err as the refusal it should be, in those words.
func refusedAs(err error, words string) error {
	if err == nil {
		return fmt.Errorf("let in, wanted %q", words)
	}
	if !strings.Contains(err.Error(), words) {
		return fmt.Errorf("answered %q, wanted %q", err, words)
	}
	return nil
}

// policyCLI runs vsdaemon policy as the computer's administrator, as
// somebody at the computer does.
func (x *target) policyCLI(words string) (string, error) {
	if x.v.windows() {
		return x.v.powershell(fmt.Sprintf(`& %s policy %s`, psQuote(x.program()), words))
	}
	return x.v.ssh(fmt.Sprintf("sudo -n %s policy %s", x.program(), words))
}

// agentOn is the run's agent holding a Device on a handle of its own after
// reading its instructions.
func (x *target) agentOn(device, _ string) (caller, error) {
	agent, err := x.acc.agentOf()
	if err != nil {
		return caller{}, err
	}
	rules, err := agent.tool("instructions_list", map[string]any{"device": device})
	if err != nil {
		return agent, err
	}
	handle, _ := rules["handle"].(string)
	if handle == "" {
		return agent, fmt.Errorf("instructions_list answered no handle: %v", rules)
	}
	_, err = agent.tool("connect", map[string]any{"device": device, "handle": handle})
	return agent.withHandle(handle), err
}

// agentRuns has an agent holding device type a command and waits to read
// what it printed; windows is PowerShell's shell rather than a POSIX one.
func agentRuns(agent caller, device string, windows bool) error {
	mark := "smoke-agent-" + lower(6)
	if _, err := agent.tool("terminal_type", map[string]any{"device": device, "handle": agent.handle, "text": "echo " + mark}); err != nil {
		return fmt.Errorf("terminal_type: %w", err)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		read, err := agent.tool("terminal_read", map[string]any{"device": device, "handle": agent.handle})
		if err != nil {
			return fmt.Errorf("terminal_read: %w", err)
		}
		raw, _ := json.Marshal(read)
		if strings.Count(string(raw), mark) >= 2 {
			return agentRunsOnce(agent, device, windows)
		}
	}
	return errors.New("what the agent typed did not run")
}

// agentRunsOnce has an agent holding device run a command and get back only
// what it printed and its exit code.
func agentRunsOnce(agent caller, device string, windows bool) error {
	mark := "smoke-run-" + lower(6)
	command := "echo " + mark + "; (exit 3)"
	if windows {
		command = "echo " + mark + "; cmd /c exit 3"
	}
	ran, err := agent.tool("terminal_run", map[string]any{"device": device, "handle": agent.handle, "command": command})
	if err != nil {
		return fmt.Errorf("terminal_run: %w", err)
	}
	raw, _ := json.Marshal(ran)
	if !strings.Contains(string(raw), `"output":"`+mark+`"`) || !strings.Contains(string(raw), `"exit_code":3`) {
		return fmt.Errorf("terminal_run answered %s", raw)
	}
	return nil
}

func (x *target) policy() {
	const group = "Policy"
	names := []string{
		"a new Policy assigned is taken and held",
		"person_commands off refuses a person's Terminal (not_allowed)",
		"agent_commands allow lets an agent type while people are refused",
		"off: Screen View, Screen Control and Files refuse a person",
		"off: an agent's Terminal and screen are refused while a person's Terminal opens",
		"off: Connect refuses a person's channel and an agent's connect",
		"allow: every feature goes ahead with no question, for people and agents",
		"Policy updates off keeps the Policy held while it is edited",
		"Get Policy takes the Policy as it stands",
	}
	if err := x.needs("device"); err != nil {
		x.t.skipAll(group, err.Error(), names...)
	} else {
		x.policySwap(group, names)
	}
	x.policyPrompts()
}

// policySwap puts the Device on a Policy of the run's own, changes its levels
// check by check, and puts the Device back on its own, pass or fail.
func (x *target) policySwap(group string, names []string) {
	p := x.acc.person
	own, err := x.policyRow()
	if err != nil {
		x.t.check(group, names[0], func() error { return err })
		x.t.skipAll(group, "the Device's Policy did not read", names[1:]...)
		return
	}
	ownID := fmt.Sprint(own["id"])
	var made string
	frozen := false
	defer func() {
		if frozen {
			x.policyCLI("updates on")
		}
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
	}()

	taken := false
	step := func(name string, test func() error) {
		x.t.check(group, name, func() error {
			if !taken {
				return skip("the run's Policy was not taken")
			}
			return test()
		})
	}
	x.t.check(group, names[0], func() error {
		var err error
		if made, err = x.newPolicy(map[string]any{"person_commands": "disabled", "agent_connect": "allow", "agent_commands": "allow"}); err != nil {
			return err
		}
		if _, err := p.want(204, "PATCH", "/api/devices/"+x.id, map[string]any{"policy_id": made}); err != nil {
			return err
		}
		if err := x.held(made, time.Minute); err != nil {
			return err
		}
		taken = true
		return nil
	})

	step(names[1], func() error {
		return x.open(func(c *channel) error {
			err := c.terminalOn(80, 24)
			if reasonOf(err) != "not_allowed" {
				return fmt.Errorf("session.open answered %v, wanted not_allowed", err)
			}
			return nil
		})
	})

	step(names[2], func() error {
		agent, err := x.agentOn(x.id, "policy")
		if err != nil {
			return fmt.Errorf("connect: %v", err)
		}
		return agentRuns(agent, x.id, x.v.windows())
	})

	step(names[3], func() error {
		if err := x.setLevels(made, x.id, map[string]any{"person_commands": "allow", "person_screen_view": "disabled", "person_screen_control": "disabled", "person_files": "disabled"}); err != nil {
			return err
		}
		return x.open(func(c *channel) error {
			_, err := c.request("screen.start", map[string]any{"fps": 5}, 20*time.Second)
			if why := refusedAs(err, "Not allowed by Policy: person_screen_view is disabled."); why != nil {
				return fmt.Errorf("screen.start %v", why)
			}
			_, err = c.request("screen.control", map[string]any{}, 20*time.Second)
			if why := refusedAs(err, "Not allowed by Policy: person_screen_control is disabled."); why != nil {
				return fmt.Errorf("screen.control %v", why)
			}
			_, err = c.request("files.list", map[string]any{"path": x.tempDir()}, 20*time.Second)
			if why := refusedAs(err, "Not allowed by Policy: person_files is disabled."); why != nil {
				return fmt.Errorf("files.list %v", why)
			}
			return c.terminalOn(80, 24)
		})
	})

	step(names[4], func() error {
		if err := x.setLevels(made, x.id, map[string]any{"person_screen_view": "allow", "person_screen_control": "allow", "person_files": "allow",
			"agent_commands": "disabled", "agent_screen_view": "disabled", "agent_screen_control": "disabled", "agent_files": "disabled"}); err != nil {
			return err
		}
		agent, err := x.agentOn(x.id, "policy-off")
		if err != nil {
			return fmt.Errorf("connect: %v", err)
		}
		_, err = agent.tool("terminal_type", map[string]any{"device": x.id, "handle": agent.handle, "text": "echo nothing"})
		if why := refusedAs(err, "Not allowed by Policy: agent_commands is disabled."); why != nil {
			return fmt.Errorf("terminal_type %v", why)
		}
		_, err = agent.tool("screen_view", map[string]any{"device": x.id, "handle": agent.handle})
		if why := refusedAs(err, "Not allowed by Policy: agent_screen_view is disabled."); why != nil {
			return fmt.Errorf("screen_view %v", why)
		}
		return x.open(func(c *channel) error { return c.terminalOn(80, 24) })
	})

	step(names[5], func() error {
		if err := x.setLevels(made, x.id, map[string]any{"person_connect": "disabled", "agent_connect": "disabled"}); err != nil {
			return err
		}
		err := x.open(func(c *channel) error {
			_, err := c.request("channel.ping", map[string]any{}, 15*time.Second)
			return err
		})
		if why := refusedAs(err, "Not allowed by Policy: person_connect is disabled."); why != nil {
			return fmt.Errorf("a person's channel %v", why)
		}
		_, err = x.agentOn(x.id, "policy-connect")
		if why := refusedAs(err, "Not allowed by Policy: agent_connect is disabled."); why != nil {
			return fmt.Errorf("an agent's connect %v", why)
		}
		return nil
	})

	step(names[6], func() error {
		if err := x.setLevels(made, x.id, levels("allow", nil)); err != nil {
			return err
		}
		err := x.open(func(c *channel) error {
			if err := c.terminalOn(80, 24); err != nil {
				return fmt.Errorf("session.open: %v", err)
			}
			if _, err := c.request("files.list", map[string]any{"path": x.tempDir()}, 20*time.Second); err != nil {
				return fmt.Errorf("files.list: %v", err)
			}
			if !x.v.Desktop {
				return nil
			}
			_, _, err := c.screen(1, 20*time.Second)
			if err != nil {
				return err
			}
			if _, err := c.request("screen.control", map[string]any{}, 20*time.Second); err != nil {
				return fmt.Errorf("screen.control: %v", err)
			}
			return nil
		})
		if err != nil {
			return err
		}
		agent, err := x.agentOn(x.id, "policy-allow")
		if err != nil {
			return fmt.Errorf("connect: %v", err)
		}
		if err := agentRuns(agent, x.id, x.v.windows()); err != nil {
			return err
		}
		if x.v.Desktop {
			if got, err := agent.tool("screen_view", map[string]any{"device": x.id, "handle": agent.handle}); err != nil || got["image"] != true {
				return fmt.Errorf("screen_view answered %v %v", got, err)
			}
		}
		return nil
	})

	step(names[7], func() error {
		if _, err := x.policyCLI("updates off"); err != nil {
			return err
		}
		frozen = true
		// The Device looks at what the command line wrote every two seconds.
		time.Sleep(5 * time.Second)
		if _, err := p.want(204, "PATCH", "/api/policies/"+made, map[string]any{"person_commands": "disabled"}); err != nil {
			return err
		}
		time.Sleep(10 * time.Second)
		rows, err := p.list("/api/devices?id="+x.id, "devices")
		if err != nil || len(rows) != 1 {
			return fmt.Errorf("the Device did not read: %v", err)
		}
		if rows[0]["compliant"] != float64(0) {
			return fmt.Errorf("compliant is %v 10s after its Policy was edited with updates off, wanted 0", rows[0]["compliant"])
		}
		return x.open(func(c *channel) error {
			if err := c.terminalOn(80, 24); err != nil {
				return fmt.Errorf("the Policy held lets the Terminal open, but session.open answered %v", err)
			}
			return nil
		})
	})

	step(names[8], func() error {
		if !frozen {
			return skip("Policy updates were not turned off")
		}
		if _, err := x.policyCLI("get"); err != nil {
			return err
		}
		if err := x.held(made, time.Minute); err != nil {
			return err
		}
		err := x.open(func(c *channel) error { return c.terminalOn(80, 24) })
		if reasonOf(err) != "not_allowed" {
			return fmt.Errorf("session.open answered %v after Get Policy, wanted not_allowed", err)
		}
		if _, err := x.policyCLI("updates on"); err != nil {
			return err
		}
		frozen = false
		return nil
	})
}

// policyPrompts runs a temporary session on a Policy of the run's whose
// levels are prompt, and answers each question at the computer: on the
// session's terminal on Linux, on its window on Windows.
func (x *target) policyPrompts() {
	const group = "Policy"
	type prompt struct {
		name    string
		screen  bool
		test    func(t *temp) error
		skipped string
	}
	var t *temp
	var made string
	deny := func(do func() error, question, label string) error {
		err := t.asked(do, question, "n", "Deny")
		if reasonOf(err) != "declined" && !strings.Contains(fmt.Sprint(err), "User refused.") {
			return fmt.Errorf("denied at the computer, the call answered %v", err)
		}
		return nil
	}
	allow := func(do func() error, question, key, label string) error {
		if err := t.asked(do, question, key, label); err != nil {
			return fmt.Errorf("allowed at the computer, the call answered %v", err)
		}
		return nil
	}
	prompts := []prompt{
		{name: "prompt: the Terminal is asked about at the computer; Deny refuses it, Allow opens it", test: func(t *temp) error {
			return t.open(func(c *channel) error {
				open := func() error {
					_, err := c.request("session.open", map[string]any{"cols": 80, "rows": 24}, 70*time.Second)
					return err
				}
				if err := deny(open, "wants to use the Shell.", "Deny"); err != nil {
					return err
				}
				return allow(open, "wants to use the Shell.", "y", "Allow")
			})
		}},
		{name: "prompt: files are asked about at the computer; Deny refuses them, Allow lists them", test: func(t *temp) error {
			return t.open(func(c *channel) error {
				list := func() error {
					_, err := c.request("files.list", map[string]any{"path": x.tempDir()}, 70*time.Second)
					return err
				}
				if err := deny(list, "wants to use the files on this computer.", "Deny"); err != nil {
					return err
				}
				return allow(list, "wants to use the files on this computer.", "y", "Allow")
			})
		}},
		{name: "prompt: the screen is asked about at the computer", screen: true, test: func(t *temp) error {
			return t.open(func(c *channel) error {
				start := func() error {
					_, err := c.request("screen.start", map[string]any{"fps": 5, "quality": 40}, 70*time.Second)
					return err
				}
				if err := deny(start, "wants to see the screen.", "Deny"); err != nil {
					return err
				}
				if err := allow(start, "wants to see the screen.", "v", "View"); err != nil {
					return err
				}
				control := func() error { _, err := c.request("screen.control", map[string]any{}, 70*time.Second); return err }
				return allow(control, "wants to control the screen.", "c", "View and Control")
			})
		}},
		{name: "prompt: an agent is asked about apart from a person: its Terminal waits on its own question", test: func(t *temp) error {
			agent, err := x.agentOn(t.id, "prompt")
			if err != nil {
				return fmt.Errorf("connect: %v", err)
			}
			return allow(func() error { return agentRuns(agent, t.id, x.v.windows()) }, "An agent acting for", "y", "Allow")
		}},
		{name: "prompt: an agent's screenshot is asked about at the computer", screen: true, test: func(t *temp) error {
			agent, err := x.agentOn(t.id, "prompt-screen")
			if err != nil {
				return fmt.Errorf("connect: %v", err)
			}
			return allow(func() error {
				got, err := agent.tool("screen_view", map[string]any{"device": t.id, "handle": agent.handle})
				if err == nil && got["image"] != true {
					err = fmt.Errorf("screen_view answered %v", got)
				}
				return err
			}, "wants to see the screen.", "v", "View")
		}},
		{name: "prompt: connect is asked about at the computer; Deny refuses a person, Allow lets them in", test: func(t *temp) error {
			if err := x.setLevels(made, t.id, map[string]any{"person_connect": "prompt"}); err != nil {
				return err
			}
			ping := func() error {
				return t.open(func(c *channel) error {
					_, err := c.request("channel.ping", map[string]any{}, 15*time.Second)
					return err
				})
			}
			if err := deny(ping, "wants to connect to this computer.", "Deny"); err != nil {
				return err
			}
			return allow(ping, "wants to connect to this computer.", "y", "Allow")
		}},
	}
	all := func(why string) {
		for _, p := range prompts {
			x.t.check(group, p.name, func() error { return skip(why) })
		}
	}
	if err := x.needs("device", "ssh"); err != nil {
		all(err.Error())
		return
	}
	var err error
	made, err = x.newPolicy(levels("prompt", map[string]any{"person_connect": "allow", "agent_connect": "allow", "person_elevate": "disabled", "agent_elevate": "disabled"}))
	if err == nil {
		t, err = x.startTemp(x.person(), made)
	}
	if err != nil {
		x.t.check(group, prompts[0].name, func() error { return fmt.Errorf("the temporary session to ask on: %v", err) })
		for _, p := range prompts[1:] {
			x.t.check(group, p.name, func() error { return skip("no temporary session to ask on") })
		}
		return
	}
	defer t.end()
	for _, p := range prompts {
		x.t.check(group, p.name, func() error {
			if p.screen && !x.v.windows() {
				if !x.v.Desktop {
					return skip("headless")
				}
				if strings.Contains(p.name, "agent") {
					return skip("on Linux a screen question is answered only on the seat's own window, which nothing here can press, and an agent's call ends before the minute it waits")
				}
				return x.screenAskedUnanswered()
			}
			return p.test(t)
		})
	}
}

// screenAskedUnanswered puts the install on a Policy whose Screen View is
// prompt and starts the screen: the Device says it is asking at the computer,
// and with nobody to answer, refuses once the minute is up. A temporary
// session over ssh has no screen, and the seat's window, where the question
// is shown, is not one this run can press on Wayland, so the question is
// left unanswered.
func (x *target) screenAskedUnanswered() error {
	p := x.acc.person
	own := fmt.Sprint(x.row["policy_id"])
	made, err := x.newPolicy(map[string]any{"person_screen_view": "prompt", "person_screen_control": "prompt"})
	if err != nil {
		return err
	}
	if _, err := p.want(204, "PATCH", "/api/devices/"+x.id, map[string]any{"policy_id": made}); err != nil {
		return err
	}
	defer func() {
		p.want(204, "PATCH", "/api/devices/"+x.id, map[string]any{"policy_id": own})
		x.held(own, time.Minute)
	}()
	if err := x.held(made, time.Minute); err != nil {
		return err
	}
	return x.open(func(c *channel) error {
		id, err := c.ch.Call("screen.start", map[string]any{"fps": 5})
		if err != nil {
			return err
		}
		c.mu.Lock()
		if c.calls == nil {
			c.calls = map[int64]string{}
		}
		c.calls[id] = "screen.start"
		c.mu.Unlock()
		waited := false
		var answer error
		err = c.until("the screen's answer", 80*time.Second, func(f frame) (bool, error) {
			if f.method == "ask.waiting" {
				waited = true
			}
			if f.reply && f.id == id {
				answer = f.err
				return true, nil
			}
			return false, nil
		})
		if err != nil {
			return err
		}
		if !waited {
			return errors.New("no ask.waiting: the Device did not say it was asking at the computer")
		}
		if why := refusedAs(answer, "User did not respond."); why != nil {
			return fmt.Errorf("unanswered, screen.start %v", why)
		}
		return note("asked, and refused unanswered after a minute")
	})
}
