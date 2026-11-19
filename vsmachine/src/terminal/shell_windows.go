package terminal

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

func diskRoot() string {
	if drive := os.Getenv("SystemDrive"); drive != "" {
		return drive + `\`
	}
	return `C:\`
}

type conShell struct {
	console   windows.Handle
	in        windows.Handle
	process   windows.Handle
	job       windows.Handle
	once      sync.Once
	closeOnce sync.Once
}

// openShell starts PowerShell on a pseudo console of its own: what it writes
// arrives here as a terminal's bytes, and what is typed goes to it as keys. It
// is in a job object whose last handle this process holds, so a service that
// stops takes the shell and everything it started with it.
func openShell(dir string, cols, rows int, out func([]byte), gone func(error)) (Session, error) {
	fail := wire.Failed("terminal_not_started", "Shell start", "")
	var inRead, inWrite, outRead, outWrite windows.Handle
	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, fail
	}
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		windows.CloseHandle(inRead)
		windows.CloseHandle(inWrite)
		return nil, fail
	}
	var console windows.Handle
	if err := windows.CreatePseudoConsole(windows.Coord{X: int16(cols), Y: int16(rows)}, inRead, outWrite, 0, &console); err != nil {
		for _, h := range []windows.Handle{inRead, inWrite, outRead, outWrite} {
			windows.CloseHandle(h)
		}
		return nil, fail
	}
	// The console holds its own ends now.
	windows.CloseHandle(inRead)
	windows.CloseHandle(outWrite)
	s := &conShell{console: console, in: inWrite}
	quit := func() (Session, error) {
		windows.ClosePseudoConsole(console)
		windows.CloseHandle(inWrite)
		windows.CloseHandle(outRead)
		return nil, fail
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return quit()
	}
	defer attrs.Delete()
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, unsafe.Pointer(console), unsafe.Sizeof(console)); err != nil {
		return quit()
	}
	info := &windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	info.Cb = uint32(unsafe.Sizeof(*info))
	// Standard handles of none: without it the shell takes this process's own
	// console, where there is one, rather than the pseudo console.
	info.Flags = windows.STARTF_USESTDHANDLES
	shell := filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`)
	line, err := windows.UTF16PtrFromString(`"` + shell + `" -NoLogo`)
	if err != nil {
		return quit()
	}
	at, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return quit()
	}
	var proc windows.ProcessInformation
	if err := windows.CreateProcess(nil, line, nil, nil, false,
		windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT, nil, at, &info.StartupInfo, &proc); err != nil {
		return quit()
	}
	windows.CloseHandle(proc.Thread)
	s.process = proc.Process
	if job, err := windows.CreateJobObject(nil, nil); err == nil {
		var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
		windows.AssignProcessToJobObject(job, proc.Process)
		s.job = job
	}
	go func() {
		buf := make([]byte, 32<<10)
		for {
			var n uint32
			err := windows.ReadFile(outRead, buf, &n, nil)
			if n > 0 {
				out(append([]byte(nil), buf[:n]...))
			}
			if err != nil {
				break
			}
		}
		windows.CloseHandle(outRead)
	}()
	go func() {
		windows.WaitForSingleObject(proc.Process, windows.INFINITE)
		ended := false
		s.once.Do(func() { ended = true })
		s.release()
		if ended {
			gone(errEnded)
		}
	}()
	return s, nil
}

func (s *conShell) Write(b []byte) error {
	var n uint32
	return windows.WriteFile(s.in, b, &n, nil)
}

func (s *conShell) Resize(cols, rows int) {
	if cols > 0 && rows > 0 {
		windows.ResizePseudoConsole(s.console, windows.Coord{X: int16(cols), Y: int16(rows)})
	}
}

// Close ends the shell and everything it started.
func (s *conShell) Close() {
	s.once.Do(func() {
		if s.job != 0 {
			windows.TerminateJobObject(s.job, 1)
		} else {
			windows.TerminateProcess(s.process, 1)
		}
	})
	s.release()
}

// release lets go of the console and the handles, once: closing the console
// ends the read of its output.
func (s *conShell) release() {
	s.closeOnce.Do(func() {
		windows.ClosePseudoConsole(s.console)
		windows.CloseHandle(s.in)
		if s.job != 0 {
			windows.CloseHandle(s.job)
		}
		windows.CloseHandle(s.process)
	})
}
