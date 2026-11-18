package host

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// The service's own token names SYSTEM; a primary copy moved into the console
// session launches the helper there.
const secureTokenAccess = windows.TOKEN_DUPLICATE | windows.TOKEN_ASSIGN_PRIMARY |
	windows.TOKEN_QUERY | windows.TOKEN_ADJUST_DEFAULT | windows.TOKEN_ADJUST_SESSIONID

// LaunchAsSystemIn starts a copy of this program as SYSTEM inside one session,
// on one desktop. The secret goes to it as the first line of its standard
// input, a pipe it inherits and nothing else, because any process on the
// computer can read another's command line.
func LaunchAsSystemIn(session uint32, desktop, line, secret string) (windows.Handle, error) {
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

	// Both ends are made uninheritable, and only the child's end is then marked
	// otherwise; the handle list below keeps every other inheritable handle in
	// this process out of the child.
	var childIn, parentOut windows.Handle
	if err := windows.CreatePipe(&childIn, &parentOut, nil, 0); err != nil {
		return 0, err
	}
	defer windows.CloseHandle(parentOut)
	defer windows.CloseHandle(childIn)
	if err := windows.SetHandleInformation(childIn, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
		return 0, err
	}
	attributes, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return 0, err
	}
	defer attributes.Delete()
	inherited := []windows.Handle{childIn}
	if err := attributes.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST,
		unsafe.Pointer(&inherited[0]), uintptr(len(inherited))*unsafe.Sizeof(inherited[0])); err != nil {
		return 0, err
	}

	var start windows.StartupInfoEx
	start.Cb = uint32(unsafe.Sizeof(start))
	start.Desktop = windows.StringToUTF16Ptr(desktop)
	start.Flags = windows.STARTF_USESTDHANDLES
	start.StdInput = childIn
	start.ProcThreadAttributeList = attributes.List()
	var info windows.ProcessInformation
	// CREATE_UNICODE_ENVIRONMENT | CREATE_NO_WINDOW | EXTENDED_STARTUPINFO_PRESENT
	if err := windows.CreateProcessAsUser(dup, nil, windows.StringToUTF16Ptr(line),
		nil, nil, true, 0x00000400|0x08000000|windows.EXTENDED_STARTUPINFO_PRESENT,
		environment, nil, &start.StartupInfo, &info); err != nil {
		return 0, err
	}
	windows.CloseHandle(info.Thread)
	// The pipe holds far more than one line, so this never waits on the child.
	var wrote uint32
	windows.WriteFile(parentOut, []byte(secret+"\n"), &wrote, nil)
	return info.Process, nil
}
