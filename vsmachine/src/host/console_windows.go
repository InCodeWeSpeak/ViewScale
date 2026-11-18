package host

import (
	"os"

	"golang.org/x/sys/windows"
)

// This program is two things in one file: a window somebody double-clicks, and
// a command line.
const attachParentProcess = ^uintptr(0) // (DWORD)-1

var (
	conKernel32     = windows.NewLazySystemDLL("kernel32.dll")
	procAttachConsl = conKernel32.NewProc("AttachConsole")
)

func console(name string, access uint32) *os.File {
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(name), access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil
	}
	return os.NewFile(uintptr(h), name)
}

// handed says the stream was already pointed somewhere before this ran: a pipe,
// a file, a terminal that gave us one.
func handed(which uint32) bool {
	h, err := windows.GetStdHandle(which)
	return err == nil && h != 0 && h != windows.InvalidHandle
}

func AttachParentConsole() {
	if ok, _, _ := procAttachConsl.Call(attachParentProcess); ok == 0 {
		return
	}
	if !handed(windows.STD_OUTPUT_HANDLE) {
		if f := console("CONOUT$", windows.GENERIC_WRITE); f != nil {
			os.Stdout = f
		}
	}
	if !handed(windows.STD_ERROR_HANDLE) {
		if f := console("CONOUT$", windows.GENERIC_WRITE); f != nil {
			os.Stderr = f
		}
	}
	if !handed(windows.STD_INPUT_HANDLE) {
		if f := console("CONIN$", windows.GENERIC_READ|windows.GENERIC_WRITE); f != nil {
			os.Stdin = f
		}
	}
}
