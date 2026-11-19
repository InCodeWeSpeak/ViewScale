package helper

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// The service's own token names SYSTEM; a primary copy moved into the console
// session launches the helper there.
const secureTokenAccess = windows.TOKEN_DUPLICATE | windows.TOKEN_ASSIGN_PRIMARY |
	windows.TOKEN_QUERY | windows.TOKEN_ADJUST_DEFAULT | windows.TOKEN_ADJUST_SESSIONID

// launchAsSystemIn starts a copy of this program as SYSTEM inside one session,
// on one desktop. It inherits no handle: it links back on a pipe only SYSTEM
// can open.
func launchAsSystemIn(session uint32, desktop, line string) (windows.Handle, error) {
	var own windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), secureTokenAccess, &own); err != nil {
		return 0, err
	}
	defer own.Close()
	var dup windows.Token
	if err := windows.DuplicateTokenEx(own, secureTokenAccess, nil, windows.SecurityImpersonation, windows.TokenPrimary, &dup); err != nil {
		return 0, err
	}
	defer dup.Close()
	moved := session
	if err := windows.SetTokenInformation(dup, uint32(windows.TokenSessionId), (*byte)(unsafe.Pointer(&moved)), 4); err != nil {
		return 0, err
	}

	var environment *uint16
	if windows.CreateEnvironmentBlock(&environment, dup, false) == nil {
		defer windows.DestroyEnvironmentBlock(environment)
	}

	var start windows.StartupInfo
	start.Cb = uint32(unsafe.Sizeof(start))
	start.Desktop = windows.StringToUTF16Ptr(desktop)
	var info windows.ProcessInformation
	// CREATE_UNICODE_ENVIRONMENT | CREATE_NO_WINDOW
	if err := windows.CreateProcessAsUser(dup, nil, windows.StringToUTF16Ptr(line),
		nil, nil, false, 0x00000400|0x08000000, environment, nil, &start, &info); err != nil {
		return 0, err
	}
	windows.CloseHandle(info.Thread)
	return info.Process, nil
}
