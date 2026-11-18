package host

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"net"
	"os"
	"runtime"
)

// What the Device says about itself, at join and on every connect.
type sysinfo struct {
	Hostname  string
	OS        string
	OSVersion string
	Arch      string
	RunAs     string
}

func Gather(r role.Role) sysinfo {
	hostname, _ := os.Hostname()
	// Three, because two could not tell the difference that matters: an
	// administrator drives elevated windows and still cannot see a UAC prompt.
	runAs := "user"
	if elevated() {
		runAs = "admin"
	}
	if r.System {
		runAs = "system"
	}
	return sysinfo{
		Hostname:  hostname,
		OS:        runtime.GOOS,
		OSVersion: osVersion(),
		Arch:      runtime.GOARCH,
		RunAs:     runAs,
	}
}

// LocalIPs is this computer's own addresses: every interface that is up,
// without loopback or IPv6 link-local ones, which reach nothing beyond the
// cable they are on.
func LocalIPs() []string {
	var out []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, n.IP.String())
		}
	}
	return out
}
