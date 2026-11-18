package children

import "golang.org/x/sys/windows/svc"

// managed is a service the service manager started.
func managed() bool {
	managed, err := svc.IsWindowsService()
	return err == nil && managed
}
