package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ---- MCP: the tools on a held Device ----

func (x *target) mcpTools() {
	const group = "MCP"
	x.check(group, "the held Device's tools answer: people, chat, devices", []string{"device"}, func() error {
		if err := x.allowed("agent_connect"); err != nil {
			return err
		}
		agent, err := x.agentOn(x.id, "tools")
		if err != nil {
			return fmt.Errorf("connect: %v", err)
		}
		people, err := agent.tool("people_list", map[string]any{"device": x.id, "handle": agent.handle})
		if err != nil {
			return fmt.Errorf("people_list: %v", err)
		}
		if raw, _ := json.Marshal(people); !strings.Contains(string(raw), `"user_id":"`+x.acc.userID+`"`) {
			return fmt.Errorf("people_list does not name the agent's account: %.200s", raw)
		}
		line := "smoke chat " + lower(6)
		if _, err := agent.tool("chat_create", map[string]any{"device": x.id, "handle": agent.handle, "text": line}); err != nil {
			return fmt.Errorf("chat_create: %v", err)
		}
		if _, err := agent.tool("chat_list", map[string]any{"device": x.id, "handle": agent.handle}); err != nil {
			return fmt.Errorf("chat_list: %v", err)
		}
		list, err := agent.tool("devices_list", map[string]any{"id": x.id})
		if err != nil {
			return fmt.Errorf("devices_list: %v", err)
		}
		if raw, _ := json.Marshal(list); !strings.Contains(string(raw), x.id) {
			return fmt.Errorf("devices_list does not list %s: %.200s", x.id, raw)
		}
		return nil
	})

	x.check(group, "the screen's tools: screens_list, screen_read, screen_use, the clipboard both ways", []string{"device", "desktop"}, func() error {
		for _, f := range []string{"agent_connect", "agent_screen_view", "agent_screen_control"} {
			if err := x.allowed(f); err != nil {
				return err
			}
		}
		agent, err := x.agentOn(x.id, "screen-tools")
		if err != nil {
			return fmt.Errorf("connect: %v", err)
		}
		screens, err := agent.tool("screens_list", map[string]any{"device": x.id, "handle": agent.handle})
		if err != nil {
			return fmt.Errorf("screens_list: %v", err)
		}
		if list, _ := screens["screens"].([]any); len(list) == 0 {
			return fmt.Errorf("screens_list answered %v", screens)
		}
		tree, err := agent.tool("screen_read", map[string]any{"device": x.id, "handle": agent.handle})
		if err != nil {
			return fmt.Errorf("screen_read: %v", err)
		}
		if elems, _ := tree["elements"].([]any); len(elems) == 0 {
			return fmt.Errorf("screen_read answered no elements: %v", tree)
		}
		used, err := agent.tool("screen_use", map[string]any{"device": x.id, "handle": agent.handle, "actions": []any{map[string]any{"type": "move", "x": 0.5, "y": 0.5}}})
		if err != nil || used["ok"] != true {
			return fmt.Errorf("screen_use answered %v %v", used, err)
		}
		mark := "smoke-agent-clip-" + lower(6)
		before, _ := agent.tool("clipboard_read", map[string]any{"device": x.id, "handle": agent.handle})
		if _, err := agent.tool("clipboard_update", map[string]any{"device": x.id, "handle": agent.handle, "text": mark}); err != nil {
			return fmt.Errorf("clipboard_update: %v", err)
		}
		if was, _ := before["text"].(string); was != "" {
			defer agent.tool("clipboard_update", map[string]any{"device": x.id, "handle": agent.handle, "text": was})
		}
		read, err := agent.tool("clipboard_read", map[string]any{"device": x.id, "handle": agent.handle})
		if err != nil {
			return fmt.Errorf("clipboard_read: %v", err)
		}
		if read["text"] != mark {
			return fmt.Errorf("clipboard_read answered %v, wrote %q", read, mark)
		}
		return nil
	})
}

