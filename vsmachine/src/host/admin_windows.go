package host

import (
	"golang.org/x/sys/windows"
)

// Who is at this keyboard, and may they change anything.
func SessionUserIsAdmin() bool {
	var here uint32
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &here) != nil {
		return false
	}
	var token windows.Token
	if windows.WTSQueryUserToken(here, &token) != nil {
		// Nobody is signed in: the sign-in screen and the lock screen have no person
		// at them to be an administrator.
		return false
	}
	defer token.Close()
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return false
	}
	groups, err := token.GetTokenGroups()
	if err != nil {
		return false
	}
	for _, group := range groups.AllGroups() {
		if group.Sid.Equals(admins) {
			return true
		}
	}
	return false
}
