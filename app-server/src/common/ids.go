// Ids: makes the random things the app server hands out: record ids,
// secrets and codes.

package common

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// NewID is an id for a record: its kind, then twelve letters and digits, such
// as ses_k3x9q2m8a1zp.
func NewID(prefix string) string { return prefix + "_" + pick(alphabet, 12) }

// Secret is n random bytes, base64url: a token, a state, a challenge.
func Secret(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Digits is n random digits.
func Digits(n int) string { return pick("0123456789", n) }

// NewJoinCode is a random join code: six digits for a temporary one, from
// 100000, or nine for a permanent one, from 100000000. Neither starts with a
// zero, so a code is its number and needs no padding.
func NewJoinCode(permanent bool) int64 {
	low := int64(100000)
	if permanent {
		low = 100000000
	}
	v, _ := rand.Int(rand.Reader, big.NewInt(9*low))
	return low + v.Int64()
}

// JoinCode is a code as somebody typed it, with or without its dashes and
// the spaces around them: six digits or nine, the first not a zero. ok is
// false for anything else, which is no code and not looked up.
func JoinCode(typed string) (code int64, ok bool) {
	digits := strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, typed)
	if (len(digits) != 6 && len(digits) != 9) || digits[0] == '0' {
		return 0, false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	return n, err == nil
}

// pick is n characters of set, each as likely as any other.
func pick(set string, n int) string {
	out := make([]byte, n)
	max := big.NewInt(int64(len(set)))
	for i := range out {
		v, _ := rand.Int(rand.Reader, max)
		out[i] = set[v.Int64()]
	}
	return string(out)
}

// UUID is a random UUID, version 4: a channel's id.
func UUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Now is the time as the database keeps it, in unix seconds.
func Now() int64 { return time.Now().Unix() }
