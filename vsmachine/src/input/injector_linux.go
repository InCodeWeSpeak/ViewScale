package input

import (
	"errors"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
)

// NewLocalInjector drives this process's own session: a wlroots compositor
// through the pointer and keyboard it makes for a client, GNOME's through
// Mutter, an X server over XTEST.
func NewLocalInjector(r role.Role) (Injector, error) {
	if !wayland.On(r) {
		return NewX11Injector(r)
	}
	inj, err := NewWlrInjector()
	if errors.Is(err, ErrNoVirtualInput) {
		return newWaylandInjector()
	}
	if err != nil {
		return nil, err
	}
	return inj, nil
}
