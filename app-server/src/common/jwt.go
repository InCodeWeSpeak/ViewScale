// JWT: a token somebody else signed, checked here with the standard library
// alone: an identity-aware proxy in front of the app server puts one on every
// request. Only RS256 and ES256 are taken, each against a key from the JSON
// Web Key Set at the URL the settings name, kept in memory per URL.

package common

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// jwtLeeway is how far apart two clocks may be.
	jwtLeeway = 60 * time.Second
	// keysAgain is the least time between two fetches of one key set for a
	// key it does not hold, so a token naming keys nobody has cannot have
	// the app server fetch for every request.
	keysAgain = time.Minute
	// keysKept is how long a key set is trusted before it is fetched again,
	// so a key the provider took away stops opening Sessions.
	keysKept = time.Hour
)

// keySet is one URL's keys, by kid, and when they were fetched.
type keySet struct {
	keys    map[string]crypto.PublicKey
	fetched time.Time
}

var keySets = struct {
	sync.Mutex
	byURL map[string]*keySet
}{byURL: map[string]*keySet{}}

// jwk is one key of a set, as RFC 7517 writes it.
type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

// publicKey is k as a key to check a signature with, or nil for one that is
// none of RSA or P-256, or is for encryption.
func (k jwk) publicKey() crypto.PublicKey {
	if k.Use != "" && k.Use != "sig" {
		return nil
	}
	b := func(s string) *big.Int {
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
		if err != nil || len(raw) == 0 {
			return nil
		}
		return new(big.Int).SetBytes(raw)
	}
	switch k.Kty {
	case "RSA":
		n, e := b(k.N), b(k.E)
		if n == nil || e == nil || !e.IsInt64() || e.Int64() < 3 || e.Int64() > 1<<31-1 {
			return nil
		}
		return &rsa.PublicKey{N: n, E: int(e.Int64())}
	case "EC":
		if k.Crv != "P-256" {
			return nil
		}
		x, errX := base64.RawURLEncoding.DecodeString(strings.TrimRight(k.X, "="))
		y, errY := base64.RawURLEncoding.DecodeString(strings.TrimRight(k.Y, "="))
		if errX != nil || errY != nil || len(x) != 32 || len(y) != 32 {
			return nil
		}
		// A point off the curve is refused here.
		key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
		if err != nil {
			return nil
		}
		return key
	}
	return nil
}

// FetchKeys fetches the key set at url once and keeps it, answering how many
// keys it holds that can check a signature. A URL that answers no such set
// is an error.
func FetchKeys(ctx context.Context, calls OutboundCaller, url string) (int, error) {
	set, err := fetchKeys(ctx, calls, url)
	if err != nil {
		return 0, err
	}
	return len(set.keys), nil
}

var errNoKeys = errors.New("no keys")

func fetchKeys(ctx context.Context, calls OutboundCaller, url string) (*keySet, error) {
	ans, err := calls.Get(ctx, url)
	if err != nil || !ans.OK {
		return nil, errNoKeys
	}
	raw, err := json.Marshal(ans.Data["keys"])
	if err != nil {
		return nil, errNoKeys
	}
	var list []jwk
	if json.Unmarshal(raw, &list) != nil {
		return nil, errNoKeys
	}
	set := &keySet{keys: map[string]crypto.PublicKey{}, fetched: time.Now()}
	for _, k := range list {
		if key := k.publicKey(); key != nil {
			set.keys[k.Kid] = key
		}
	}
	if len(set.keys) == 0 {
		return nil, errNoKeys
	}
	keySets.Lock()
	keySets.byURL[url] = set
	keySets.Unlock()
	return set, nil
}

