package common_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

var b64 = base64.RawURLEncoding

// signed is a JWT of claims with header, signed by key: RS256 for an RSA
// key, ES256 for a P-256 one.
func signed(t *testing.T, key crypto.Signer, header, claims map[string]any) string {
	t.Helper()
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	in := b64.EncodeToString(h) + "." + b64.EncodeToString(c)
	sum := sha256.Sum256([]byte(in))
	var sig []byte
	switch k := key.(type) {
	case *rsa.PrivateKey:
		s, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, sum[:])
		if err != nil {
			t.Fatal(err)
		}
		sig = s
	case *ecdsa.PrivateKey:
		r, s, err := ecdsa.Sign(rand.Reader, k, sum[:])
		if err != nil {
			t.Fatal(err)
		}
		sig = append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	}
	return in + "." + b64.EncodeToString(sig)
}

// jwkOf is key's public half as a JWK named kid.
func jwkOf(t *testing.T, kid string, key crypto.Signer) map[string]any {
	t.Helper()
	switch k := key.Public().(type) {
	case *rsa.PublicKey:
		return map[string]any{"kty": "RSA", "kid": kid, "use": "sig", "n": b64.EncodeToString(k.N.Bytes()),
			"e": b64.EncodeToString(big.NewInt(int64(k.E)).Bytes())}
	case *ecdsa.PublicKey:
		raw, err := k.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		return map[string]any{"kty": "EC", "kid": kid, "crv": "P-256", "x": b64.EncodeToString(raw[1:33]), "y": b64.EncodeToString(raw[33:])}
	}
	t.Fatal("no such key")
	return nil
}

// keyServer serves keys as a JWKS over TLS, counting each fetch, and has
// every outbound call trust it while the test runs.
func keyServer(t *testing.T, keys ...map[string]any) (string, *atomic.Int32) {
	t.Helper()
	var fetched atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetched.Add(1)
		json.NewEncoder(w).Encode(map[string]any{"keys": keys})
	}))
	t.Cleanup(srv.Close)
	was := http.DefaultTransport
	http.DefaultTransport = srv.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = was })
	return srv.URL + "/keys", &fetched
}

func TestVerifyJWT(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	url, fetched := keyServer(t, jwkOf(t, "r1", rsaKey), jwkOf(t, "e1", ecKey))
	ctx := t.Context()
	if n, err := common.FetchKeys(ctx, common.Outbound(), url); err != nil || n != 2 {
		t.Fatalf("%d keys: %v", n, err)
	}
	want := common.JWTWant{KeysURL: url, Issuer: "https://team.example", Audience: "aud-1"}
	now := time.Now()
	claims := func(change map[string]any) map[string]any {
		c := map[string]any{"iss": want.Issuer, "aud": want.Audience, "sub": "u1", "email": "a@example.com", "exp": now.Add(time.Minute).Unix()}
		for k, v := range change {
			if v == nil {
				delete(c, k)
			} else {
				c[k] = v
			}
		}
		return c
	}
	rs := map[string]any{"alg": "RS256", "kid": "r1"}
	for name, token := range map[string]string{
		"RS256":              signed(t, rsaKey, rs, claims(nil)),
		"ES256":              signed(t, ecKey, map[string]any{"alg": "ES256", "kid": "e1"}, claims(nil)),
		"aud as a list":      signed(t, rsaKey, rs, claims(map[string]any{"aud": []string{"else", "aud-1"}})),
		"no kid":             signed(t, rsaKey, map[string]any{"alg": "RS256"}, claims(nil)),
		"expired, in leeway": signed(t, rsaKey, rs, claims(map[string]any{"exp": now.Add(-30 * time.Second).Unix()})),
	} {
		got, err := common.VerifyJWT(ctx, common.Outbound(), token, want, now)
		if err != nil || got["email"] != "a@example.com" {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	for name, c := range map[string]struct{ token, said string }{
		"not a JWT":       {"abc.def", "token is not a JWT"},
		"alg none":        {signed(t, rsaKey, map[string]any{"alg": "none", "kid": "r1"}, claims(nil)), "token alg must be RS256 or ES256"},
		"HS256":           {signed(t, rsaKey, map[string]any{"alg": "HS256", "kid": "r1"}, claims(nil)), "token alg must be RS256 or ES256"},
		"another key":     {signed(t, other, rs, claims(nil)), "token signature invalid"},
		"ES256 on an RSA": {signed(t, ecKey, map[string]any{"alg": "ES256", "kid": "r1"}, claims(nil)), "token signature invalid"},
		"wrong iss":       {signed(t, rsaKey, rs, claims(map[string]any{"iss": "https://else.example"})), "token iss is not sign_in.iap.issuer"},
		"wrong aud":       {signed(t, rsaKey, rs, claims(map[string]any{"aud": "aud-2"})), "token aud does not hold sign_in.iap.audience"},
		"no exp":          {signed(t, rsaKey, rs, claims(map[string]any{"exp": nil})), "token has no exp"},
		"expired":         {signed(t, rsaKey, rs, claims(map[string]any{"exp": now.Add(-2 * time.Minute).Unix()})), "token expired"},
		"not yet":         {signed(t, rsaKey, rs, claims(map[string]any{"nbf": now.Add(2 * time.Minute).Unix()})), "token not yet valid"},
	} {
		if got, err := common.VerifyJWT(ctx, common.Outbound(), c.token, want, now); err == nil || err.Error() != c.said {
			t.Errorf("%s: %v, %v, want %q", name, got, err, c.said)
		}
	}
	// A kid it does not hold fetches the set again, once a minute at most.
	before := fetched.Load()
	unknown := signed(t, other, map[string]any{"alg": "RS256", "kid": "r9"}, claims(nil))
	for range 3 {
		if _, err := common.VerifyJWT(ctx, common.Outbound(), unknown, want, now); err == nil || err.Error() != "token key unknown" {
			t.Fatalf("an unknown kid: %v", err)
		}
	}
	if n := fetched.Load() - before; n > 1 {
		t.Errorf("the keys were fetched %d times for an unknown kid", n)
	}
}

// A URL that answers no keys is refused.
func TestFetchKeysRefusesNoKeys(t *testing.T) {
	url, _ := keyServer(t)
	if _, err := common.FetchKeys(t.Context(), common.Outbound(), url); err == nil {
		t.Fatal("an empty key set was taken")
	}
	url, _ = keyServer(t, map[string]any{"kty": "oct", "kid": "s", "k": "c2VjcmV0"})
	if _, err := common.FetchKeys(t.Context(), common.Outbound(), url); err == nil {
		t.Fatal("a set of a shared secret was taken")
	}
}
