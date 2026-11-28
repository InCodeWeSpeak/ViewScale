// Package jumpdevice is the Jump Devices this Device carries: what the app server
// last said it carries, each kept in a folder of its own, and the watch that
// tries each one's port and says which answer, which is all that makes an
// Jump Device online. A channel opened for one is held to the Jump Device's own
// Policy (gate.Jump Device), and carries nothing but a connection there
// (terminal).
//
// Each Jump Device's folder is jump-devices/<id> beside the Device's config.json.
// Its config.json is where it is, the Policy held for it and the SSH host key
// it showed first; its browser folder is the profile of a Web Jump Device's
// browser while it runs, deleted as it starts and here as this Device does, so
// nothing it signed in with outlives it. Its Policy is taken or kept by the Device's own Policy updates switch,
// as the Device's own Policy is: with updates off, a Jump Device keeps the
// Policy it holds until Get Policy is pressed. Where it is, and whether it is
// carried at all, is always taken.
package jumpdevice

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// beat is how often each Jump Device's port is tried.
const beat = time.Minute

// jumpDevice is one Jump Device's config.json.
type jumpDevice struct {
	wire.JumpDevice
	// HostKeyFingerprint is the SSH host key it showed first, and HostKeyType
	// that key's type. One showing another is refused, since that is what
	// somebody in the middle looks like, unless it is trusted in its place.
	HostKeyFingerprint string `json:"host_key_fingerprint,omitempty"`
	HostKeyType        string `json:"host_key_type,omitempty"`
}

// List is what this Device carries, as the app server last said, with the
// Policy held for each.
type List struct {
	// dir is the jump-devices folder, empty for a temporary session, which
	// keeps nothing on disk.
	dir string
	// carries is whether the Policy this Device holds carries anything now,
	// and said is the watch saying what answered.
	carries func() bool
	said    func(wire.JumpDevicesStateParams)

	mu      sync.Mutex
	devices map[string]*jumpDevice
	once    sync.Once
	// Wakes the watch, so a change is tried now and not at the next beat.
	wake chan struct{}
}

// New is the Jump Devices kept in dir, the Device's folder, empty for none.
func NewList(dir string, carries func() bool, said func(wire.JumpDevicesStateParams)) *List {
	r := &List{carries: carries, said: said, devices: map[string]*jumpDevice{}, wake: make(chan struct{}, 1)}
	if dir == "" {
		return r
	}
	r.dir = filepath.Join(dir, store.JumpDevicesFolder)
	entries, _ := os.ReadDir(r.dir)
	for _, entry := range entries {
		var a jumpDevice
		if !entry.IsDir() || store.ReadJSON(filepath.Join(r.dir, entry.Name(), store.ConfigFile), &a) != nil || a.ID != entry.Name() {
			continue
		}
		r.devices[a.ID] = &a
		os.RemoveAll(filepath.Join(r.dir, entry.Name(), "browser"))
	}
	return r
}

// Set is the app server saying what this Device carries now. take is whether
// a Policy offered for a Jump Device already held replaces the one it holds; a
// new Jump Device takes the one offered, having none. It answers what is held
// now, whether any Jump Device was added or moved, and those gone or moved,
// protocol and all, whose shared sessions go with them.
func (r *List) Set(devices []wire.JumpDevice, take bool) (held map[string]wire.JumpDevice, changed bool, forgotten []string) {
	next := make(map[string]*jumpDevice, len(devices))
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, device := range devices {
		a := &jumpDevice{JumpDevice: device}
		if had, ok := r.devices[device.ID]; ok {
			// The host key pinned is the host's at this address: pointed at
			// another, the next connection pins that one's.
			if had.Address == device.Address && had.Port == device.Port {
				a.HostKeyFingerprint, a.HostKeyType = had.HostKeyFingerprint, had.HostKeyType
			}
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
	held = make(map[string]wire.JumpDevice, len(next))
	for id, a := range next {
		held[id] = a.JumpDevice
	}
	return held, changed, forgotten
}

// Prune removes the folder of every Jump Device no longer carried, its profile
// with it. It is run once their sessions have ended, so nothing holds a file
// in one.
func (r *List) Prune() {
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
func same(a, b *jumpDevice) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// write keeps a in its config.json, with r.mu held.
func (r *List) write(a *jumpDevice) {
	if r.dir == "" {
		return
	}
	if raw, err := json.MarshalIndent(a, "", "  "); err == nil {
		store.Replace(filepath.Join(r.dir, a.ID, store.ConfigFile), raw)
	}
}

// Hashes is the hash of the Policy held for each Jump Device, by its id, as the
// app server is told it.
func (r *List) Hashes() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]string, len(r.devices))
	for id, a := range r.devices {
		out[id] = a.Hash
	}
	return out
}

// Pinned is the type and fingerprint of the SSH host key held for the Jump
// Device id, empty for none (HostKeys).
func (r *List) Pinned(id string) (keyType, fingerprint string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a, ok := r.devices[id]; ok {
		return a.HostKeyType, a.HostKeyFingerprint
	}
	return "", ""
}

// Pin holds keyType and fingerprint as the SSH host key of the Jump Device
// id, in place of any held (HostKeys).
func (r *List) Pin(id, keyType, fingerprint string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a, ok := r.devices[id]; ok {
		a.HostKeyType, a.HostKeyFingerprint = keyType, fingerprint
		r.write(a)
	}
}

// Browser is the folder a Web Jump Device's browser keeps its profile in while
// it runs: in its own folder, or for a temporary session, which keeps nothing
// of its own, in the temp folder.
func (r *List) Browser(id string) string {
	if r.dir == "" {
		return filepath.Join(os.TempDir(), "vsmachine-jump-devices", id)
	}
	return filepath.Join(r.dir, id, "browser")
}

// Watch starts the watch the first time it is called, to run until ctx
// ends, and has it try every port now when what is carried changed.
func (r *List) Watch(ctx context.Context, changed bool) {
	r.once.Do(func() { go r.watch(ctx) })
	if changed {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

// For is the Jump Device id as this Device holds it: one it was told it
// carries, with the Policy it holds for it. Whether it carries the connection
// is asked as the channel opens.
func (r *List) For(id string) (*wire.JumpDevice, error) {
	r.mu.Lock()
	held, ok := r.devices[id]
	r.mu.Unlock()
	if !ok {
		return nil, wire.RefusedBy(wire.FeatureUnavailable("jump_device_not_held", "Jump Device", "Jump Device not in jump_devices.set yet"))
	}
	device := held.JumpDevice
	return &device, nil
}

// watch tries each port and says what answered, until ctx ends.
func (r *List) watch(ctx context.Context) {
	for ctx.Err() == nil {
		r.mu.Lock()
		held := make([]wire.JumpDevice, 0, len(r.devices))
		for _, device := range r.devices {
			held = append(held, device.JumpDevice)
		}
		r.mu.Unlock()
		// Nothing is tried while the Policy it holds carries nothing.
		carries := r.carries()
		state := wire.JumpDevicesStateParams{Online: []string{}, Offline: []string{}}
		var wait sync.WaitGroup
		var mu sync.Mutex
		for _, device := range held {
			wait.Add(1)
			go func() {
				defer wait.Done()
				up := carries && Answers(device.Address, device.Port)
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
