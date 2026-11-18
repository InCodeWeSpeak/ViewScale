package device

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"context"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/elevate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/gate"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/talk"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/viewing"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/chat"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/install"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lifecycle"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/policy"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/route"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/routes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
)

// Config is what a daemon is built from: the Device it is, where it dials,
// and what it reaches on this computer.
type Config struct {
	// Role is what this process is.
	Role      role.Role
	Version   string
	Keys      host.Store
	Held      *host.Credentials
	Seed      []byte
	AppServer string
	// Installed is a Device installed for the computer; Ending is what the app
	// server is told when this process stops, empty for an install.
	Installed bool
	Ending    string
	// UI asks the person at the computer. Nil is this computer's own window,
	// drawn here or by the copy in the session being used.
	UI window.UI
	// Services is the computer's service manager. Nil is the real one.
	Services install.Services
	// Children are the copies the service runs in people's sessions. Nil is
	// none.
	Children Children
	// Desktop is the session being drawn, as this process reaches it: through
	// Children's helper for the computer's service. The zero value is this
	// process's own.
	Desktop desktop.Desktop
	// Context ends the daemon as an interrupt does. Nil runs until one.
	Context context.Context
}

// Children are the copies of this program the service runs in people's
// sessions, as the daemon starts, moves and stops them.
type Children interface {
	// Start starts them, their chat links answered by chat. StartSeat starts
	// the seat's helper alone, for a temporary session run as root.
	Start(chat bridge.Chat)
	StartSeat(chat bridge.Chat)
	// Unpin has an elevated session's helper follow the console.
	Unpin()
	Stop()
	// Chatting is whether a window's chat link is open.
	Chatting() bool
}

// New builds a Daemon from cfg and starts nothing: no window, no log, no
// socket. RunDaemon is New and the run; a test builds one with it to use
// without running it.
func New(cfg Config) *Daemon {
	held := cfg.Held
	if held == nil {
		held = &host.Credentials{}
	}
	d := &Daemon{
		version: cfg.Version, appServer: cfg.AppServer, deviceID: held.DeviceID,
		seed: cfg.Seed, store: cfg.Keys, policy: policy.Open(cfg.Keys.Dir), installed: cfg.Installed,
		services: cfg.Services, role: cfg.Role,
		children: cfg.Children, chatLog: chat.New(), Ui: cfg.UI,
	}
	if d.services == nil {
		d.services = install.System{Role: cfg.Role}
	}
	if held.ServerKey != "" {
		key := held.ServerKey
		d.serverKey.Store(&key)
	}
	d.gate = gate.New(d.policy, asker{d})
	d.screen = viewing.New(cfg.Role, cfg.Desktop, d.gate)
	d.hostKeys = route.OpenHostKeys(cfg.Keys.Dir)
	d.elevate = elevate.New(elevate.Config{Role: cfg.Role, Services: d.services, Held: d.held(), Seed: cfg.Seed,
		Level:   func(a wire.Audience, k wire.Kind) wire.Level { return d.gate.Level(a, k) },
		Session: d.isSession, End: func(r lifecycle.Reason) { d.life.End(r) }, EndSession: d.endElevatedSession})
	d.terminal = terminal.New(d.hostKeys, d.chatLog)
	d.talk = talk.New(d.chatLog, d.chatParties, func() bool { return d.children != nil && d.children.Chatting() })
	d.routes = routes.New(func() bool { return d.gate.Level(wire.AudiencePerson, wire.KindRoute) != wire.LevelOff },
		func(state wire.RoutedStateParams) { d.send(wire.Notify("routed.state", state)) })
	d.elevatedSession.Store(held.ElevatedSession)
	d.reg.open, d.reg.pending = map[string]*Channel{}, map[string]*Channel{}
	d.uninstalling = cfg.Ending == "uninstalled"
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
		Role: cfg.Role, Session: cfg.Ending == "window-closed", Installed: cfg.Installed})
	// The window is handed the daemon to draw for.
	// The chat log first: the window is handed the daemon to draw for.
	if d.Ui == nil {
		d.Ui = window.NewUI(d)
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
	d.up.mu.Lock()
	d.up.end, d.up.run = release, ctx
	d.up.mu.Unlock()
	// A Device somebody runs in their own session draws its own chat window,
	// watched until the run ends; an installed one is drawn by the copy in the
	// session being used, which starts its own watch when it dials in. One
	// handed a UI draws nothing.
	if cfg.UI == nil {
		window.StartChatWindow(ctx)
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
	d.serve(ctx)
	<-d.life.Ended()
	// Ended for nobody being connected: the app server has been told, and the
	// window says so before it goes.
	if d.endedAlone.Load() && cfg.UI == nil {
		fmt.Println("Session ended.")
		window.ShowNote("Session ended.")
	}
	return d.life.Code()
}
