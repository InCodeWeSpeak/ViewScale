package service

import (
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// Each install's names are its Device's: a computer holds any number of
// Devices side by side, and none of them may reach or remove another's.
func serviceName() string { return "vsmachine-" + store.Instance }

// serviceKey is the name an install's firewall rule goes by, which stays the
// same whatever the installation or the Device is renamed.
func serviceKey() string { return "ViewScale Machine (" + store.Instance + ")" }

// serviceShow is what Windows shows for it.
func serviceShow() string { return "ViewScale Machine - " + store.Instance }

// systemBinary is where an install keeps its copy: Program Files, which only
// administrators can write. The file a download landed in belongs to whoever
// can write that folder, and the service runs as SYSTEM.
func systemBinary() string {
	return filepath.Join(store.ProgramRoot(), store.Instance, "vsmachine.exe")
}

// MayInstall is whether this process can install: an install is a service,
// and only an administrator makes one.
func MayInstall() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return wire.Coded("installing_needs_an_administrator", "Installing needs an administrator. Run this again from an elevated prompt.")
	}
	return nil
}

// Install registers it to start again, as this computer's service. console is
// a Linux concern (switching the login screen to Xorg) and does nothing here.
func Install(_ bool) error {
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
	manager, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer manager.Disconnect()
	service, err := manager.CreateService(serviceName(), self, mgr.Config{
		DisplayName: serviceShow(),
		StartType:   mgr.StartAutomatic,
	}, "run", "--device", store.Instance)
	if err != nil {
		return err
	}
	defer service.Close()
	service.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: time.Minute},
	}, 86400)
	if err := store.ClaimDir(store.SystemDir()); err != nil {
		return err
	}
	// An elevated session is temporary, and is not one of the computer's
	// programs.
	if !host.ElevatedInstall.Load() {
		registerPrograms(self)
	}
	return service.Start()
}

// UninstallSelf is a running service taking itself off the computer: deleted
// while it runs, Windows removes it once this process ends, and its copy goes
// once nothing runs from it. Its data folder and log stay; the key and Policy
// in it are already gone.
func UninstallSelf() {
	if manager, err := mgr.Connect(); err == nil {
		if service, err := manager.OpenService(serviceName()); err == nil {
			service.Delete()
			service.Close()
		}
		manager.Disconnect()
	}
	forgetPrograms()
	netsh(`advfirewall firewall delete rule name="` + serviceKey() + `"`)
	removeProgram()
}

// removeProgram takes this install's copy off the computer, and the folder of
// copies with the last install in it. The copy doing the removing is usually
// one of them -- the service, or the one Add or remove programs started -- and
// Windows will not delete a running file, so a hidden cmd outlives this process
// and tries again every second for a minute. Only if that cannot start does the
// copy wait for the next restart.
func removeProgram() {
	dir := filepath.Dir(systemBinary())
	root := store.ProgramRoot()
	if os.RemoveAll(dir) == nil {
		os.Remove(root)
		return
	}
	waiting := exec.Command("cmd.exe")
	waiting.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       `cmd.exe /d /c (for /l %i in (1,1,60) do @if exist "` + dir + `" (rd /s /q "` + dir + `" 2>nul & if exist "` + dir + `" ping -n 2 127.0.0.1 >nul)) & rd "` + root + `" 2>nul`,
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	if waiting.Start() == nil {
		waiting.Process.Release()
		return
	}
	later := func(path string) {
		if from, err := windows.UTF16PtrFromString(path); err == nil {
			windows.MoveFileEx(from, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		later(filepath.Join(dir, entry.Name()))
	}
	later(dir)
	later(root)
}

// KeepService makes an elevated session's service an install for this
// computer: the service is already there and starts with Windows, so what
// changes is that it is listed among the programs, as any install is.
func KeepService() error {
	registerPrograms(systemBinary())
	return nil
}

// Uninstall removes this install's registration, and no other install's.
func Uninstall() error {
	manager, err := mgr.Connect()
	if err != nil {
		forgetPrograms()
		return nil
	}
	defer manager.Disconnect()
	service, err := manager.OpenService(serviceName())
	if err != nil {
		forgetPrograms()
		return nil
	}
	defer service.Close()
	if !windows.GetCurrentProcessToken().IsElevated() {
		// Started from Add or remove programs there is no console to read a refusal
		// in, and Windows does not raise the prompt on our behalf.
		if err := runAsAdmin("uninstall --device " + store.Instance); err != nil {
			return errors.New("Removing this computer's service needs an administrator: " + err.Error())
		}
		return nil
	}
	service.Control(svc.Stop)
	err = service.Delete()
	forgetPrograms()
	netsh(`advfirewall firewall delete rule name="` + serviceKey() + `"`)
	removeProgram()
	return err
}

// deviceService is the service manager's half: it runs the same daemon, and
// follows the console session so the copy that draws the desktop is the one in
// front of the person.
type deviceService struct {
	work     func()
	children Children
}

func (m *deviceService) Execute(args []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	// Asked for again at every start, not only at install.
	ensureRecovery()
	ensureFirewall()
	// Listed again at every start, so the entry follows a new name. An
	// elevated session is not listed at all.
	if self, err := host.SelfPath(); err == nil && !host.ElevatedInstall.Load() {
		registerPrograms(self)
	}
	go m.work()
	status <- svc.Status{
		State:   svc.Running,
		Accepts: svc.AcceptStop | svc.AcceptShutdown | svc.AcceptSessionChange,
	}
	for request := range requests {
		switch request.Cmd {
		case svc.Interrogate:
			status <- request.CurrentStatus
		case svc.SessionChange:
			m.children.Changed()
		case svc.Stop, svc.Shutdown:
			status <- svc.Status{State: svc.StopPending}
			m.children.Stop()
			// Returning ends the process, and every command still running ends with
			// it: its job is killed when the last handle to it, this process's, closes.
			return false, 0
		}
	}
	return false, 0
}

func RunAsService(work func(), children Children) bool {
	started, err := svc.IsWindowsService()
	if err != nil || !started {
		return false
	}
	svc.Run(serviceName(), &deviceService{work: work, children: children})
	return true
}

// ensureRecovery asks the service manager to start this service again if the
// process ends without being told to.
func ensureRecovery() {
	manager, err := mgr.Connect()
	if err != nil {
		return
	}
	defer manager.Disconnect()
	service, err := manager.OpenService(serviceName())
	if err != nil {
		return
	}
	defer service.Close()
	service.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: time.Minute},
	}, 86400)
	// And for an ending that is not a crash.
	service.SetRecoveryActionsOnNonCrashFailures(true)
}

