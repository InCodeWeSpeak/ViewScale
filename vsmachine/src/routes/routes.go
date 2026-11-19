// Package routes is the Appliances this Device carries: what the app server
// last said it carries, each kept in a folder of its own, and the watch that
// tries each one's port and says which answer, which is all that makes an
// Appliance online. A channel opened for one is held to the Appliance's own
// Policy (gate.Appliance), and carries nothing but a connection there
// (terminal).
//
// Each Appliance's folder is appliances/<id> beside the Device's config.json.
// Its config.json is where it is, the Policy held for it and the SSH host key
// it showed first; its profile folder is what a Web Appliance's page signs in
// with. Its Policy is taken or kept by the Device's own Policy updates switch,
// as the Device's own Policy is: with updates off, an Appliance keeps the
// Policy it holds until Get Policy is pressed. Where it is, and whether it is
// carried at all, is always taken.
package routes

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/configfile"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/route"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// beat is how often each Appliance's port is tried.
const beat = time.Minute

// appliance is one Appliance's config.json.
type appliance struct {
	wire.RoutedDevice
	// HostKeyFingerprint is the SSH host key it showed first. One showing
	// another is refused, since that is what somebody in the middle looks like.
	HostKeyFingerprint string `json:"host_key_fingerprint,omitempty"`
}

// Routes is what this Device carries, as the app server last said, with the
// Policy held for each.
type Routes struct {
	// dir is the appliances folder, empty for a temporary session, which
	// keeps nothing on disk.
	dir string
	// carries is whether the Policy this Device holds carries anything now,
	// and said is the watch saying what answered.
	carries func() bool
	said    func(wire.RoutedStateParams)

	mu      sync.Mutex
	devices map[string]*appliance
	once    sync.Once
	// Wakes the watch, so a change is tried now and not at the next beat.
	wake chan struct{}
}

// New is the Appliances kept in dir, the Device's folder, empty for none.
func New(dir string, carries func() bool, said func(wire.RoutedStateParams)) *Routes {
	r := &Routes{carries: carries, said: said, devices: map[string]*appliance{}, wake: make(chan struct{}, 1)}
	if dir == "" {
		return r
	}
	r.dir = filepath.Join(dir, configfile.AppliancesFolder)
	entries, _ := os.ReadDir(r.dir)
	for _, entry := range entries {
		var a appliance
		if !entry.IsDir() || configfile.Read(filepath.Join(r.dir, entry.Name(), configfile.Name), &a) != nil || a.ID != entry.Name() {
			continue
		}
		r.devices[a.ID] = &a
	}
	return r
}

// Set is the app server saying what this Device carries now. take is whether
// a Policy offered for an Appliance already held replaces the one it holds; a
// new Appliance takes the one offered, having none. It answers what is held
// now, whether any Appliance was added or moved, and those gone or moved,
// protocol and all, whose shared sessions go with them.
func (r *Routes) Set(devices []wire.RoutedDevice, take bool) (held map[string]wire.RoutedDevice, changed bool, forgotten []string) {
	next := make(map[string]*appliance, len(devices))
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, device := range devices {
		a := &appliance{RoutedDevice: device}
		if had, ok := r.devices[device.ID]; ok {
			a.HostKeyFingerprint = had.HostKeyFingerprint
			if !take {
				a.Policy, a.Hash = had.Policy, had.Hash
			}
			if !same(had, a) {
				r.write(a)
			}
		} else {
			r.write(a)
		}
		next[device.ID] = a
	}
	changed = len(next) != len(r.devices)
	for id, now := range next {
		if had, ok := r.devices[id]; !ok || had.Address != now.Address || had.Port != now.Port {
			changed = true
		}
	}
	for id, had := range r.devices {
		if now, ok := next[id]; !ok || had.Address != now.Address || had.Port != now.Port || had.Protocol != now.Protocol {
			forgotten = append(forgotten, id)
		}
	}
	r.devices = next
	held = make(map[string]wire.RoutedDevice, len(next))
	for id, a := range next {
		held[id] = a.RoutedDevice
	}
	return held, changed, forgotten
}

