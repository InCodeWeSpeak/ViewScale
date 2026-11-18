package screen

import (
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
)

// ---- waking a wlroots screen ---- Hyprland and Sway answer nobody's
// org.freedesktop.ScreenSaver Inhibit unless an idle daemon that serves it is
// running (Omarchy runs none), and nothing outside the compositor can turn a
// slept output back on. Input can: they wake the output on a pointer move and
// count it as activity for their idle timers. So while the screen is being
// watched, a virtual pointer is moved a pixel and back now and then, and once
// more as a screen opens, which wakes an output that went dark while nobody
// watched. On GNOME there is no wlroots virtual pointer, so this does nothing
// and the Inhibit holds the screen instead.

// How often the pointer is nudged while the screen is watched: well inside the
// shortest idle timeout a desktop is likely to set.
const wlrNudgeEvery = 50 * time.Second

var (
	wlrAwakeMu   sync.Mutex
	wlrAwakeStop chan struct{}
)

// wlrKeepAwake starts the nudging, once however often it is asked.
func wlrKeepAwake() {
	wlrAwakeMu.Lock()
	defer wlrAwakeMu.Unlock()
	if wlrAwakeStop != nil {
		return
	}
	stop := make(chan struct{})
	wlrAwakeStop = stop
	go func() {
		tick := time.NewTicker(wlrNudgeEvery)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				wlrNudge()
			}
		}
	}()
}

// wlrLetSleep stops it, when the screen is no longer watched.
func wlrLetSleep() {
	wlrAwakeMu.Lock()
	defer wlrAwakeMu.Unlock()
	if wlrAwakeStop != nil {
		close(wlrAwakeStop)
		wlrAwakeStop = nil
	}
}

// wlrNudge moves a virtual pointer one pixel right and back, and reports
// whether it could: false on a compositor with no wlroots virtual pointer, or
// in a process with no Wayland display to reach.
func wlrNudge() bool {
	w, err := wayland.Dial()
	if err != nil {
		return false
	}
	defer w.Close()
	registry := w.NewID()
	if w.Request(wayland.DisplayID, 1, registry) != nil { // get_registry
		return false
	}
	var seat, pointers wayland.Global
	err = w.Roundtrip(func(ev wayland.Event) {
		if ev.Obj != registry || ev.Op != 0 { // global
			return
		}
		g := wayland.Global{Name: ev.Args.Uint(), Iface: ev.Args.String(), Version: ev.Args.Uint()}
		switch g.Iface {
		case "wl_seat":
			if seat.Iface == "" {
				seat = g
			}
		case "zwlr_virtual_pointer_manager_v1":
			pointers = g
		}
	})
	if err != nil || seat.Iface == "" || pointers.Iface == "" {
		return false
	}
	seatID, err := w.Bind(registry, seat, 1)
	if err != nil {
		return false
	}
	pm, err := w.Bind(registry, pointers, 1)
	if err != nil {
		return false
	}
	pointer := w.NewID()
	if w.Request(pm, 0, seatID, pointer) != nil { // create_virtual_pointer
		return false
	}
	at := uint32(time.Now().UnixMilli())
	// motion takes a distance in 24.8 fixed point: 256 is one pixel.
	w.Request(pointer, 0, at, int32(256), int32(0)) // motion
	w.Request(pointer, 4)                           // frame
	w.Request(pointer, 0, at+1, int32(-256), int32(0))
	w.Request(pointer, 4)
	w.Request(pointer, 8) // destroy
	return w.Roundtrip(func(wayland.Event) {}) == nil
}
