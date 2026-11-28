package routes_test

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/routes"
)

const (
	iapHeader   = "Cf-Access-Jwt-Assertion"
	iapIssuer   = "https://team.cloudflareaccess.com"
	iapAudience = "aud-1"
)

// proxy is an identity-aware proxy's signing key, and where its keys are
// served: /keys holds the key, /empty none.
type proxy struct {
	key  *rsa.PrivateKey
	keys string
	none string
}

// newProxy serves a fresh key over TLS, every outbound call trusting it
// while the test runs.
func newProxy(t *testing.T) *proxy {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwk := map[string]any{"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256",
		"n": b64.EncodeToString(key.N.Bytes()), "e": b64.EncodeToString(big.NewInt(int64(key.E)).Bytes())}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/keys" {
			json.NewEncoder(w).Encode(map[string]any{"keys": []any{jwk}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{})
	}))
	t.Cleanup(srv.Close)
	was := http.DefaultTransport
	http.DefaultTransport = srv.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = was })
	return &proxy{key: key, keys: srv.URL + "/keys", none: srv.URL + "/empty"}
}

var b64 = base64.RawURLEncoding

// token is a JWT the proxy signed with key, for address, its claims changed
// by change: a nil value takes a claim out.
func (p *proxy) token(t *testing.T, key *rsa.PrivateKey, address string, change map[string]any) string {
	t.Helper()
	claims := map[string]any{"iss": iapIssuer, "aud": []string{iapAudience}, "sub": "sub-" + address, "email": address,
		"exp": time.Now().Add(time.Minute).Unix(), "nbf": time.Now().Unix()}
	for k, v := range change {
		if v == nil {
			delete(claims, k)
		} else {
			claims[k] = v
		}
	}
	h, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": "k1"})
	c, _ := json.Marshal(claims)
	in := b64.EncodeToString(h) + "." + b64.EncodeToString(c)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return in + "." + b64.EncodeToString(sig)
}

// iapValue is sign_in with the password and the proxy on, as sent.
func (p *proxy) iapValue(change map[string]any) map[string]any {
	iap := map[string]any{"enabled": true, "header": iapHeader, "keys_url": p.keys, "issuer": iapIssuer, "audience": iapAudience}
	for k, v := range change {
		iap[k] = v
	}
	return map[string]any{"password": map[string]any{"enabled": true},
		"sso": map[string]any{"enabled": false, "issuer": nil, "client_id": nil}, "iap": iap}
}

// iapOn turns the proxy on beside the password, written straight in.
func (p *proxy) iapOn(t *testing.T, db *sql.DB) {
	t.Helper()
	v, _ := json.Marshal(p.iapValue(map[string]any{"email_claim": "email"}))
	if _, err := db.Exec("INSERT OR REPLACE INTO settings (key,value) VALUES ('sign_in',?)", string(v)); err != nil {
		t.Fatal(err)
	}
}

