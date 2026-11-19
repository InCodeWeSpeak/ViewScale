package service

import "github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"

// Services is what a running Device asks of the computer's service manager
// and of this program's own install: everything it does to the computer
// rather than to its socket. The daemon is handed one, so a test can stand in
// a manager that only notes what it was asked.
type Services interface {
	// Uninstall removes this install's registration, from a process that is
	// not the service itself.
	Uninstall() error
	// UninstallSelf is the running service taking itself off the computer.
	UninstallSelf()
	// KeepService makes an elevated session's service an install for good.
	KeepService() error
	// UpdateTo brings this build to version, the release the app server said
	// as it took the connect, from a manifest serverPublicKey signed, and answers
	// true once a new build is in place of this one.
	UpdateTo(appServer, version, serverPublicKey string) bool
	// Restart readies the new build to run once this process ends, and answers
	// the code it ends with.
	Restart() int
	// Elevate asks for administrator rights for a copy that adopts the
	// hand-off file; Elevated is Install from the Connect page.
	Elevate(mode, user, pass, adopt string) error
	Elevated(adopt, appServer string) error
}

// Children is what the service manager tells the copies of this program the
// service runs in people's sessions: a session changed, and the service
// stopping.
type Children interface {
	Changed()
	Stop()
}

// System is the computer's own service manager, asked by a process that is
// Role.
type System struct{ Role role.Role }

func (System) Uninstall() error   { return Uninstall() }
func (System) UninstallSelf()     { UninstallSelf() }
func (System) KeepService() error { return KeepService() }
func (System) UpdateTo(appServer, version, serverPublicKey string) bool {
	return UpdateTo(appServer, version, serverPublicKey)
}
func (System) Elevate(mode, user, pass, adopt string) error {
	return Elevate(mode, user, pass, adopt)
}
func (System) Restart() int                             { return Restart() }
func (s System) Elevated(adopt, appServer string) error { return Elevated(s.Role, adopt, appServer) }
