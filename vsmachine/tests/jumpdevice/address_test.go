package jumpdevice_test

import (
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/jumpdevice"
)

// A page opens at its protocol, host, port and path.
func TestHomeIsProtocolHostPortPath(t *testing.T) {
	for _, c := range []struct {
		target jumpdevice.Target
		want   string
	}{
		{jumpdevice.Target{Protocol: "https", Address: "10.0.0.5", Port: 443}, "https://10.0.0.5:443/"},
		{jumpdevice.Target{Protocol: "http", Address: "kvm.lan", Port: 8080, Path: "/x"}, "http://kvm.lan:8080/x"},
		{jumpdevice.Target{Protocol: "https", Address: "fe80::1", Port: 443, Path: "/a?b=c"}, "https://[fe80::1]:443/a?b=c"},
	} {
		if got := jumpdevice.Home(c.target).String(); got != c.want {
			t.Errorf("%+v: %s, want %s", c.target, got, c.want)
		}
	}
}

// What is typed in the address bar is read as a browser's address bar reads
// it, against the page's own address, and only http and https are opened.
func TestAddressAsTyped(t *testing.T) {
	home := jumpdevice.Home(jumpdevice.Target{Protocol: "https", Address: "10.0.0.5", Port: 8443, Path: "/x"})
	for typed, want := range map[string]string{
		"https://example.com/x/abc": "https://example.com/x/abc",
		"http://example.com":        "http://example.com",
		"/x/abc":                    "https://10.0.0.5:8443/x/abc",
		"?page=2":                   "https://10.0.0.5:8443/x?page=2",
		"example.com/x":             "https://example.com/x",
		"  10.0.0.6:81/a  ":         "https://10.0.0.6:81/a",
	} {
		if got, err := jumpdevice.Address(home, typed); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", typed, got, err, want)
		}
	}
	for _, typed := range []string{"file:///etc/passwd", "javascript:alert(1)", "chrome://settings", "ftp://example.com"} {
		if got, err := jumpdevice.Address(home, typed); err == nil {
			t.Errorf("%q opened %q", typed, got)
		}
	}
}
