//go:build linux

package host_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"slices"
	"testing"
)

// A program for the person on the seat runs as their account, with their
// runtime directory and, where asked, their session bus, and nothing else
// added in front of it.
func TestSeatLine(t *testing.T) {
	got := host.SeatLine("1000", "kevin", host.SeatBus, "gdbus", "call", "--session")
	want := []string{"-u", "kevin", "--", "env", "XDG_RUNTIME_DIR=/run/user/1000",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus", "gdbus", "call", "--session"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	got = host.SeatLine("1000", "kevin", 0, "pw-record", "-")
	want = []string{"-u", "kevin", "--", "env", "XDG_RUNTIME_DIR=/run/user/1000", "pw-record", "-"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}

// The compositor's socket is the lowest-numbered one bound, whatever number it
// took, and never a lock file, a stale socket or anything else in the runtime
// directory.
func TestLowestWayland(t *testing.T) {
	names := []string{"bus", "wayland-0", "wayland-0.lock", "wayland-1", "wayland-1.lock", "wayland-10", "wayland-x", "pipewire-0"}
	for _, tc := range []struct {
		bound []string
		want  string
	}{
		{[]string{"wayland-0", "wayland-1"}, "wayland-0"},
		{[]string{"wayland-1", "wayland-10"}, "wayland-1"},
		{[]string{"wayland-10", "wayland-0.lock", "bus"}, "wayland-10"},
		{[]string{"wayland-x", "pipewire-0"}, ""},
		{nil, ""},
	} {
		if got := host.LowestWayland(names, func(name string) bool { return slices.Contains(tc.bound, name) }); got != tc.want {
			t.Errorf("bound %v: got %q, want %q", tc.bound, got, tc.want)
		}
	}
}

// A session with no uid, or one logind does not know as a person's ("user"
// class, never the greeter's), is nobody on the seat. Root's own desktop is a
// person's: what it is depends on logind, so only the refusals are tested here.
func TestSeatPersonRefusals(t *testing.T) {
	if host.SeatPerson("c1", "") {
		t.Error("a session with no uid was taken for a person")
	}
	if host.SeatPerson("no-such-session", "1000") {
		t.Error("a session logind does not know was taken for a person")
	}
}
