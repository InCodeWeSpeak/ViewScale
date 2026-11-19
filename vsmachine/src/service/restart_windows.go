package service

import (
	"os/exec"
	"syscall"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
)

const detached = 0x00000008 // DETACHED_PROCESS

// Restart is what ends this process once the updater has swapped the binary
// underneath it, answered as the code it ends with.
func Restart() int {
	self, err := host.SelfPath()
	if err != nil {
		audit.System("Error: Restart failed: program not found.")
		return 1
	}
	// Only an install updates, and an install is a service: a copy of this
	// program, outliving this one, waits for the service to stop and starts it
	// again.
	waiting := exec.Command(self, "restart-service")
	waiting.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detached}
	if waiting.Start() != nil {
		audit.System("Error: Restart failed: no copy to start.")
	}
	// Ended with an error, which the service manager restarts too.
	return 1
}
