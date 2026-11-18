// Package elevate is administrator rights, asked for from a channel: a Device
// running as the person signed in handing itself to the computer's service,
// behind a UAC prompt or an administrator's own name and password, and an
// elevated session ended again. Install from the Connect page hands a plain
// session to the service the same way.
package elevate

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/install"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lifecycle"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
)

// Config is what elevating reaches: what this process is, the computer's
// service manager, what this Device keeps on disk once installed and the
// seed of its key, the Policy's level for an audience, whether this Device is
// an elevated session now, how the process ends, and how an elevated session
// does.
type Config struct {
	Role       role.Role
	Services   install.Services
	Held       host.Credentials
	Seed       []byte
	Level      func(wire.Audience, wire.Kind) wire.Level
	Session    func() bool
	End        func(lifecycle.Reason)
	EndSession func()
}

// Elevate is one Device's administrator rights.
type Elevate struct {
	cfg Config
	// An ask to elevate in progress: a prompt can wait on the secure desktop
	// for as long as nobody answers it.
	elevating atomic.Bool
}

func New(cfg Config) *Elevate { return &Elevate{cfg: cfg} }

// Caller is who asks: its audience, and how the log names it.
type Caller struct {
	Audience wire.Audience
	Who      string
}

// errOff is the Policy's elevate setting at off for this audience.
func errOff(a wire.Audience) error {
	return wire.PolicyForbids("elevation_off", wire.PolicyField(a, wire.KindElevate), wire.LevelOff)
}

var errAlreadyElevated = wire.InState("already_elevated", "Session", "already elevated")

// errAudience is a caller that is neither a person nor an agent.
func errAudience(a wire.Audience) error {
	return wire.Unknown(wire.CodeNotAllowed, "audience", string(a))
}

// Asked is somebody on a channel asking this Device, running as the person
// signed in, to install itself for the whole computer. The person at the
// computer is asked to allow it; how that went is the reply.
func (e *Elevate) Asked(c Caller, p wire.DeviceElevateParams, reply wire.Reply) {
	mode, why := e.may(c, p)
	if why != nil {
		reply(nil, wire.RefusedBy(why))
		return
	}
	// Asked aside: a prompt waits on the secure desktop until somebody answers,
	// and a credential logon takes a moment of its own.
	go e.elevate(c, mode, p, func(why error) {
		if why != nil {
			reply(nil, wire.RefusedBy(why))
			return
		}
		reply(wire.DeviceElevatedParams{Active: true, Session: true}, nil)
	})
}

// How long an agent's ask to elevate waits to hear how it went. A prompt waits
// on the secure desktop until somebody answers it, far longer than one ask may
// take, so past this the answer is that it was asked.
const askWait = 10 * time.Second

// Ask is an agent asking this Device to elevate, held to the Policy's agent
// level. It answers how it went when that is known in time: the reason it was
// not, or that it was and the service is taking the Device over.
func (e *Elevate) Ask(c Caller, p wire.DeviceElevateParams) (any, error) {
	mode, why := e.may(c, p)
	if why != nil {
		return nil, wire.RefusedBy(why)
	}
	heard := make(chan error, 1)
	go e.elevate(c, mode, p, func(why error) {
		heard <- why
		// Given, this process lets the Device go next: the answer leaves first.
		if why == nil {
			time.Sleep(time.Second)
		}
	})
	select {
	case why := <-heard:
		if why != nil {
			return nil, wire.RefusedBy(why)
		}
		return map[string]any{"elevated": true}, nil
	case <-time.After(askWait):
		return map[string]any{"elevated": false, "mode": mode}, nil
	}
}

// may is whether this caller may ask to elevate, and in which mode: the
// reason it may not, or the mode it asked for. A person and an agent are each
// held to their own audience's level on the Policy: prompt is a UAC prompt at
// the computer, and allow is that or an administrator's own name and
// password. Elevate is never asked about on ViewScale's card; the prompt is
// Windows' own.
func (e *Elevate) may(c Caller, p wire.DeviceElevateParams) (string, error) {
	if c.Audience != wire.AudiencePerson && c.Audience != wire.AudienceAgent {
		return "", errAudience(c.Audience)
	}
	level := e.cfg.Level(c.Audience, wire.KindElevate)
	if level == wire.LevelOff {
		return "", errOff(c.Audience)
	}
	mode := wire.ElevateByPrompt
	if p.Mode == wire.ElevateByCredentials {
		mode = wire.ElevateByCredentials
		if level != wire.LevelAllow {
			return "", wire.PolicyForbids("credentials_off", wire.PolicyField(c.Audience, wire.KindElevate), level)
		}
		if p.Username == "" || p.Password == "" {
			return "", wire.Required("credentials_needed", "username", "password")
		}
	}
	if e.cfg.Role.System {
		return "", errAlreadyElevated
	}
	// One at a time: a second ask while a prompt waits on the secure desktop
	// would stack a second prompt behind it.
	if !e.elevating.CompareAndSwap(false, true) {
		return "", wire.InState("elevating", "Elevation", "in progress")
	}
	return mode, nil
}

