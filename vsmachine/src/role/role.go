// Package role is what this process is. One binary runs five ways, and which
// way is decided once, in main, from how the process was started: that value
// is handed to everything built after, which asks it rather than guessing from
// the account it runs as or from its own command line.
package role

// Kind is how this process was started.
type Kind uint8

const (
	// CLI is a command run at a prompt or by the service manager: install,
	// uninstall, policy, restart-service and the rest. Uninstall runs a daemon
	// just long enough to tell the app server.
	CLI Kind = iota
	// Session is a Device running in the signed-in person's own session: a
	// temporary session, its window and its socket one process.
	Session
	// Service is the computer's Device, started by the service manager: SYSTEM
	// in session 0 on Windows, root with no session on Linux. It reaches
	// somebody's session through a helper it starts there. An elevated
	// session's service is one too.
	Service
	// Helper is the copy the service starts in the session it draws: SYSTEM in
	// the console's session on Windows, the seat's user on Linux. It draws the
	// window and, where the service cannot, captures and drives the screen.
	Helper
	// Chat is a copy in a Windows session other than the one being drawn,
	// drawing the window there and nothing else.
	Chat
)

// Role is the process's kind, and the one fact about its account that is
// reported or that changes what may be asked of it.
type Role struct {
	Kind Kind
	// System is running as SYSTEM on Windows or as root on Linux, read from
	// the account once, in main. It is what this computer reports it runs as
	// and why it cannot be elevated further; it decides no mode.
	System bool
}

// Service is the computer's Device, which reaches the person's session
// through its helper.
func (r Role) Service() bool { return r.Kind == Service }

// Outside is reaching the person's desktop from outside their session, as the
// computer's service does: over the seat's X server, and through the copy it
// starts as whoever is signed in there on Wayland. A temporary session started
// as root does the same on Linux, so it can keep root -- which Install from
// the Connect page needs -- and still share the seat's screen.
func (r Role) Outside() bool { return r.Kind == Service || (r.Kind == Session && r.System) }

// Child is a copy the service started, drawing for it in a session: the helper
// or a chat copy.
func (r Role) Child() bool { return r.Kind == Helper || r.Kind == Chat }

// String names the kind, for a log line.
func (k Kind) String() string {
	switch k {
	case Session:
		return "session"
	case Service:
		return "service"
	case Helper:
		return "helper"
	case Chat:
		return "chat"
	}
	return "command"
}
