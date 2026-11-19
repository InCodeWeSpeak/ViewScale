package install

import (
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"runtime"
	"strings"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"golang.org/x/sys/windows"
)

// CanElevate is true: a session can be raised to administrator behind UAC.
const CanElevate = true

// Elevate installs this Device for the whole computer as an elevated session.
// prompt mode raises a UAC prompt for somebody at the computer to answer;
// credentials mode uses an administrator's own name and password, with no
// prompt, the way a runas to a different account does. The identity is read
// from the hand-off file, so the elevated copy need not be the same account.
func Elevate(mode, user, pass, adopt string) error {
	words := `install --session --device ` + store.Instance + ` --adopt "` + adopt + `"`
	if mode == wire.ElevateByCredentials {
		return runAsAdminWithCredentials(words, user, pass)
	}
	err := runAsAdmin(words)
	if errors.Is(err, errAdminCopyFailed) {
		return wire.Failed("elevation_failed", "Elevation", "service install failed")
	}
	return err
}

// AsAdmin has the copy Windows starts for an administrator join with a
// permanent code and install. What that copy refused is printed to no console
// anybody sees, so a failure there is said in one line.
func AsAdmin(appServer, code string) error {
	err := runAsAdmin(`install --code "` + code + `" --app-server "` + appServer + `"`)
	if errors.Is(err, errAdminCopyFailed) {
		return wire.Coded(wire.CodeNotInstalled, "Not installed.")
	}
	return err
}

// Elevated has the copy Windows starts for an administrator install the
// Device in the hand-off file for good.
func Elevated(_ role.Role, adopt, _ string) error {
	err := runAsAdmin(`install --device ` + store.Instance + ` --adopt "` + adopt + `"`)
	if errors.Is(err, errAdminCopyFailed) {
		return wire.Failed(wire.CodeNotInstalled, "Install", "service install failed")
	}
	return err
}

// currentSessionID is the Windows session this process runs in: the console's
// or an RDP one.
func currentSessionID() uint32 {
	var id uint32
	windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &id)
	return id
}

var (
	advapi32Elevate             = windows.NewLazySystemDLL("advapi32.dll")
	procCreateProcessWithLogonW = advapi32Elevate.NewProc("CreateProcessWithLogonW")
)

const logonWithProfile = 0x00000001

// runAsAdminWithCredentials launches this program elevated as the administrator
// whose name and password are given, with no UAC prompt: the secondary logon
// service does the privileged work. A logon for an administrator account other
// than the one at the keyboard yields a full, unfiltered token, which is what
// installing a service needs. The password is held only for this call.
func runAsAdminWithCredentials(words, user, pass string) error {
	self, err := host.SelfPath()
	if err != nil {
		return err
	}
	// domain\user is split; user@domain is left whole for the system to resolve.
	domain, name := ".", user
	if i := strings.IndexByte(user, '\\'); i >= 0 {
		domain, name = user[:i], user[i+1:]
	} else if strings.ContainsRune(user, '@') {
		domain, name = "", user
	}
	userPtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	var domainPtr *uint16
	if domain != "" {
		if domainPtr, err = windows.UTF16PtrFromString(domain); err != nil {
			return err
		}
	}
	passPtr, err := windows.UTF16PtrFromString(pass)
	if err != nil {
		return err
	}
	appPtr, err := windows.UTF16PtrFromString(self)
	if err != nil {
		return err
	}
	// The command line may be written to by the system, so it is a buffer of its
	// own, with the program as its first word.
	cmdBuf, err := windows.UTF16FromString(`"` + self + `" ` + words)
	if err != nil {
		return err
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESHOWWINDOW
	si.ShowWindow = windows.SW_HIDE
	var pi windows.ProcessInformation

	r1, _, callErr := procCreateProcessWithLogonW.Call(
		uintptr(unsafe.Pointer(userPtr)),
		uintptr(unsafe.Pointer(domainPtr)),
		uintptr(unsafe.Pointer(passPtr)),
		uintptr(logonWithProfile),
		uintptr(unsafe.Pointer(appPtr)),
		uintptr(unsafe.Pointer(&cmdBuf[0])),
		0, 0, 0,
		uintptr(unsafe.Pointer(&si)),
		uintptr(unsafe.Pointer(&pi)),
	)
	if r1 == 0 {
		if errno, ok := callErr.(windows.Errno); ok &&
			(errno == windows.ERROR_LOGON_FAILURE || errno == windows.ERROR_ACCESS_DENIED) {
			return wire.PeerRefused("credentials_refused", "Windows", "administrator logon failed")
		}
		return callErr
	}
	windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)
	// Waited for, so a failure installing the service is reported rather than
	// swallowed; the install says what it did over the socket, not in a console.
	if !succeeded(pi.Process) {
		return wire.Failed("elevation_failed", "Elevation", "service install failed")
	}
	return nil
}

// succeeded waits for the elevated copy to end and answers whether it ended
// well. The wait has no limit: the prompt is answered by then, and a copy still
// installing has not failed.
func succeeded(process windows.Handle) bool {
	windows.WaitForSingleObject(process, windows.INFINITE)
	var code uint32
	return windows.GetExitCodeProcess(process, &code) == nil && code == 0
}

var procShellExecuteExW = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// errAdminCopyFailed is the elevated copy ending in failure, which each caller
// says in its own words.
var errAdminCopyFailed = errors.New("the elevated copy failed")

// shellExecuteInfo is SHELLEXECUTEINFOW, which x/sys does not carry.
type shellExecuteInfo struct {
	size        uint32
	mask        uint32
	hwnd        uintptr
	verb        *uint16
	file        *uint16
	parameters  *uint16
	directory   *uint16
	show        int32
	instApp     uintptr
	idList      uintptr
	class       *uint16
	keyClass    uintptr
	hotKey      uint32
	iconMonitor uintptr
	process     windows.Handle
}

const (
	seeMaskNoCloseProcess = 0x00000040
	// seeMaskNoAsync: without it the shell hands the launch to work the calling
	// thread's message loop is meant to run, and a goroutine has none. Attached
	// to a console the shell waited anyway; a session started by the join script
	// no longer is, and its UAC prompt was never asked for.
	seeMaskNoAsync = 0x00000100
)

// runAsAdmin starts this program again with the given words and administrator
// rights, which is the only way a running process gets them: Windows raises the
// consent prompt, and what comes back says whether anybody agreed. It waits for
// that copy, so a failure installing is reported rather than taken for success.
func runAsAdmin(words string) error {
	self, err := host.SelfPath()
	if err != nil {
		return err
	}
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(self)
	if err != nil {
		return err
	}
	args, err := windows.UTF16PtrFromString(words)
	if err != nil {
		return err
	}
	// The shell asks for COM on the thread that calls it, so the call stays on
	// one thread that has it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE) == nil {
		defer windows.CoUninitialize()
	}
	info := shellExecuteInfo{
		mask: seeMaskNoCloseProcess | seeMaskNoAsync,
		verb: verb, file: file, parameters: args,
		// SW_HIDE: the installer says what it did over the socket, not in a
		// console nobody is looking at.
		show: windows.SW_HIDE,
	}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		// ERROR_CANCELLED is somebody saying no, which is an answer rather than a
		// fault, and worth saying back in those words.
		if errors.Is(callErr, windows.ERROR_CANCELLED) {
			return wire.PeerRefused("declined", "User", "UAC prompt declined")
		}
		return callErr
	}
	if info.process == 0 {
		return nil
	}
	defer windows.CloseHandle(info.process)
	if !succeeded(info.process) {
		return errAdminCopyFailed
	}
	return nil
}
