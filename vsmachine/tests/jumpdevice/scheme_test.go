package jumpdevice_test

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/jumpdevice"
)

func hostPort(t *testing.T, address string) (string, int) {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(u.Port())
	return u.Hostname(), n
}

// A port is https when it answers TLS, even a TLS that only offers what Go
// no longer offers by itself, as an old extender's does, and http otherwise.
func TestSchemeFindsOldTLS(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})

	plain := httptest.NewServer(ok)
	defer plain.Close()
	if got := jumpdevice.Scheme(hostPort(t, plain.URL)); got != "http" {
		t.Fatalf("plain HTTP is %q; want http", got)
	}

	modern := httptest.NewTLSServer(ok)
	defer modern.Close()
	if got := jumpdevice.Scheme(hostPort(t, modern.URL)); got != "https" {
		t.Fatalf("TLS is %q; want https", got)
	}

	old := httptest.NewUnstartedServer(ok)
	old.TLS = &tls.Config{MaxVersion: tls.VersionTLS10, CipherSuites: []uint16{tls.TLS_RSA_WITH_AES_128_CBC_SHA}}
	old.StartTLS()
	defer old.Close()
	if got := jumpdevice.Scheme(hostPort(t, old.URL)); got != "https" {
		t.Fatalf("TLS 1.0 with RSA key exchange is %q; want https", got)
	}
}
