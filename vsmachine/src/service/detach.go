package service

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
)

// Serve runs a Device this copy holds, as main does.
type Serve func(keys store.Folder, held *store.Config, seed []byte, appServer string) int
