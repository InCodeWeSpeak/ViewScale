package service

// AskConsole and OfferReboot are Linux's: a Windows install sets nothing up
// that waits for a reboot.
func AskConsole() (yes, asked bool) { return true, false }
func OfferReboot()                  {}
