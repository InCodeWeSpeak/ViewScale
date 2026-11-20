package store

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// systemRoot holds the installs' config.json, Jump Devices and log, one folder a
// Device; their copies of this program are under ProgramRoot.
func SystemRoot() string {
	data := os.Getenv("ProgramData")
	if data == "" {
		return ""
	}
	return filepath.Join(data, "ViewScale")
}

// sessionRoot holds the temporary sessions' logs, one folder a Device, in the
// account the session ran as.
func sessionRoot() string {
	data := os.Getenv("LOCALAPPDATA")
	if data == "" {
		return ""
	}
	return filepath.Join(data, "ViewScale", "sessions")
}

// ProgramRoot is where the installs keep their copies, one folder a Device:
// Program Files, which only administrators can write.
func ProgramRoot() string {
	root := os.Getenv("ProgramFiles")
	if root == "" {
		root = `C:\Program Files`
	}
	return filepath.Join(root, "ViewScale")
}

// DPAPI, scoped to the device, so the service can read back what the
// installer wrote.
func protect(seed []byte) ([]byte, error) {
	return dpapi(windows.CryptProtectData, seed, windows.CRYPTPROTECT_UI_FORBIDDEN|windows.CRYPTPROTECT_LOCAL_MACHINE)
}

func unprotect(stored []byte) ([]byte, error) {
	return dpapi(func(in *windows.DataBlob, name *uint16, entropy *windows.DataBlob,
		reserved uintptr, prompt *windows.CryptProtectPromptStruct, flags uint32,
		out *windows.DataBlob) error {
		return windows.CryptUnprotectData(in, nil, entropy, reserved, prompt, flags, out)
	}, stored, windows.CRYPTPROTECT_UI_FORBIDDEN)
}

func dpapi(call func(*windows.DataBlob, *uint16, *windows.DataBlob, uintptr,
	*windows.CryptProtectPromptStruct, uint32, *windows.DataBlob) error,
	data []byte, flags uint32) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("there is nothing to protect")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	if err := call(&in, nil, nil, 0, nil, flags, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	answer := make([]byte, out.Size)
	copy(answer, unsafe.Slice(out.Data, out.Size))
	return answer, nil
}

// ClaimDir makes the system directory the daemon's before anything is written
// in it. ProgramData lets any account create a folder, and whoever creates one
// owns it, and an owner can always change its permissions back whatever they
// are set to. A folder found owned by anyone but SYSTEM or the administrators
// is removed, with whatever was left in it, and made again; one that cannot be
// removed stops the install rather than being trusted.
func ClaimDir(dir string) error {
	if sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION); err == nil {
		owner, _, err := sd.Owner()
		if err != nil || !(owner.IsWellKnown(windows.WinLocalSystemSid) || owner.IsWellKnown(windows.WinBuiltinAdministratorsSid)) {
			if err := os.RemoveAll(dir); err != nil {
				return errors.New(dir + " belongs to another account and could not be removed. Remove it, then install again.")
			}
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return secureDir(dir)
}

// secureDir gives the daemon's own directory a DACL of its own: SYSTEM and the
// administrators, and nobody else, and makes the administrators its owner.
func secureDir(dir string) error {
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return err
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return err
	}
	whoever := func(sid *windows.SID) windows.TRUSTEE {
		return windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_GROUP,
			TrusteeValue: windows.TrusteeValueFromSID(sid),
		}
	}
	entries := []windows.EXPLICIT_ACCESS{
		{ // the account the daemon runs as, and the administrators behind it
			AccessPermissions: windows.GENERIC_ALL,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee:           whoever(system),
		},
		{
			AccessPermissions: windows.GENERIC_ALL,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee:           whoever(admins),
		},
	}
	acl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return err
	}
	// Protected: what ProgramData grants stops here.
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		admins, nil, acl, nil)
}

// AdoptDir is where a hand-off file is written for an elevated copy.
func AdoptDir() string { return os.TempDir() }

// ProtectAdopt closes a hand-off file to everyone but administrators and the
// system, which is who an elevated copy runs as.
func ProtectAdopt(path string) error {
	return exec.Command("icacls", path, "/inheritance:r",
		"/grant:r", "*S-1-5-32-544:R", "/grant:r", "*S-1-5-18:R").Run()
}