// ---- Network: what the Device rides out ----

// netDrop takes the VM's network away for some seconds and gives it back, in
// a job of its own on the VM: ssh goes with the network.
func (x *target) netDrop(seconds int) error {
	if x.v.windows() {
		_, err := x.v.powershell(fmt.Sprintf(`$n = 'smoke-netdrop-%s'
$a = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument '-NoProfile -Command "$i = (Get-NetAdapter | Where-Object Status -eq Up | Select-Object -First 1).Name; Disable-NetAdapter -Name $i -Confirm:$false; Start-Sleep %d; Enable-NetAdapter -Name $i -Confirm:$false"'
Register-ScheduledTask -TaskName $n -Action $a -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
Start-ScheduledTask -TaskName $n`, lower(6), seconds))
		return err
	}
	_, err := x.v.ssh(fmt.Sprintf(`i=$(ip -o route show default | awk '{print $5; exit}'); sudo -n systemd-run --unit smoke-netdrop-%s sh -c "ip link set dev $i down; sleep %d; ip link set dev $i up"`, lower(6), seconds))
	return err
}

func (x *target) network2() {
	const group = "Network"
	x.check(group, "the network dropped and back", []string{"device", "ssh"}, func() error {
		x.refresh()
		was := toFloat(firstConnection(x.row)["online_since"])
		if err := x.netDrop(30); err != nil {
			return err
		}
		time.Sleep(35 * time.Second)
		if x.v.windows() {
			defer x.v.powershell(`Get-ScheduledTask smoke-netdrop-* -ErrorAction SilentlyContinue | Unregister-ScheduledTask -Confirm:$false`)
		}
		var err error
		for deadline := time.Now().Add(4 * time.Minute); time.Now().Before(deadline); time.Sleep(5 * time.Second) {
			err = x.open(func(c *channel) error {
				_, err := c.request("channel.ping", map[string]any{}, 15*time.Second)
				return err
			})
			if err == nil {
				x.refresh()
				if toFloat(firstConnection(x.row)["online_since"]) > was {
					return note("connected again after the drop")
				}
				return note("the connection rode out the drop")
			}
		}
		return fmt.Errorf("no channel answered within 4m of the network coming back: %v", err)
	})
	x.check(group, "the app server restarted", []string{"device"}, func() error {
		return skip("the app server runs on a host the run cannot reach: nothing here restarts it")
	})
	x.check(group, "sleep and resume", []string{"device", "ssh"}, func() error {
		if x.v.windows() {
			return skip("lab: the VM offers no sleep state (powercfg /a)")
		}
		return skip("lab: a VM put to sleep here has no tested way to wake, and the run has no hypervisor to wake it")
	})
}

// ---- Elevation, on Linux ----

func (x *target) elevationLinux() {
	const group = "Elevation"
	x.check(group, "from a standard user: Elevate is off, and Install asks for root", []string{"device", "ssh"}, func() error {
		t, err := x.startTemp(x.person(), fmt.Sprint(x.row["policy_id"]))
		if err != nil {
			return err
		}
		defer t.end()
		err = t.open(func(c *channel) error {
			if c.ch.Elevate != "off" {
				return fmt.Errorf("the channel opened with Elevate %q, wanted off", c.ch.Elevate)
			}
			if _, err := c.request("elevation.create", map[string]any{"mode": "prompt"}, 20*time.Second); err == nil {
				return errors.New("elevation.create was let in on Linux")
			}
			return nil
		})
		if err != nil {
			return err
		}
		return x.acc.person.refused(409, "Install requires root.", "POST", "/api/devices/"+t.id+"/install", map[string]any{})
	})
	for _, n := range []string{"an elevated session survives a reboot", "an elevated session ends cleanly and leaves nothing"} {
		x.check(group, n, []string{"device"}, func() error {
			return skip("Linux has no elevated sessions: only Windows elevates")
		})
	}
}
