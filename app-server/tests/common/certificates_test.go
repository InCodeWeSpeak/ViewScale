package common_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"os"
	"path/filepath"
	"testing"
)

func TestLocal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	certFile, keyFile, err := common.LocalCert(dir)
	if err != nil {
		t.Fatal(err)
	}
	if certFile != filepath.Join(dir, "cert.pem") || keyFile != filepath.Join(dir, "key.pem") {
		t.Fatalf("%s %s", certFile, keyFile)
	}
	cert, err := common.ReadCert(certFile)
	if err != nil {
		t.Fatal(err)
	}
	if cert.IsCA {
		t.Fatal("it is an authority")
	}
	if years := cert.NotAfter.Sub(cert.NotBefore).Hours() / 24 / 365; years < 9.9 || years > 10.1 {
		t.Fatalf("it lasts %.1f years", years)
	}
	if _, err := os.Stat(filepath.Join(dir, "ca.pem")); err == nil {
		t.Fatal("an authority was made")
	}
	first, _ := os.ReadFile(certFile)

	// A later start changes nothing.
	if _, _, err := common.LocalCert(dir); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(certFile); string(again) != string(first) {
		t.Fatal("a current certificate was made again")
	}

	// A missing key is a new certificate.
	os.Remove(keyFile)
	if _, _, err := common.LocalCert(dir); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(certFile); string(after) == string(first) {
		t.Fatal("a certificate with no key was kept")
	}
}
