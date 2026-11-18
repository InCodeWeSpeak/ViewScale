package input

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// Ctrl+Alt+Delete is a Windows sequence and this setting is a Windows one.
func SecureAttentionCommand([]string) error {
	return wire.Coded("not_windows", "Ctrl+Alt+Delete is a Windows sequence; there is nothing to set here.")
}

// RaiseSecureAttention keeps nothing back: on Linux Ctrl+Alt+Delete goes to the
// desktop like any other keys.
func RaiseSecureAttention(events []wire.InputEvent) ([]wire.InputEvent, error) {
	return events, nil
}
