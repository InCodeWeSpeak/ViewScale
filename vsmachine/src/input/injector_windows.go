package input

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
)

func NewLocalInjector(role.Role) (Injector, error) { return &screenInjector{}, nil }
