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

// Nothing is ever run as root or as the login screen's own account.
func TestSeatPersonRefusals(t *testing.T) {
	for _, s := range []struct{ uid, name string }{
		{"", "kevin"}, {"0", "root"}, {"1000", ""}, {"120", "gdm"}, {"115", "Debian-gdm"},
	} {
		if host.SeatPerson(s.uid, s.name) {
			t.Errorf("%s (%s) was taken for a person", s.name, s.uid)
		}
	}
	if !host.SeatPerson("1000", "kevin") {
		t.Error("a signed-in person was refused")
	}
}