// elevate asks for administrator rights and, given them, hands this Device to
// the service. said hears how it went, empty for given, before this process
// lets the Device go. The password is used for the one call and kept nowhere.
func (e *Elevate) elevate(c Caller, mode string, p wire.DeviceElevateParams, said func(why error)) {
	if err := e.promote(mode, p.Username, p.Password, c.Who); err != nil {
		e.elevating.Store(false)
		said(err)
		return
	}
	audit.Line(c.Who, "Elevated.")
	said(nil)
	// The service now holds this Device; this process hands it over and ends,
	// as an install does -- telling the app server nothing. A session's ending says
	// its window closed, the app server archives on that, and the service, told its
	// Device is archived, would uninstall itself.
	e.cfg.End(lifecycle.HandedOff)
}

// promote hands this Device to a service and keeps it the same Device. by is
// who asked, as the log names them.
func (e *Elevate) promote(mode, user, pass, by string) error {
	if e.cfg.Role.System {
		return errAlreadyElevated
	}
	// The elevated copy may run as a different administrator, so the identity is
	// handed to it in a file rather than left in this account's own store.
	adopt, err := install.WriteAdopt(e.cfg.Held, e.cfg.Seed, true, by)
	if err != nil {
		return err
	}
	// The elevated copy deletes the file once it has read it; one that never ran
	// -- declined, or refused the credentials -- leaves it, and it holds the seed.
	if err := e.cfg.Services.Elevate(mode, user, pass, adopt); err != nil {
		os.Remove(adopt)
		return err
	}
	return nil
}

// End ends an elevated session after a while, as closing its window does:
// the Device is archived, and the service, copy, key and Policy it put here
// go.
func (e *Elevate) End(c Caller, after time.Duration) error {
	if why := e.endMay(c); why != nil {
		return wire.RefusedBy(why)
	}
	audit.Line(c.Who, "Session ended.")
	time.AfterFunc(after, e.cfg.EndSession)
	return nil
}

// endMay is the reason this caller may not end an elevated session, or
// empty. A person on the Device may end one whatever the Policy says; an
// agent only where the Policy lets agents elevate at all.
func (e *Elevate) endMay(c Caller) error {
	if c.Audience != wire.AudiencePerson && c.Audience != wire.AudienceAgent {
		return errAudience(c.Audience)
	}
	if c.Audience == wire.AudienceAgent && e.cfg.Level(c.Audience, wire.KindElevate) == wire.LevelOff {
		return errOff(c.Audience)
	}
	if !e.cfg.Role.Service() || !e.cfg.Session() {
		return wire.InState("not_elevated", "Session", "not elevated")
	}
	return nil
}

// Announce tells a person's channel that just opened whether this Device is
// an elevated session, so it shows it and offers to end it.
func (e *Elevate) Announce(c Caller, say func(method string, params any)) {
	if c.Audience == wire.AudiencePerson && e.cfg.Role.Service() && e.cfg.Session() {
		say("device.elevated", wire.DeviceElevatedParams{Active: true, Session: true})
	}
}

// InstallService is a plain session made an install: same Device, same
// record, no rejoin.
func (e *Elevate) InstallService() error {
	// The identity is handed over as Elevate hands it, but not as a session:
	// the copy Windows starts for an administrator installs it for good.
	adopt, err := install.WriteAdopt(e.cfg.Held, e.cfg.Seed, false, "")
	if err != nil {
		return err
	}
	if err := e.cfg.Services.Elevated(adopt, e.cfg.Held.AppServer); err != nil {
		os.Remove(adopt)
		return err
	}
	audit.System("Installed.")
	// The service now holds this Device; this session hands it over and ends,
	// telling the app server nothing, as an elevation does.
	e.cfg.End(lifecycle.HandedOff)
	return nil
}
