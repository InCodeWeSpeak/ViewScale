// Package routes is the Appliances this Device carries: what the app server
// last said it carries, and the watch that tries each one's port and says
// which answer, which is all that makes an Appliance online. A channel opened
// for one is held to the Appliance's own Policy (gate.Appliance), and carries
// nothing but a connection there (terminal).
package routes

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"context"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/route"
)

// beat is how often each Appliance's port is tried.
const beat = time.Minute

// Routes is what this Device carries, as the app server last said.
type Routes struct {
	// carries is whether the Policy this Device holds carries anything now,
	// and said is the watch saying what answered.
	carries func() bool
	said    func(wire.RoutedStateParams)

	mu      sync.Mutex
	devices map[string]wire.RoutedDevice
	once    sync.Once
	// Wakes the watch, so a change is tried now and not at the next beat.
	wake chan struct{}
}

func New(carries func() bool, said func(wire.RoutedStateParams)) *Routes {
	return &Routes{carries: carries, said: said, wake: make(chan struct{}, 1)}
}

// Set is the app server saying what this Device carries now. It answers what
// is carried, whether any Appliance was added or moved, and those gone or
// moved, protocol and all, whose shared sessions go with them.
func (r *Routes) Set(devices []wire.RoutedDevice) (held map[string]wire.RoutedDevice, changed bool, forgotten []string) {
	held = make(map[string]wire.RoutedDevice, len(devices))
	for _, device := range devices {
		held[device.ID] = device
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	changed = len(held) != len(r.devices)
	for id, now := range held {
		if had, ok := r.devices[id]; !ok || had.Address != now.Address || had.Port != now.Port {
			changed = true
		}
	}
	for id, had := range r.devices {
		if now, ok := held[id]; !ok || had.Address != now.Address || had.Port != now.Port || had.Protocol != now.Protocol {
			forgotten = append(forgotten, id)
		}
	}
	r.devices = held
	return held, changed, forgotten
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
// carries. Whether it carries the connection is asked as the channel opens.
func (r *Routes) For(id string) (*wire.RoutedDevice, error) {
	r.mu.Lock()
	held, ok := r.devices[id]
	r.mu.Unlock()
	if !ok {
		return nil, wire.RefusedBy(wire.FeatureUnavailable("route_not_held", "Route", "Appliance not in routed.set yet"))
	}
	return &held, nil
}

// watch tries each port and says what answered, until ctx ends.
func (r *Routes) watch(ctx context.Context) {
	for ctx.Err() == nil {
		r.mu.Lock()
		held := make([]wire.RoutedDevice, 0, len(r.devices))
		for _, device := range r.devices {
			held = append(held, device)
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
