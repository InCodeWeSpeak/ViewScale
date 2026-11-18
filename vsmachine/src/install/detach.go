package install

import "github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"

// Serve runs a Device this copy holds, as main does.
type Serve func(keys host.Store, held *host.Credentials, seed []byte, appServer string, installed bool, ending string) int