// Prune removes the folder of every Appliance no longer carried, its profile
// with it. It is run once their sessions have ended, so nothing holds a file
// in one.
func (r *Routes) Prune() {
	if r.dir == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entries, _ := os.ReadDir(r.dir)
	for _, entry := range entries {
		if _, ok := r.devices[entry.Name()]; !ok {
			os.RemoveAll(filepath.Join(r.dir, entry.Name()))
		}
	}
}

// same is whether a and b would be written the same.
func same(a, b *appliance) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// write keeps a in its config.json, with r.mu held.
func (r *Routes) write(a *appliance) {
	if r.dir == "" {
		return
	}
	if raw, err := json.MarshalIndent(a, "", "  "); err == nil {
		configfile.Replace(filepath.Join(r.dir, a.ID, configfile.Name), raw)
	}
}

// Hashes is the hash of the Policy held for each Appliance, by its id, as the
// app server is told it.
func (r *Routes) Hashes() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]string, len(r.devices))
	for id, a := range r.devices {
		out[id] = a.Hash
	}
	return out
}

// Pin answers the SSH host key held for the Appliance id, keeping fingerprint
// as it when it holds none (route.HostKeys).
func (r *Routes) Pin(id, fingerprint string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.devices[id]
	if !ok {
		return fingerprint
	}
	if a.HostKeyFingerprint == "" {
		a.HostKeyFingerprint = fingerprint
		r.write(a)
	}
	return a.HostKeyFingerprint
}

// Browser is the folder a Web Appliance's browser keeps what it signs in with,
// between one opening and the next: in its own folder, or for a temporary
// session, which keeps nothing of its own, in the temp folder.
func (r *Routes) Browser(id string) string {
	if r.dir == "" {
		return filepath.Join(os.TempDir(), "vsmachine-appliances", id)
	}
	return filepath.Join(r.dir, id, "browser")
}

// Watch starts the watch the first time it is called, to run until ctx
// ends, and has it try every port now when what is carried changed.
func (r *Routes) Watch(ctx context.Context, changed bool) {
	r.once.Do(func() { go r.watch(ctx) })
	if changed {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

// For is the Appliance id as this Device holds it: one it was told it
// carries, with the Policy it holds for it. Whether it carries the connection
// is asked as the channel opens.
func (r *Routes) For(id string) (*wire.RoutedDevice, error) {
	r.mu.Lock()
	held, ok := r.devices[id]
	r.mu.Unlock()
	if !ok {
		return nil, wire.RefusedBy(wire.FeatureUnavailable("route_not_held", "Route", "Appliance not in routed.set yet"))
	}
	device := held.RoutedDevice
	return &device, nil
}

// watch tries each port and says what answered, until ctx ends.
func (r *Routes) watch(ctx context.Context) {
	for ctx.Err() == nil {
		r.mu.Lock()
		held := make([]wire.RoutedDevice, 0, len(r.devices))
		for _, device := range r.devices {
			held = append(held, device.RoutedDevice)
		}
		r.mu.Unlock()
		// Nothing is tried while the Policy it holds carries nothing.
		carries := r.carries()
		state := wire.RoutedStateParams{Online: []string{}, Offline: []string{}}
		var wait sync.WaitGroup
		var mu sync.Mutex
		for _, device := range held {
			wait.Add(1)
			go func() {
				defer wait.Done()
				up := carries && route.Answers(device.Address, device.Port)
				mu.Lock()
				defer mu.Unlock()
				if up {
					state.Online = append(state.Online, device.ID)
				} else {
					state.Offline = append(state.Offline, device.ID)
				}
			}()
		}
		wait.Wait()
		if len(held) > 0 {
			r.said(state)
		}
		select {
		case <-ctx.Done():
		case <-time.After(beat):
		case <-r.wake:
		}
	}
}
