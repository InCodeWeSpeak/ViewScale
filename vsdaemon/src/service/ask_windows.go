package service

// AskInstall, AskConsole and OfferReboot are Linux's: a Windows install sets nothing up
// that waits for a reboot.
func AskInstall() bool              { return true }
func AskConsole() (yes, asked bool) { return true, false }
func OfferReboot()                  {}
