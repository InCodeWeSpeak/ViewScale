package install

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os/exec"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
)

// CanElevate is false: only Windows elevates, so a channel is told elevate is
// off whatever the Policy says, and the Connect page shows no Elevate.
const CanElevate = false

// Only Windows elevates.
func Elevate(mode, user, pass, adopt string) error {
	return wire.FeatureUnavailable("elevation_unavailable", "Elevation", "not supported on Linux")
}

// currentSessionID is a Windows concern.
func currentSessionID() uint32 { return 0 }

// Elevated is Install from the Connect page: a session already
// running as root starts its own copy to install the Device in the hand-off
// file for good, as the copy Windows starts for an administrator does. Not
// root, there is nobody on Linux to ask: the app server refuses it first, so
// this answers only a build behind it.
func Elevated(r role.Role, adopt, appServer string) error {
	if !r.System {
		return wire.Requires("needs_root", "Install", "root")
	}
	self, err := host.SelfPath()
	if err != nil {
		return err
	}
	if out, err := exec.Command(self, "install", "--device", store.Instance, "--adopt", adopt).CombinedOutput(); err != nil {
		return wire.Failed(wire.CodeNotInstalled, "Install", string(out))
	}
	return nil
}

// AsAdmin is a permanent code given to a copy that is not root: there
// is nobody on Linux to ask, so it says how to run it instead.
func AsAdmin(string, string) error { return MayInstall() }
