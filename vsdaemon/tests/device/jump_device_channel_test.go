package device_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/device"
)

// A channel for a Jump Device was let onto something else: nothing it says
// reaches this computer, whatever its Policy allows, and only the connection
// and the channel's own upkeep are taken.
func TestJumpDeviceChannelReachesNothingHere(t *testing.T) {
	d := device.New(device.Config{})
	c := &device.Channel{ChannelID: "c", Allow: lanes.NewAllowance(), Inbox: lanes.NewQueue[device.Inbound](),
		JumpDevice: &wire.JumpDevice{ID: "mch_r", Protocol: "ssh"}}
	for _, method := range []string{
		"screen.control", "screens.list", "screens.update",
		"files.list", "files.get", "files.put", "files.delete", "chat.create",
		"elevation.create", "audio.start",
	} {
		frame, err := wire.Message(wire.AudiencePerson, method, map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		d.Heard(c, frame)
		if in, ok := c.Inbox.Get(); ok {
			t.Errorf("%s was taken: %v", method, in)
		}
	}
	d.Heard(c, wire.Framed(wire.FrameFile, []byte("chunk")))
	if _, ok := c.Inbox.Get(); ok {
		t.Error("a file's bytes were taken")
	}
	for _, method := range []string{"session.open", "session.size", "session.leave", "session.clear", "screen.start", "screen.stop", "screen.ask", "screen.full", "channel.input", "clipboard.read", "clipboard.update", "channel.heartbeat",
		// An agent's read, view, and use of the Jump Device's own page or
		// desktop, asked on the channel as a page may ask it.
		"screen.read", "screen.view", "screen.use"} {
		frame, _ := wire.Message(wire.AudiencePerson, method, map[string]any{})
		d.Heard(c, frame)
		if in, ok := c.Inbox.Get(); !ok || in.M.Method != method {
			t.Errorf("%s was not taken", method)
		}
	}
	d.Heard(c, wire.SessionFrame([]byte("ls")))
	if in, ok := c.Inbox.Get(); !ok || string(in.Body) != "ls" {
		t.Error("what was typed was not taken")
	}
}

// A channel for this Device types into its Terminal the same way.
func TestSessionBytesOnThisDevice(t *testing.T) {
	d := device.New(device.Config{})
	c := &device.Channel{ChannelID: "c", Allow: lanes.NewAllowance(), Inbox: lanes.NewQueue[device.Inbound]()}
	d.Heard(c, wire.SessionFrame([]byte("ls")))
	if in, ok := c.Inbox.Get(); !ok || string(in.Body) != "ls" {
		t.Error("not taken")
	}
}

// An RDP Jump Device's desktop is its screen: a channel opened for one answers
// View and Control from the Jump Device's own Policy, so the Connect page shows
// the desktop rather than "Not allowed.". Files and Elevate are never a
// Jump Device's.
func TestRDPJumpDeviceOpensWithItsScreenLevels(t *testing.T) {
	d, _ := askingDaemon(true, wire.PolicyForDevice{PersonConnect: wire.LevelAllow, JumpServer: wire.LevelAllow})
	d.JumpDevices().Set([]wire.JumpDevice{{ID: "mch_rdp", Protocol: "rdp", Name: "Proxmox",
		Policy: wire.PolicyForDevice{PersonConnect: wire.LevelAllow, PersonScreenView: wire.LevelAllow, PersonScreenControl: wire.LevelAllow, PersonFiles: wire.LevelAllow}}}, true)
	p := opening(t, "w1", wire.AudiencePerson, "usr_maya")
	p.JumpDevice = "mch_rdp"
	ok, err := d.OpenChannel(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.CloseChannel("w1", nil)
	if ok.View != wire.LevelAllow || ok.Control != wire.LevelAllow || ok.Files != wire.LevelOff || ok.Elevate != wire.LevelOff {
		t.Fatalf("opened with view %s, control %s, files %s, elevate %s", ok.View, ok.Control, ok.Files, ok.Elevate)
	}
}

// An agent's asks on a Jump Device's channel, Web, RDP or SSH, are held to the Jump
// Device's own Policy and never reach the computer carrying it: nobody there
// is asked. What its protocol does not have is unavailable; what it has needs
// somebody signed in first, and names the tool that signs in.
func TestAgentAsksOnJumpDeviceNeverReachThisComputer(t *testing.T) {
	d, ui := askingDaemon(true, wire.PolicyForDevice{AgentConnect: wire.LevelAllow, JumpServer: wire.LevelAllow,
		AgentScreenView: wire.LevelPrompt, AgentScreenControl: wire.LevelPrompt, AgentCommands: wire.LevelPrompt})
	own := wire.PolicyForDevice{AgentConnect: wire.LevelAllow, AgentScreenView: wire.LevelAllow, AgentScreenControl: wire.LevelAllow, AgentCommands: wire.LevelAllow}
	d.JumpDevices().Set([]wire.JumpDevice{{ID: "mch_rdp", Protocol: "rdp", Name: "Proxmox", Policy: own},
		{ID: "mch_ssh", Protocol: "ssh", Name: "Proxmox SSH", Policy: own},
		{ID: "mch_web", Protocol: "http", Name: "Printer", Policy: own},
		{ID: "mch_off", Protocol: "ssh", Name: "Locked", Policy: wire.PolicyForDevice{AgentConnect: wire.LevelAllow}}}, true)
	asks := []struct{ jumpDevice, method, params, code string }{
		{"mch_rdp", "screen.read", ``, "sign_in"},
		{"mch_rdp", "screen.view", ``, "sign_in"},
		{"mch_rdp", "screen.use", `{"actions":[{"type":"move","x":0.5,"y":0.5}]}`, "sign_in"},
		{"mch_rdp", "clipboard.read", `{}`, "sign_in"},
		{"mch_rdp", "screens.list", `{}`, "on_jump_device"},
		{"mch_rdp", "terminal.type", `{"text":"ls"}`, "on_jump_device"},
		{"mch_rdp", "chat.create", `{"text":"hi"}`, "on_jump_device"},
		{"mch_ssh", "terminal.type", `{"text":"ls"}`, "sign_in"},
		{"mch_ssh", "terminal.read", ``, "sign_in"},
		{"mch_ssh", "screen.read", ``, "on_jump_device"},
		{"mch_ssh", "screen.view", ``, "on_jump_device"},
		{"mch_ssh", "sign_in.create", `{"user":"root"}`, "no_secret"},
		{"mch_ssh", "sign_in.create", `{"password":"x"}`, "no_user"},
		{"mch_web", "sign_in.create", `{"user":"root","password":"x"}`, "no_sign_in"},
		{"mch_web", "terminal.type", `{"text":"ls"}`, "on_jump_device"},
		{"mch_off", "terminal.type", `{"text":"ls"}`, string(wire.CodeNotAllowed)},
		{"mch_off", "sign_in.create", `{"user":"root","password":"x"}`, string(wire.CodeNotAllowed)},
	}
	opened := map[string]string{}
	for _, ask := range asks {
		id, ok := opened[ask.jumpDevice]
		if !ok {
			id = fmt.Sprint("a", len(opened))
			p := opening(t, id, wire.AudienceAgent, "usr_maya")
			p.JumpDevice = ask.jumpDevice
			if _, err := d.OpenChannel(p); err != nil {
				t.Fatal(err)
			}
			defer d.CloseChannel(id, nil)
			opened[ask.jumpDevice] = id
		}
		_, err := agentAsk(d, id, ask.method, json.RawMessage(ask.params))
		if !errors.Is(err, wire.Coded(wire.Code(ask.code), "")) {
			t.Errorf("%s on %s answered %v, not %s", ask.method, ask.jumpDevice, err, ask.code)
		}
	}
	select {
	case q := <-ui.asked:
		t.Fatalf("the person at the computer was asked %+v", q)
	default:
	}
}
