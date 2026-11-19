package service

import (
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
)

// Each install's names are its Device's: a computer holds any number of
// Devices side by side, and none of them may reach or remove another's.
func serviceName() string { return "vsmachine-" + store.Instance }

// systemBinary is where an install keeps its copy: the file a download landed
// in belongs to one person's home.
func systemBinary() string { return filepath.Join(store.ProgramRoot(), store.Instance, "vsmachine") }

// unitPath is the install's systemd unit.
func unitPath() string { return "/etc/systemd/system/" + serviceName() + ".service" }

// systemctl runs systemctl for the computer's manager.
func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	if err != nil {
		return errors.New("systemctl " + strings.Join(args, " ") + ": " + strings.TrimSpace(string(out)))
	}
	return nil
}

// MayInstall is whether this process can install: an install is a system
// service, and only root makes one.
func MayInstall() error {
	if os.Geteuid() != 0 {
		return wire.Requires("needs_root", "Install", "root")
	}
	return nil
}

// Install registers it to start again, as a systemd service for this computer.
// A service has no session and just waits for the network.
func Install(console bool) error {
	self, err := host.SelfPath()
	if err != nil {
		return err
	}
	if store.Instance == "" {
		return wire.Coded("join_first", "Join first: an install is the Device it joined as.")
	}
	if err := MayInstall(); err != nil {
		return err
	}
	if err := copyBinary(self, systemBinary()); err != nil {
		return err
	}
	self = systemBinary()
	unit := "[Unit]\nDescription=ViewScale Machine (" + store.Instance + ")\nAfter=network-online.target\n\n" +
		"[Service]\nExecStart=\"" + self + "\" run --device " + store.Instance + "\nRestart=always\nRestartSec=5\n\n" +
		"[Install]\nWantedBy=multi-user.target\n"
	if err := os.WriteFile(unitPath(), []byte(unit), 0o644); err != nil {
		return err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	// The Device shares the seat's active X session, so set the computer up for
	// that here rather than leaving it as manual steps -- unless the operator
	// declined, keeping the computer's display setup untouched.
	if console {
		configureConsole()
	}
	return systemctl("enable", "--now", serviceName())
}

// Uninstall removes this install's registration, and no other install's.
func Uninstall() error {
	if _, err := os.Stat(unitPath()); err != nil {
		return nil
	}
	if err := MayInstall(); err != nil {
		return errors.New("Removing the service needs root. Run this again with sudo: sudo " + systemBinary() + " uninstall")
	}
	systemctl("disable", "--now", serviceName())
	os.Remove(unitPath())
	os.RemoveAll(filepath.Dir(systemBinary()))
	// The folder of copies goes with the last install in it, and what console
	// setup changed is put back.
	os.Remove(store.ProgramRoot())
	restoreConsole()
	return systemctl("daemon-reload")
}

// systemd is the service manager: it starts `run` and restarts it, so the
// process runs its work in the foreground either way.
func RunAsService(func(), Children) bool { return false }

// Restart is what ends this process after an update; systemd starts the new
// build.
func Restart() int { return 0 }

// StartService is what `vsmachine restart-service` does.
func StartService() error { return systemctl("restart", serviceName()) }

// Elevating is Windows only, so a Linux Device is never an elevated session.
func UninstallSelf()     { Uninstall() }
func KeepService() error { return nil }