// ensureFirewall lets a viewer's direct path in. A browser on the same network
// as this Device gives its own address only as a .local name, which the
// service asks for on UDP 5353, and the browser's checks may arrive before the
// Device has reached it: Windows Firewall drops both, the answers and the
// checks, unless a rule lets them in, and the channel stays on the app server.
// Across the internet each end reaches the other first and needs no rule.
// Only UDP, on any port, only to this program; what arrives still has to carry
// the channel's own ICE credentials and DTLS fingerprint, which travel sealed.
// Put back at every start, because the rule names this file.
func ensureFirewall() {
	self, err := host.SelfPath()
	if err != nil {
		return
	}
	rule := `name="` + serviceKey() + `"`
	netsh(`advfirewall firewall delete rule ` + rule)
	if _, err := netsh(`advfirewall firewall add rule ` + rule +
		` dir=in action=allow protocol=UDP profile=any program="` + self + `"`); err != nil {
		audit.System("Error: Direct connections are blocked by the firewall.")
	}
}

// netsh runs with the command line exactly as written: its own parser, not Go's
// quoting, decides what a quoted name with a space in it means.
func netsh(args string) ([]byte, error) {
	cmd := exec.Command("netsh")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: "netsh " + args, HideWindow: true}
	return cmd.CombinedOutput()
}

// StartService is a second way back, because the first is the service manager's
// own and it does not always take.
func StartService() error {
	manager, err := mgr.Connect()
	if err != nil {
		return nil
	}
	defer manager.Disconnect()
	service, err := manager.OpenService(serviceName())
	if err != nil {
		return nil
	}
	defer service.Close()
	for i := 0; i < 120; i++ {
		status, err := service.Query()
		if err == nil && status.State == svc.Stopped {
			if service.Start() != nil {
				audit.System("Error: Service restart failed.")
			}
			return nil
		}
		time.Sleep(time.Second)
	}
	return nil
}

// Add or remove programs: one entry an install.
func arpKey() string {
	return `Software\Microsoft\Windows\CurrentVersion\Uninstall\ViewScale-` + store.Instance
}

func registerPrograms(self string) {
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, arpKey(), registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	strings := map[string]string{
		"DisplayName":     serviceShow(),
		"DisplayVersion":  BuildVersion,
		"Publisher":       "ViewScale",
		"DisplayIcon":     self + ",0",
		"InstallLocation": filepath.Dir(self),
		// Quoted: the path has spaces on most devices, and an unquoted one is read
		// as a command followed by arguments.
		"UninstallString": `"` + self + `" uninstall`,
	}
	for name, value := range strings {
		key.SetStringValue(name, value)
	}
	// Neither is offered, so Windows shows only Uninstall rather than buttons that
	// lead nowhere.
	key.SetDWordValue("NoModify", 1)
	key.SetDWordValue("NoRepair", 1)
}

func forgetPrograms() { registry.DeleteKey(registry.LOCAL_MACHINE, arpKey()) }
