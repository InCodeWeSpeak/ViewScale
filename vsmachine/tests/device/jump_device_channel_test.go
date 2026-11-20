package device_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/device"
)

// A channel for a Jump Device was let onto something else: nothing it says
// reaches this computer, whatever its Policy allows, and only the connection
// and the channel's own upkeep are taken.
func TestJumpDeviceChannelReachesNothingHere(t *testing.T) {
	d := device.New(device.Config{})
	c := &device.Channel{ChannelID: "c", Allow: lanes.NewAllowance(), Inbox: lanes.NewQueue[device.Inbound](),
		JumpDevice: &wire.JumpDevice{ID: "mch_r", Protocol: "ssh"}}
	for _, method := range []string{
		"screen.control", "screen.view", "screen.use", "channel.screens",
		"files.list", "files.get", "files.put", "files.delete", "chat.say",
		"device.elevate", "audio.start",
	} {
		frame, err := wire.Message(method, map[string]any{})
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
	for _, method := range []string{"session.open", "session.size", "session.leave", "session.reset", "screen.start", "screen.stop", "screen.ask", "screen.full", "channel.input", "channel.clipboard", "channel.heartbeat"} {
		frame, _ := wire.Message(method, map[string]any{})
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

// A web Jump Device's page is its screen: a channel opened for one answers View
// and Control from the Jump Device's own Policy, so the Connect page shows the
// page rather than "Not allowed.". Files and Elevate are never an
// Jump Device's.
func TestWebJumpDeviceOpensWithItsScreenLevels(t *testing.T) {
	d, _ := askingDaemon(true, wire.PolicyForDevice{PersonConnect: wire.LevelAllow, JumpServer: wire.LevelAllow})
	d.JumpDevices().Set([]wire.JumpDevice{{ID: "mch_web", Protocol: "web", Name: "Proxmox",
		Policy: wire.PolicyForDevice{PersonConnect: wire.LevelAllow, PersonScreenView: wire.LevelAllow, PersonScreenControl: wire.LevelAllow, PersonFiles: wire.LevelAllow}}}, true)
	p := opening(t, "w1", wire.AudiencePerson, "usr_maya")
	p.JumpDevice = "mch_web"
	ok, err := d.OpenChannel(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.CloseChannel("w1", nil)
	if ok.View != wire.LevelAllow || ok.Control != wire.LevelAllow || ok.Files != wire.LevelOff || ok.Elevate != wire.LevelOff {
		t.Fatalf("opened with view %s, control %s, files %s, elevate %s", ok.View, ok.Control, ok.Files, ok.Elevate)
	}
}

// An agent's screen, screens, clipboard and Terminal asks on a Jump Device's
// channel, web or SSH, never reach the computer carrying it: they are refused
// as unavailable on a Jump Device, before anybody at that computer is asked.
func TestAgentAsksOnJumpDeviceNeverReachThisComputer(t *testing.T) {
	d, ui := askingDaemon(true, wire.PolicyForDevice{AgentConnect: wire.LevelAllow, JumpServer: wire.LevelAllow,
		AgentScreenView: wire.LevelPrompt, AgentScreenControl: wire.LevelPrompt, AgentCommands: wire.LevelPrompt})
	own := wire.PolicyForDevice{AgentConnect: wire.LevelAllow, AgentScreenView: wire.LevelAllow, AgentScreenControl: wire.LevelAllow, AgentCommands: wire.LevelAllow}
	d.JumpDevices().Set([]wire.JumpDevice{{ID: "mch_web", Protocol: "web", Name: "Proxmox", Policy: own},
		{ID: "mch_ssh", Protocol: "ssh", Name: "Proxmox SSH", Policy: own}}, true)
	for i, jumpDevice := range []string{"mch_web", "mch_ssh"} {
		id := fmt.Sprint("a", i)
		p := opening(t, id, wire.AudienceAgent, "usr_maya")
		p.JumpDevice = jumpDevice
		if _, err := d.OpenChannel(p); err != nil {
			t.Fatal(err)
		}
		defer d.CloseChannel(id, nil)
		for _, ask := range []struct{ method, params string }{
			{"screen.view", ``},
			{"screen.use", `{"actions":[{"type":"move","x":0.5,"y":0.5}]}`},
			{"channel.screens", `{}`},
			{"channel.clipboard", `{}`},
			{"session.type", `{"text":"ls"}`},
			{"session.read", ``},
		} {
			_, err := d.AgentAsk(wire.AgentAskParams{ChannelID: id, Method: ask.method, Params: json.RawMessage(ask.params)})
			if !errors.Is(err, wire.Coded("on_jump_device", "")) {
				t.Errorf("%s on %s answered %v", ask.method, jumpDevice, err)
			}
		}
	}
	select {
	case q := <-ui.asked:
		t.Fatalf("the person at the computer was asked %+v", q)
	default:
	}
}