// The proxy vouches for a member by the token in its header, and for nobody
// else; a token it did not sign, for somebody else, or late, opens nothing.
func TestIAPSignIn(t *testing.T) {
	h, db, _ := appServer(t)
	p := newProxy(t)
	if a := call(h, "POST", "/api/sign-in/iap", nil); a.status != 404 || a.body["error"] != "Sign-in provider not found." {
		t.Fatalf("off: %d %v", a.status, a.body)
	}
	p.iapOn(t, db)
	join(t, db, "known@example.com")
	if a := call(h, "GET", "/api/sign-in", nil); a.status != 200 || a.body["iap"] != true || a.body["password"] != true || a.body["sso"] != false {
		t.Fatalf("providers: %d %v", a.status, a.body)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		headers []string
		status  int
		said    string
	}{
		"no header":     {nil, 401, "IAP failed: Cf-Access-Jwt-Assertion header missing."},
		"another key":   {[]string{iapHeader, p.token(t, other, "known@example.com", nil)}, 401, "IAP failed: token signature invalid."},
		"wrong aud":     {[]string{iapHeader, p.token(t, p.key, "known@example.com", map[string]any{"aud": "aud-2"})}, 401, "IAP failed: token aud does not hold sign_in.iap.audience."},
		"expired":       {[]string{iapHeader, p.token(t, p.key, "known@example.com", map[string]any{"exp": time.Now().Add(-5 * time.Minute).Unix()})}, 401, "IAP failed: token expired."},
		"no email":      {[]string{iapHeader, p.token(t, p.key, "known@example.com", map[string]any{"email": nil})}, 401, "IAP failed: token has no email claim."},
		"a stranger":    {[]string{iapHeader, p.token(t, p.key, "stranger@example.com", nil)}, 403, "Account disabled."},
		"another site":  {[]string{iapHeader, p.token(t, p.key, "known@example.com", nil), "Origin", "https://evil.example"}, 403, ""},
		"not a JWT":     {[]string{iapHeader, "x.y"}, 401, "IAP failed: token is not a JWT."},
		"another proxy": {[]string{iapHeader, p.token(t, p.key, "known@example.com", map[string]any{"iss": "https://else.example"})}, 401, "IAP failed: token iss is not sign_in.iap.issuer."},
	} {
		a := call(h, "POST", "/api/sign-in/iap", nil, c.headers...)
		if a.status != c.status || (c.said != "" && a.body["error"] != c.said) || cookie(a) != "" {
			t.Errorf("%s: %d %v", name, a.status, a.body)
		}
	}
	before := accounts(t, db)
	// The header is read whatever its case, and the address in any.
	a := call(h, "POST", "/api/sign-in/iap", nil, "cf-access-jwt-assertion", p.token(t, p.key, "Known@Example.com", nil), "Origin", origin)
	if a.status != 200 || a.body["session_id"] == nil || cookie(a) == "" {
		t.Fatalf("a member: %d %v", a.status, a.body)
	}
	if n := accounts(t, db); n != before {
		t.Fatalf("%d accounts, from %d", n, before)
	}
	me := myRow(h, "", "Cookie", cookie(a))
	if me.status != 200 || me.body["email"] != "known@example.com" || me.body["via"] != "iap" {
		t.Fatalf("me: %d %v", me.status, me.body)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM identities WHERE provider_uid=?", iapIssuer+"|sub-Known@Example.com").Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d identities: %v", n, err)
	}
	// The proxy is trusted with what the member reaches, not their account.
	if a := call(h, "PATCH", "/api/members/me", map[string]any{"password": "a long enough password", "current_password": "x"}, "Cookie", cookie(a)); a.status != 403 || a.body["error"] != "Cannot change the account from an IAP Session." {
		t.Fatalf("own account: %d %v", a.status, a.body)
	}
}

