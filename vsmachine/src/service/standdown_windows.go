package service

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"golang.org/x/sys/windows"
)

// standDownChildren stops the copies of this program running in people's
// sessions, so the file they were started from can be replaced.
func standDownChildren() {
	self, err := host.SelfPath()
	if err != nil {
		return
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snapshot)

	var stopping []windows.Handle
	found, failed := 0, 0
	mine := uint32(os.Getpid())

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if entry.ProcessID == mine || entry.ProcessID == 0 {
			continue
		}
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), filepath.Base(self)) {
			continue
		}
		// SYNCHRONIZE as well as the rest, because this waits for what it stops, and
		// a handle without it cannot be waited on.
		process, err := windows.OpenProcess(
			windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE,
			false, entry.ProcessID)
		if err != nil {
			continue
		}
		// The name is only a filter; the path is the test, so another program that
		// happens to be called the same thing is left alone.
		var buffer [windows.MAX_LONG_PATH]uint16
		size := uint32(len(buffer))
		if err := windows.QueryFullProcessImageName(process, 0, &buffer[0], &size); err == nil {
			path, _ := filepath.EvalSymlinks(windows.UTF16ToString(buffer[:size]))
			if strings.EqualFold(path, self) {
				found++
				if err := windows.TerminateProcess(process, 0); err != nil {
					failed++
					windows.CloseHandle(process)
					continue
				}
				stopping = append(stopping, process)
				continue
			}
		}
		windows.CloseHandle(process)
	}

	// Waited for one at a time, because what matters is that every one of them has
	// gone before the file they were started from is renamed.
	for _, process := range stopping {
		windows.WaitForSingleObject(process, 5000)
		windows.CloseHandle(process)
	}
}
