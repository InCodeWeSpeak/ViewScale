package common_test

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// The ASCII key of RFC 6238's SHA-1 vectors, in base32.
const rfcSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

// RFC 6238, appendix B, the last six of each eight digits.
func TestTOTPVectors(t *testing.T) {
	for at, want := range map[int64]string{
		59: "287082", 1111111109: "081804", 1111111111: "050471",
		1234567890: "005924", 2000000000: "279037", 20000000000: "353130",
	} {
		if got := common.TOTPCode(rfcSecret, common.TOTPStep(at)); got != want {
			t.Errorf("at %d: %s, want %s", at, got, want)
		}
	}
}

// One step of drift each way, and no further.
func TestTOTPDrift(t *testing.T) {
	const at = 1234567890
	now := common.TOTPStep(at)
	for step, want := range map[int64]bool{now - 2: false, now - 1: true, now: true, now + 1: true, now + 2: false} {
		got, ok := common.TOTPMatch(rfcSecret, common.TOTPCode(rfcSecret, step), at, 0)
		if ok != want || (ok && got != step) {
			t.Errorf("%d from now: step %d, %v", step-now, got, ok)
		}
	}
}

// The step accepted and every one before it are spent.
func TestTOTPUsedStep(t *testing.T) {
	const at = 1234567890
	now := common.TOTPStep(at)
	code := common.TOTPCode(rfcSecret, now)
	if _, ok := common.TOTPMatch(rfcSecret, code, at, now); ok {
		t.Fatal("a code used was accepted")
	}
	if _, ok := common.TOTPMatch(rfcSecret, common.TOTPCode(rfcSecret, now-1), at, now); ok {
		t.Fatal("a code older than one used was accepted")
	}
	if _, ok := common.TOTPMatch(rfcSecret, code, at, now-1); !ok {
		t.Fatal("a code not yet used was refused")
	}
}

func TestTOTPRefusesWhatIsNoCode(t *testing.T) {
	for _, code := range []string{"", "12345", "1234567", "abcdef"} {
		if _, ok := common.TOTPMatch(rfcSecret, code, 1234567890, 0); ok {
			t.Errorf("%q was accepted", code)
		}
	}
	if _, ok := common.TOTPMatch("not base32!", "123456", 1234567890, 0); ok {
		t.Error("a secret that does not read was accepted")
	}
}

func TestTOTPSecret(t *testing.T) {
	a, b := common.TOTPSecret(), common.TOTPSecret()
	if a == b || len(a) != 32 || common.TOTPCode(a, 1) == "" {
		t.Fatalf("%q, %q", a, b)
	}
}

func TestTOTPURI(t *testing.T) {
	u, err := url.Parse(common.TOTPURI("ViewScale", "a+b@example.com", rfcSecret))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Scheme != "otpauth" || u.Host != "totp" || u.Path != "/ViewScale:a+b@example.com" ||
		q.Get("secret") != rfcSecret || q.Get("issuer") != "ViewScale" || q.Get("algorithm") != "SHA1" || q.Get("digits") != "6" || q.Get("period") != "30" {
		t.Fatalf("%s", u)
	}
}

func TestQRCode(t *testing.T) {
	uri, err := common.QRCode(common.TOTPURI("ViewScale", "a@example.com", rfcSecret))
	if err != nil {
		t.Fatal(err)
	}
	raw, ok := strings.CutPrefix(uri, "data:image/svg+xml;base64,")
	if !ok {
		t.Fatal(uri)
	}
	svg, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || !strings.HasPrefix(string(svg), "<svg ") || !strings.Contains(string(svg), "h1v1h-1z") {
		t.Fatalf("%v: %.80s", err, svg)
	}
}
