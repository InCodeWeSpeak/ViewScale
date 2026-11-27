package jumpdevice

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// localService is the built-in account with almost no rights. It needs no
// password and nobody signed in, and SYSTEM, which a browser will not run as,
// may start anything under it.
const localService = "S-1-5-19"

var logonUser = windows.NewLazySystemDLL("advapi32.dll").NewProc("LogonUserW")

func findBrowser() (string, error) {
	var paths []string
	for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
		if root == "" {
			continue
		}
		paths = append(paths,
			filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"))
	}
	if path, ok := browserIn(paths); ok {
		return path, nil
	}
	return "", errNoBrowser
}

// openToBrowser lets the account the browser runs as use dir, and nothing
// else. The folders above it stay SYSTEM's and the administrators': LOCAL
// SERVICE reaches dir through them by the bypass traverse checking privilege
// every account holds, without being able to list or read anything in them.
func openToBrowser(dir string) error {
	return exec.Command("icacls", dir, "/grant", "*"+localService+":(OI)(CI)F").Run()
}

// lowerRights starts cmd as LOCAL SERVICE, in no session, with no window.
func lowerRights(cmd *exec.Cmd, _ string) error {
	const logonService, providerDefault = 5, 0
	user, _ := windows.UTF16PtrFromString("LOCAL SERVICE")
	domain, _ := windows.UTF16PtrFromString("NT AUTHORITY")
	var token windows.Token
	r, _, _ := logonUser.Call(uintptr(unsafe.Pointer(user)), uintptr(unsafe.Pointer(domain)), 0, logonService, providerDefault, uintptr(unsafe.Pointer(&token)))
	if r == 0 {
		return wire.Requires("runs_as_a_service", "Web Jump Device", "the daemon to run as a service")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(token), HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	return nil
}

// holdTree puts the browser just started in a job that ends with its handle,
// which this process holds: closing it ends the whole tree, and so does this
// process ending by any means, a restart, an update or a crash. A browser left
// running would hold its profile, and every browser after it would hand its
// page to that one and exit. The answer ends the tree now.
func holdTree(cmd *exec.Cmd) func() {
	// The whole tree, besides: a renderer started before the browser joined
	// the job is not in it, and its files stay held until it goes.
	kill := func() { exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(cmd.Process.Pid)).Run() }
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return kill
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE}}
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err == nil {
		var process windows.Handle
		if process, err = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid)); err == nil {
			err = windows.AssignProcessToJobObject(job, process)
			windows.CloseHandle(process)
		}
	}
	if err != nil {
		windows.CloseHandle(job)
		return kill
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			kill()
			windows.CloseHandle(job)
		})
	}
}

// EndLeftovers ends every process whose command line names profile: a
// browser an earlier build left running holds it, and the next one started on
// it hands its page over and exits.
func EndLeftovers(profile string) {
	quoted := strings.ReplaceAll(profile, "'", "''")
	exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
		"Get-CimInstance Win32_Process | Where-Object { $_.ProcessId -ne $PID -and $_.CommandLine -and $_.CommandLine.Contains('"+quoted+"') } | "+
			"ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }").Run()
}
