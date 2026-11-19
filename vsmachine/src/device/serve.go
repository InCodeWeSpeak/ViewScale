package device

import (
	"context"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/elevate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/gate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/uplink"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/viewing"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/appliance"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/helper"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/install"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lifecycle"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/policy"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
)

// Config is what a daemon is built from: the Device it is, where it dials,
// and what it reaches on this computer.
type Config struct {
	// Role is what this process is.
	Role      role.Role
	Version   string
	Keys      host.Store
	Held      *host.Config
	Seed      []byte
	AppServer string
	// Mode is how this Device runs.
	Mode Mode
	// UI asks the person at the computer; a Window draws besides. Nil is
	// Window's, made with the daemon to act on.
	UI     UI
	Window func(Controls) UI
	// Services is the computer's service manager. Nil is the real one.
	Services install.Services
	// Children are the copies the service runs in people's sessions. Nil is
	// none.
	Children Children
	// Desktop is the session being drawn, as this process reaches it: through
	// Children's copy for the computer's service, its own otherwise.
	Desktop desktop.Desktop
	// Context ends the daemon as an interrupt does. Nil runs until one.
	Context context.Context
}

// Mode is how this Device runs, which decides how it ends.
type Mode uint8

const (
	// Temporary is a temporary session: its key lives in memory only, and it
	// says its window closed when it stops.
	Temporary Mode = iota
	// Installed is a Device installed for the computer.
	Installed
	// Uninstalling is an install run just long enough to tell the app server
	// it is uninstalled.
	Uninstalling
)

// Children are the copies of this program the service runs in people's
// sessions, as the daemon starts, moves and stops them.
type Children interface {
	// Start starts them, their windows' chat answered by chat. StartSeat starts
	// the seat's helper alone, for a temporary session run as root.
	Start(chat helper.Chat)
	StartSeat(chat helper.Chat)
	// Unpin has an elevated session's helper follow the console.
	Unpin()
	Stop()
	// Chatting is whether a copy's window has asked for the chat.
	Chatting() bool
}

// New builds a Daemon from cfg and starts nothing: no window, no log, no
// socket. RunDaemon is New and the run; a test builds one with it to use
// without running it.
func New(cfg Config) *Daemon {
	held := cfg.Held
	if held == nil {
		held = &host.Config{}
	}
	if cfg.Desktop == nil {
		cfg.Desktop = desktop.Local{}
	}
	d := &Daemon{
		version: cfg.Version, appServer: cfg.AppServer, deviceID: held.DeviceID,
		seed: cfg.Seed, store: cfg.Keys, policy: policy.Open(cfg.Keys.Dir), installed: cfg.Mode != Temporary,
		services: cfg.Services, role: cfg.Role,
		children: cfg.Children, chatLog: chat.New(), Ui: cfg.UI,
	}
	if d.services == nil {
		d.services = install.System{Role: cfg.Role}
	}
	if held.ServerPublicKey != "" {
		key := held.ServerPublicKey
		d.serverPublicKey.Store(&key)
	}
	d.gate = gate.New(d.policy, asker{d})
	d.screen = viewing.New(cfg.Desktop, d.gate)
	d.elevate = elevate.New(elevate.Config{Role: cfg.Role, Services: d.services, Held: d.held(), Seed: cfg.Seed,
		Level:   func(a wire.Audience, k wire.Kind) wire.Level { return d.gate.Level(a, k) },
		Session: d.isSession, End: func(r lifecycle.Reason) { d.life.End(r) }, EndSession: d.endElevatedSession})
	d.appliances = appliance.NewList(cfg.Keys.Dir, func() bool { return d.gate.Level(wire.AudiencePerson, wire.KindRoute) != wire.LevelOff },
		func(state wire.RoutedStateParams) { d.send(wire.Notify("routed.state", state)) })
	d.terminal = terminal.New(d.appliances, d.chatLog)
	d.talk = chat.NewTalk(d.chatLog, d.chatParties, func(who, text string) {
		if w, drawn := d.Ui.(Window); drawn {
			w.Notify(who, text, d.children != nil && d.children.Chatting())
		}
	})
	d.up = uplink.New(cfg.AppServer, "/api/daemon/"+held.DeviceID+"/connect", d.signedConnect, d)
	d.elevatedSession.Store(held.ElevatedSession)
	d.reg.open, d.reg.pending = map[string]*Channel{}, map[string]*Channel{}
	d.uninstalling = cfg.Mode == Uninstalling
	return d
}

// RunDaemon builds the one daemon and runs it until it ends, and answers the
// code the process ends with.
func RunDaemon(cfg Config) int {
	ident, err := host.IdentityFrom(cfg.Seed)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	}
	d := New(cfg)
	d.ident = ident
	keys := cfg.Keys
	d.life = lifecycle.New(lifecycle.Config{Device: d, Keys: keys, Services: d.services, Children: cfg.Children,
		Role: cfg.Role, Session: cfg.Mode == Temporary, Installed: cfg.Mode != Temporary})
	// The window is handed the daemon to draw for.
	// The chat log first: the window is handed the daemon to draw for.
	if d.Ui == nil && cfg.Window != nil {
		d.Ui = cfg.Window(d)
	}
	audit.Use(audit.Open(keys.LogDir(), d.Ui.Log))
	audit.System("Started. Version " + cfg.Version + ".")
	// The service's copies in people's sessions, once there is a daemon for
	// their links to reach.
	switch {
	case cfg.Children == nil:
	case cfg.Role.Service():
		cfg.Children.Start(d.WindowChat())
	case cfg.Role.Outside():
		cfg.Children.StartSeat(d.WindowChat())
	}

	parent := cfg.Context
	if parent == nil {
		parent = context.Background()
	}
	ctx, release := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer release()
	d.run.mu.Lock()
	d.run.end, d.run.ctx = release, ctx
	d.run.mu.Unlock()
	// A Device somebody runs in their own session draws its own chat window,
	// watched until the run ends; an installed one is drawn by the copy in the
	// session being used, which starts its own watch when it dials in. One
	// handed a UI draws nothing.
	if w, drawn := d.Ui.(Window); drawn {
		w.Start(ctx)
	}
	// A temporary session starts waiting for somebody to connect as it joins.
	d.reg.mu.Lock()
	d.aloneSince()
	d.reg.mu.Unlock()
	if d.uninstalling {
		// The app server may be unreachable, or this Device already archived.
		go func() {
			select {
			case <-ctx.Done():
			case <-time.After(20 * time.Second):
				fmt.Println("The app server could not be told, so this computer's key was removed anyway.")
				d.life.End(lifecycle.Uninstalled)
			}
		}()
	}
	// An interrupt, or the service manager stopping it, ends it as it ends when
	// it is stopped; anything that ended it first has said what it had to.
	go func() {
		<-ctx.Done()
		d.life.End(lifecycle.Stopped)
	}()
	d.up.Run(ctx)
	<-d.life.Ended()
	// Ended for nobody being connected: the app server has been told, and the
	// window says so before it goes.
	if w, drawn := d.Ui.(Window); drawn && d.endedAlone.Load() {
		fmt.Println("Session ended.")
		w.Note("Session ended.")
	}
	return d.life.Code()
}
