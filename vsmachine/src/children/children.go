// Package children supervises the copies of this program the computer's
// service runs in people's sessions: on Windows the helper in the session
// being drawn and a tray in every other, on Linux the copy for whoever is
// signed in on the seat. Starting, following and stopping them is here and
// nowhere else; the daemon, the service manager and the ending call it.
package children

import (
	"context"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
)

// Supervisor is the service's copies in people's sessions, and the context
// every goroutine following them runs on, which Stop ends.
type Supervisor struct {
	helper *bridge.Helper
	ctx    context.Context
	end    context.CancelFunc
}

func New() *Supervisor {
	ctx, end := context.WithCancel(context.Background())
	return &Supervisor{helper: bridge.NewHelper(), ctx: ctx, end: end}
}

// Helper is the copy the session being drawn is reached through, for the
// desktop to ask.
func (s *Supervisor) Helper() *bridge.Helper { return s.helper }

// Pin keeps an elevated session's helper in the session it came from.
func (s *Supervisor) Pin(session uint32, at int64) { s.helper.Pin(session, at) }

// Start starts the helper, then a tray in every other session somebody is
// signed in to -- a tray started before the helper's listener has no link,
// so nothing can ask it -- each window's chat answered by chat. A service run
// by hand draws nothing in anybody's session: it asks at its terminal.
func (s *Supervisor) Start(chat bridge.Chat) {
	if !managed() {
		return
	}
	go func() {
		s.helper.Start(s.ctx, chat)
		s.trays()
	}()
}

// StartSeat starts the helper alone, for a temporary session run as root at
// a terminal: it reaches a Wayland seat's screen and keys through the helper
// as the service does, and asks at its own terminal.
func (s *Supervisor) StartSeat(chat bridge.Chat) { s.helper.Start(s.ctx, chat) }

func (s *Supervisor) trays() { window.FollowTrays(s.helper.TrayLink()) }

// Changed is a session signed in, out, locked or switched to.
func (s *Supervisor) Changed() {
	s.helper.Follow()
	s.trays()
}

// Unpin is an elevated session installed for good: from now on it is the
// console's, with a tray in every other session, like any install.
func (s *Supervisor) Unpin() {
	s.helper.Unpin()
	s.trays()
}

// Stop ends the helper and the trays: they hold a link to this process, and
// outlive it otherwise -- a tray was left in an RDP session, dialling a
// service that no longer existed.
func (s *Supervisor) Stop() {
	s.end()
	s.helper.Stop()
	window.DropTrays()
}

// Chatting is whether a window's chat link is open, so a line said goes there
// rather than to a notification.
func (s *Supervisor) Chatting() bool { return s.helper.Chatting() }