// Turning the proxy on fetches its keys first; a Session it opened neither
// moves it nor turns it off; and moving it signs out what it let in.
func TestIAPSettings(t *testing.T) {
	h, db, _ := appServer(t)
	p := newProxy(t)
	owner := cookie(call(h, "POST", "/api/sessions", map[string]any{"email": "owner@example.com", "password": password}))
	if owner == "" {
		t.Fatal("the owner did not sign in")
	}
	save := func(jar string, value map[string]any) routesAnswer {
		return call(h, "PATCH", "/api/settings/sign_in", map[string]any{"value": value}, "Cookie", jar)
	}
	for name, c := range map[string]struct {
		change map[string]any
		status int
		said   string
	}{
		"keys over http":   {map[string]any{"keys_url": "http://keys.example/certs"}, 400, "sign_in.iap.keys_url must be an https URL."},
		"a header":         {map[string]any{"header": "Bad Header"}, 400, "sign_in.iap.header must be an HTTP header name."},
		"no keys there":    {map[string]any{"keys_url": p.none}, 400, "JWKS fetch failed: no keys at sign_in.iap.keys_url."},
		"no audience":      {map[string]any{"audience": nil}, 409, "sign_in.iap.enabled requires sign_in.iap.header, sign_in.iap.keys_url, sign_in.iap.issuer and sign_in.iap.audience."},
		"enabled not bool": {map[string]any{"enabled": "on"}, 400, "sign_in.iap.enabled must be a boolean."},
	} {
		if a := save(owner, p.iapValue(c.change)); a.status != c.status || a.body["error"] != c.said {
			t.Errorf("%s: %d %v", name, a.status, a.body)
		}
	}
	if a := save(owner, p.iapValue(nil)); a.status != 204 {
		t.Fatalf("on: %d %v", a.status, a.body)
	}
	var kept string
	db.QueryRow("SELECT value FROM settings WHERE key='sign_in'").Scan(&kept)
	if got := common.SignInOf(kept); got.Ways() != "password iap" || got.IAP.EmailClaim != "email" || got.IAP.KeysURL != p.keys {
		t.Fatalf("sign_in is %q", kept)
	}
	byProxy := cookie(call(h, "POST", "/api/sign-in/iap", nil, iapHeader, p.token(t, p.key, "owner@example.com", nil)))
	if byProxy == "" {
		t.Fatal("the owner did not sign in through the proxy")
	}
	if a := save(byProxy, p.iapValue(map[string]any{"audience": "aud-2"})); a.status != 403 || a.body["error"] != "Cannot change sign_in.iap from a Session it signed in." {
		t.Fatalf("moved from its own Session: %d %v", a.status, a.body)
	}
	if a := save(byProxy, p.iapValue(map[string]any{"enabled": false})); a.status != 403 || a.body["error"] != "Cannot change sign_in.iap.enabled from a Session it signed in." {
		t.Fatalf("off from its own Session: %d %v", a.status, a.body)
	}
	if a := save(owner, p.iapValue(map[string]any{"audience": "aud-2"})); a.status != 204 {
		t.Fatalf("moved: %d %v", a.status, a.body)
	}
	if a := myRow(h, "", "Cookie", byProxy); a.status != 401 {
		t.Fatalf("a Session the old audience let in: %d %v", a.status, a.body)
	}
	if a := myRow(h, "", "Cookie", owner); a.status != 200 {
		t.Fatalf("the password Session: %d %v", a.status, a.body)
	}
}

// With every account gone, the owner made at the next start signs in with
// the password whatever the ways in were; the providers stay, off.
func TestRecoveryTurnsPasswordOn(t *testing.T) {
	h, db, _ := appServer(t)
	p := newProxy(t)
	v, _ := json.Marshal(map[string]any{"password": map[string]any{"enabled": false},
		"sso": map[string]any{"enabled": true, "issuer": "https://sso.example", "client_id": "client"},
		"iap": map[string]any{"enabled": true, "header": iapHeader, "keys_url": p.keys, "issuer": iapIssuer, "audience": iapAudience, "email_claim": "email"}})
	if _, err := db.Exec("INSERT OR REPLACE INTO settings (key,value) VALUES ('sign_in',?)", string(v)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM users"); err != nil {
		t.Fatal(err)
	}
	if made, err := routes.Bootstrap(t.Context(), db, "new@example.com", password); !made || err != nil {
		t.Fatalf("%v %v", made, err)
	}
	var kept string
	db.QueryRow("SELECT value FROM settings WHERE key='sign_in'").Scan(&kept)
	got := common.SignInOf(kept)
	if got.Ways() != "password" || got.SSO.Issuer != "https://sso.example" || got.IAP.KeysURL != p.keys {
		t.Fatalf("sign_in is %q", kept)
	}
	if a := call(h, "POST", "/api/sessions", map[string]any{"email": "new@example.com", "password": password}); a.status != 200 || cookie(a) == "" {
		t.Fatalf("%d %v", a.status, a.body)
	}
}