// keysFor is the keys at url that kid can name: the one with that kid, or
// with no kid every key. Fetched when none are kept or they are old, and once
// more for a kid not among them, at most every keysAgain.
func keysFor(ctx context.Context, calls OutboundCaller, url, kid string) ([]crypto.PublicKey, error) {
	keySets.Lock()
	set := keySets.byURL[url]
	keySets.Unlock()
	pick := func(set *keySet) []crypto.PublicKey {
		if kid == "" {
			var all []crypto.PublicKey
			for _, k := range set.keys {
				all = append(all, k)
			}
			return all
		}
		if k, ok := set.keys[kid]; ok {
			return []crypto.PublicKey{k}
		}
		return nil
	}
	stale := set == nil || time.Since(set.fetched) > keysKept
	if !stale {
		if keys := pick(set); len(keys) > 0 || time.Since(set.fetched) < keysAgain {
			return keys, nil
		}
	}
	fresh, err := fetchKeys(ctx, calls, url)
	if err != nil {
		if set != nil && !stale {
			return pick(set), nil
		}
		return nil, err
	}
	return pick(fresh), nil
}

// JWTWant is what a token has to say, and where its keys are.
type JWTWant struct {
	KeysURL, Issuer, Audience string
}

// JWTError is why a token was not taken, in words that follow "failed: ".
type JWTError string

func (e JWTError) Error() string { return string(e) }

// VerifyJWT is the claims of token, once its signature is checked against a
// key at want.KeysURL and it says it is from want.Issuer, for want.Audience,
// and is within its time at now. Anything else is a JWTError saying why.
func VerifyJWT(ctx context.Context, calls OutboundCaller, token string, want JWTWant, now time.Time) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, JWTError("token is not a JWT")
	}
	part := func(i int) ([]byte, error) {
		return base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[i], "="))
	}
	rawHeader, err := part(0)
	if err != nil {
		return nil, JWTError("token is not a JWT")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if json.Unmarshal(rawHeader, &header) != nil {
		return nil, JWTError("token is not a JWT")
	}
	if header.Alg != "RS256" && header.Alg != "ES256" {
		return nil, JWTError("token alg must be RS256 or ES256")
	}
	sig, err := part(2)
	if err != nil {
		return nil, JWTError("token signature invalid")
	}
	keys, err := keysFor(ctx, calls, want.KeysURL, header.Kid)
	if err != nil {
		return nil, JWTError("keys could not be fetched from sign_in.iap.keys_url")
	}
	if len(keys) == 0 {
		return nil, JWTError("token key unknown")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !slices.ContainsFunc(keys, func(k crypto.PublicKey) bool { return signedBy(header.Alg, k, sum[:], sig) }) {
		return nil, JWTError("token signature invalid")
	}
	rawClaims, err := part(1)
	if err != nil {
		return nil, JWTError("token claims unreadable")
	}
	var claims map[string]any
	if json.Unmarshal(rawClaims, &claims) != nil || claims == nil {
		return nil, JWTError("token claims unreadable")
	}
	if iss, _ := claims["iss"].(string); iss != want.Issuer {
		return nil, JWTError("token iss is not sign_in.iap.issuer")
	}
	if !slices.Contains(audiences(claims["aud"]), want.Audience) {
		return nil, JWTError("token aud does not hold sign_in.iap.audience")
	}
	exp, ok := claims["exp"].(float64)
	if !ok {
		return nil, JWTError("token has no exp")
	}
	if now.After(time.Unix(int64(exp), 0).Add(jwtLeeway)) {
		return nil, JWTError("token expired")
	}
	if nbf, ok := claims["nbf"].(float64); ok && now.Add(jwtLeeway).Before(time.Unix(int64(nbf), 0)) {
		return nil, JWTError("token not yet valid")
	}
	return claims, nil
}

// signedBy is whether sig is key's signature of sum under alg.
func signedBy(alg string, key crypto.PublicKey, sum, sig []byte) bool {
	switch k := key.(type) {
	case *rsa.PublicKey:
		return alg == "RS256" && rsa.VerifyPKCS1v15(k, crypto.SHA256, sum, sig) == nil
	case *ecdsa.PublicKey:
		// ES256 is r and s, 32 bytes each, side by side.
		if alg != "ES256" || len(sig) != 64 {
			return false
		}
		return ecdsa.Verify(k, sum, new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
	}
	return false
}

// audiences is aud, one string or a list of them.
func audiences(aud any) []string {
	switch v := aud.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, a := range v {
			if s, ok := a.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
