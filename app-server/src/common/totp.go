// TOTP: time-based one-time codes, RFC 6238: HMAC-SHA-1, six digits, thirty
// seconds, one step of drift each way. Written out here: it is thirty lines of
// standard library. The QR code is the one thing that comes from elsewhere.

package common

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"

	"github.com/boombuler/barcode/qr"
)

const (
	totpPeriod = 30
	totpDigits = 6
	totpDrift  = 1
	// totpSecretSize is how many bytes a secret is: the length of the hash, as
	// RFC 4226 recommends.
	totpSecretSize = 20
	// qrQuiet is the empty border a QR code needs, in modules.
	qrQuiet = 4
)

// totpEncoding is how an authenticator app takes a secret.
var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// TOTPSecret is a new secret, as a person types it.
func TOTPSecret() string {
	b := make([]byte, totpSecretSize)
	rand.Read(b)
	return totpEncoding.EncodeToString(b)
}

// TOTPCode is the code of secret at a step, or "" for a secret that does not
// read.
func TOTPCode(secret string, step int64) string {
	key, err := totpEncoding.DecodeString(secret)
	if err != nil {
		return ""
	}
	mac := hmac.New(sha1.New, key)
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(step)))
	sum := mac.Sum(nil)
	// Dynamic truncation, RFC 4226 5.3.
	at := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[at:at+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, n%1_000_000)
}

// TOTPStep is the step a time falls in, in unix seconds.
func TOTPStep(at int64) int64 { return at / totpPeriod }

// TOTPMatch is the step code belongs to at a time, within the drift and after
// used, the last step accepted, and whether there is one. What was accepted
// once is never accepted again, nor anything older.
func TOTPMatch(secret, code string, at, used int64) (int64, bool) {
	now := TOTPStep(at)
	for step := now - totpDrift; step <= now+totpDrift; step++ {
		want := TOTPCode(secret, step)
		if step > used && want != "" && subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// TOTPURI is secret as an authenticator app reads it from a QR code.
func TOTPURI(issuer, account, secret string) string {
	q := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"},
		"digits": {fmt.Sprint(totpDigits)}, "period": {fmt.Sprint(totpPeriod)}}
	return "otpauth://totp/" + url.PathEscape(issuer+":"+account) + "?" + q.Encode()
}

// QRCode is text as a QR code: an SVG in a data URI, for an img to show.
func QRCode(text string) (string, error) {
	code, err := qr.Encode(text, qr.M, qr.Auto)
	if err != nil {
		return "", err
	}
	box := code.Bounds()
	side := box.Dx() + 2*qrQuiet
	var path strings.Builder
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			if r, _, _, _ := code.At(x, y).RGBA(); r == 0 {
				fmt.Fprintf(&path, "M%d %dh1v1h-1z", x-box.Min.X+qrQuiet, y-box.Min.Y+qrQuiet)
			}
		}
	}
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d"><rect width="%d" height="%d" fill="#fff"/><path d="%s" fill="#000"/></svg>`,
		side, side, side, side, path.String())
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg)), nil
}
