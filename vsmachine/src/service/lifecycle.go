// Package service is this Device as the computer runs it: registering it with
// the service manager and removing it (service_*.go), elevating a session to
// an install (elevate*.go), updating it in place (update.go), and every way it
// ends (this file).
package service

// ---- ending ---- Every way a running Device can end -- stopped,
// uninstalled, archived, handed to the computer's service, an elevated session
// ending, a new build put in place -- is a Reason, and each Reason runs one
// sequence in one order: its channels closed, the app server told, its key
// forgotten, its service removed, its socket dropped. What ran is answered to
// main as the code the process ends with; nothing here ends the process.

import (
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"sync"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
)

// Reason is why a running Device ends.
type Reason int

const (
	// Running is a Device that has not ended.
	Running Reason = iota
	// Stopped is the service manager or an interrupt stopping it, or a
	// temporary session's window closing: an install says nothing, and a
	// session says its window closed, which archives it.
	Stopped
	// Uninstalled is the uninstall command: the app server is told, where it
	// can be reached, and the key goes.
	Uninstalled
	// Archived is the app server saying the Device is gone: the key goes first,
	// then the service, and nothing is said.
	Archived
	// HandedOff is Elevate or Install handing the Device to the computer's
	// service, which connects as the same Device: nothing is said, since a
	// session saying its window closed would archive the Device it handed over.
	HandedOff
	// SessionEnded is an elevated session ending: said as a window closing, and
	// what it put on the computer goes with it.
	SessionEnded
	// Updating is a new build in place of this one: the process ends to run it.
	Updating
)

func (r Reason) String() string {
	return [...]string{"running", "stopped", "uninstalled", "archived", "handed off", "session ended", "updating"}[r]
}

// Device is what an ending asks of the running Device.
type Device interface {
	// CloseChannels closes every channel, telling each why.
	CloseChannels(why error)
	// SayEnding tells the app server the Device is ending, and why, and answers
	// whether it was connected to hear it.
	SayEnding(reason string) bool
	// Drop closes the socket, and with it the run.
	Drop()
}

// Lifecycle is one running Device's ending.
type Lifecycle struct {
	device   Device
	keys     store.Folder
	services Services
	children Children
	role     role.Role
	// session is a temporary session, which says its window closed when it is
	// stopped; installed is a Device installed for the computer, whose service
	// goes when it is archived.
	session, installed bool

	mu     sync.Mutex
	reason Reason
	code   int
	ended  chan struct{}
}

// Config is what an ending acts on.
type Config struct {
	Device             Device
	Keys               store.Folder
	Services           Services
	Children           Children
	Role               role.Role
	Session, Installed bool
}

func New(c Config) *Lifecycle {
	return &Lifecycle{device: c.Device, keys: c.Keys, services: c.Services, children: c.Children, role: c.Role,
		session: c.Session, installed: c.Installed, ended: make(chan struct{})}
}

// End ends the Device for reason, once: a second End, for whatever reason,
// does nothing and answers false. The sequence runs on the caller's
// goroutine; Ended is closed once it has.
func (l *Lifecycle) End(r Reason) bool {
	l.mu.Lock()
	if l.reason != Running {
		l.mu.Unlock()
		return false
	}
	l.reason = r
	l.mu.Unlock()
	code := l.run(r)
	l.mu.Lock()
	l.code = code
	l.mu.Unlock()
	close(l.ended)
	return true
}

// run is each Reason's sequence, in its order.
func (l *Lifecycle) run(r Reason) int {
	code := 0
	switch r {
	case Stopped:
		if l.session {
			l.device.SayEnding("window-closed")
		}
	case Uninstalled:
		told := l.device.SayEnding("uninstalled")
		if err := l.keys.Forget(); err != nil {
			fmt.Println("The app server was told, but the key could not be removed: " + err.Error())
			code = 1
		} else if told {
			fmt.Println("Uninstalled.")
		}
	case Archived:
		l.device.CloseChannels(wire.InState("removed", "Device", "archived"))
		// The key goes first: a service stopping itself can end this process
		// before the line after it, which once left an archived Device's
		// config.json on the computer.
		l.keys.Forget()
		if l.installed {
			l.removeService()
		}
	case HandedOff:
	case SessionEnded:
		l.device.CloseChannels(wire.InState("session_ended", "Session", "closed"))
		l.device.SayEnding("window-closed")
		l.keys.Forget()
		l.stopChildren()
		l.services.UninstallSelf()
	case Updating:
		code = l.services.Restart()
	}
	// A session's key lived in memory alone, and goes with it however it ends.
	if l.session {
		l.keys.Forget()
	}
	l.device.Drop()
	return code
}

// removeService takes this install off the computer: the service itself does
// it after the copies it runs in people's sessions go; anything else asks the
// service manager.
func (l *Lifecycle) removeService() {
	if l.role.Service() {
		l.stopChildren()
		l.services.UninstallSelf()
		return
	}
	l.services.Uninstall()
}

func (l *Lifecycle) stopChildren() {
	if l.children != nil {
		l.children.Stop()
	}
}

// Ended is closed once an ending has run.
func (l *Lifecycle) Ended() <-chan struct{} { return l.ended }

// Reason is why the Device ended, or Running.
func (l *Lifecycle) Reason() Reason {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reason
}

// Code is what the process ends with, once Ended is closed.
func (l *Lifecycle) Code() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.code
}
