package routes_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/routes"
)

const (
	host   = "app.example"
	origin = "https://" + host
)

// letters keeps what was sent, by address.
type letters struct {
	mu   sync.Mutex
	sent map[string]string
}

func (l *letters) Send(_ context.Context, _ common.MailSetting, to, _, body string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent[to] = body
	return nil
}

// wait is the message sent to an address. Mail goes without the answer
// waiting for it, so it is waited for here, two seconds at most.
func (l *letters) wait(t *testing.T, to string) string {
	t.Helper()
	for range 200 {
		l.mu.Lock()
		body, sent := l.sent[to]
		delete(l.sent, to)
		l.mu.Unlock()
		if sent {
			return body
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("nothing was sent to %s", to)
	return ""
}

// code is the code sent to an address.
func (l *letters) code(t *testing.T, to string) string {
	t.Helper()
	m := regexp.MustCompile(`code is (\d{3})-(\d{3})`).FindStringSubmatch(l.wait(t, to))
	if m == nil {
		t.Fatalf("no code was sent to %s", to)
	}
	return m[1] + m[2]
}

func appServer(t *testing.T, args ...string) (http.Handler, *sql.DB, *letters) {
	t.Helper()
	return appServerWith(t, func(string) string { return "" }, args...)
}

// appServerWith is an app server reading its environment from getenv.
func appServerWith(t *testing.T, getenv func(string) string, args ...string) (http.Handler, *sql.DB, *letters) {
	return appServerLogging(t, io.Discard, getenv, args...)
}

// appServerLogging is an app server writing its log to log.
func appServerLogging(t *testing.T, log io.Writer, getenv func(string) string, args ...string) (http.Handler, *sql.DB, *letters) {
	t.Helper()
	ctx := context.Background()
	db, err := common.OpenStore(ctx, filepath.Join(t.TempDir(), "app-server.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := common.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	files, err := common.NewSite(fstest.MapFS{"index.html": {Data: []byte("x")}, "login.html": {Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := common.LoadConfig(append([]string{"-owner-email", "owner@example.com"}, args...), getenv)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SealKey, _, err = common.ServerKeyIn(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.Bootstrap(ctx, db, cfg.OwnerEmail, "a long enough password"); err != nil {
		t.Fatal(err)
	}
	mail := &letters{sent: map[string]string{}}
	return routes.NewServer(cfg, db, files, mail, slog.New(slog.NewTextHandler(log, nil))), db, mail
}

// join makes address an Operator, given what a member is given.
func join(t *testing.T, db *sql.DB, address string) {
	t.Helper()
	id := common.NewID("usr")
	if _, err := db.Exec("INSERT INTO users (id,email,created_at,role) VALUES (?,?,1,'operator')", id, address); err != nil {
		t.Fatal(err)
	}
}

type routesAnswer struct {
	status int
	body   map[string]any
	header http.Header
}

func call(h http.Handler, method, path string, body any, headers ...string) routesAnswer {
	var b io.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		b = bytes.NewReader(j)
	}
	r := httptest.NewRequest(method, path, b)
	r.RemoteAddr = "192.0.2.7:4000"
	r.Host = host
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	if arrived := r.Header.Get("Host"); arrived != "" {
		r.Host = arrived
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	a := routesAnswer{status: w.Code, header: w.Header()}
	json.Unmarshal(w.Body.Bytes(), &a.body)
	return a
}

// myRow is the caller's own member row, read as the web app reads it, from
// /api/me with query after it.
func myRow(h http.Handler, query string, headers ...string) routesAnswer {
	return call(h, "GET", "/api/me"+query, nil, headers...)
}

// cookie is the Session cookie an answer set, as a request sends it.
func cookie(a routesAnswer) string {
	for _, c := range a.header.Values("Set-Cookie") {
		if strings.HasPrefix(c, "vs_session=") {
			name, rest, _ := strings.Cut(c, "=")
			value, _, _ := strings.Cut(rest, ";")
			return name + "=" + value
		}
	}
	return ""
}

// password is what every account here signs in with.
const password = "a long enough password"

// member makes address an Operator with the password.
func member(t *testing.T, db *sql.DB, address string) {
	t.Helper()
	join(t, db, address)
	hash, err := common.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE users SET password_hash=? WHERE email=?", hash, address); err != nil {
		t.Fatal(err)
	}
}

func TestPasswordSignIn(t *testing.T) {
	h, db, _ := appServer(t)
	member(t, db, "new@example.com")
	a := call(h, "POST", "/api/sessions", map[string]any{"email": "New@Example.com", "password": password})
	if a.status != 200 || a.body["session_id"] == nil || cookie(a) == "" {
		t.Fatalf("the right password: %d %v", a.status, a.body)
	}
	me := myRow(h, "", "Cookie", cookie(a))
	if me.status != 200 || me.body["email"] != "new@example.com" || me.body["role"] != "operator" || me.body["via"] != "password" {
		t.Fatalf("me: %d %v", me.status, me.body)
	}
	if _, kept := me.body["memberships"]; kept {
		t.Fatalf("me: %v", me.body)
	}
	// Signing out ends it.
	if out := call(h, "DELETE", "/api/sessions/current", nil, "Cookie", cookie(a)); out.status != 204 || !strings.Contains(strings.Join(out.header.Values("Set-Cookie"), ";"), "Max-Age=0") {
		t.Fatalf("sign out: %d %v", out.status, out.header)
	}
	if again := myRow(h, "", "Cookie", cookie(a)); again.status != 401 {
		t.Fatalf("after signing out: %d", again.status)
	}
}

// Every decline is the one refusal to the person, and its real reason in the
// app server's log.
func TestDeclineReasonsAreLogged(t *testing.T) {
	var log bytes.Buffer
	h, db, _ := appServerLogging(t, &log, func(string) string { return "" })
	member(t, db, "new@example.com")
	for _, c := range []struct{ email, password, reason string }{
		{"nobody@example.com", password, "unknown address"},
		{"new@example.com", "not the password at all", "wrong password"},
	} {
		log.Reset()
		a := call(h, "POST", "/api/sessions", map[string]any{"email": c.email, "password": c.password})
		if a.status != 401 || a.body["error"] != "Invalid email or password." {
			t.Fatalf("%s: %d %v", c.reason, a.status, a.body)
		}
		if !strings.Contains(log.String(), `reason="`+c.reason+`"`) || !strings.Contains(log.String(), c.email) {
			t.Fatalf("%s: the log says %q", c.reason, log.String())
		}
	}
	if _, err := db.Exec("UPDATE users SET disabled_at=1 WHERE email='new@example.com'"); err != nil {
		t.Fatal(err)
	}
	log.Reset()
	if a := call(h, "POST", "/api/sessions", map[string]any{"email": "new@example.com", "password": password}); a.status == 200 {
		t.Fatalf("disabled: %d %v", a.status, a.body)
	}
	if !strings.Contains(log.String(), `reason="disabled, or no member"`) {
		t.Fatalf("disabled: the log says %q", log.String())
	}
}

// What the sign-in page needs, and nothing that is gone.
func TestProviders(t *testing.T) {
	h, _, _ := appServer(t)
	a := call(h, "GET", "/api/sign-in", nil)
	if a.status != 200 || len(a.body) != 3 || a.body["password"] != true || a.body["sso"] != false || a.body["iap"] != false {
		t.Fatalf("%d %v", a.status, a.body)
	}
	for _, name := range []string{"google", "microsoft"} {
		if a := call(h, "GET", "/api/sign-in/"+name, nil); a.status != 404 {
			t.Fatalf("%s: %d %v", name, a.status, a.body)
		}
	}
}

func TestNoMemberNoSession(t *testing.T) {
	h, db, _ := appServer(t)
	// A member disabled is no member to sign in as.
	hash, _ := common.HashPassword(password)
	if _, err := db.Exec("INSERT INTO users (id,email,password_hash,created_at,role,disabled_at) VALUES ('usr_left','new@example.com',?,?,'operator',1)", hash, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	a := call(h, "POST", "/api/sessions", map[string]any{"email": "new@example.com", "password": password})
	if a.status != 403 || a.body["error"] != "Account disabled." || cookie(a) != "" {
		t.Fatalf("%d %v", a.status, a.body)
	}
}

// accounts is how many accounts there are.
func accounts(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM users").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A wrong password and an unknown address are the one answer, and neither
// makes anything.
func TestStrangerMakesNoAccount(t *testing.T) {
	h, db, mail := appServer(t)
	member(t, db, "known@example.com")
	before := accounts(t, db)
	stranger := call(h, "POST", "/api/sessions", map[string]any{"email": "stranger@example.com", "password": password})
	wrong := call(h, "POST", "/api/sessions", map[string]any{"email": "known@example.com", "password": "not the one at all"})
	if stranger.status != 401 || stranger.body["error"] != "Invalid email or password." || wrong.status != stranger.status || wrong.body["error"] != stranger.body["error"] || len(wrong.body) != len(stranger.body) {
		t.Fatalf("%d %v, and %d %v", stranger.status, stranger.body, wrong.status, wrong.body)
	}
	if n := accounts(t, db); n != before {
		t.Fatalf("%d accounts, from %d", n, before)
	}
	time.Sleep(100 * time.Millisecond)
	mail.mu.Lock()
	defer mail.mu.Unlock()
	if len(mail.sent) != 0 {
		t.Fatal("mail went out")
	}
}

// provider answers as an OpenID Connect provider does, with an ID token for
// sub at address, and everything else as nothing there.
type provider struct{ sub, address string }

func (p provider) RoundTrip(r *http.Request) (*http.Response, error) {
	var body any = map[string]any{}
	switch {
	case strings.HasSuffix(r.URL.Path, "/.well-known/openid-configuration"):
		body = map[string]any{"issuer": "https://sso.example", "authorization_endpoint": "https://sso.example/authorize", "token_endpoint": "https://sso.example/token"}
	case strings.HasSuffix(r.URL.Path, "/token"):
		claims, _ := json.Marshal(map[string]any{"iss": "https://sso.example", "aud": "client", "sub": p.sub, "email": p.address, "email_verified": true})
		body = map[string]any{"id_token": "x." + base64.RawURLEncoding.EncodeToString(claims) + ".x"}
	}
	j, _ := json.Marshal(body)
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(j)), Request: r}, nil
}

// ssoSignIn is the provider sending address back to the app server.
func ssoSignIn(h http.Handler, address string) routesAnswer {
	was := http.DefaultTransport
	http.DefaultTransport = provider{"sub-" + address, address}
	defer func() { http.DefaultTransport = was }()
	return call(h, "GET", "/api/sign-in/sso/callback?code=c&state=s", nil, "Cookie", "vs_oidc=sso:s:v")
}

// Single sign-on proves an address, and makes no account for it. An address
// already a member lands on its account.
func TestSSOMakesNoAccount(t *testing.T) {
	h, db, _ := appServer(t)
	if _, err := db.Exec(`INSERT OR REPLACE INTO settings (key,value) VALUES ('sign_in','{"password":{"enabled":false},"sso":{"enabled":true,"issuer":"https://sso.example","client_id":"client"}}')`); err != nil {
		t.Fatal(err)
	}
	before := accounts(t, db)
	if a := ssoSignIn(h, "stranger@example.com"); a.status != 403 || a.body["error"] != "Account disabled." || cookie(a) != "" {
		t.Fatalf("a stranger: %d %v", a.status, a.body)
	}
	if n := accounts(t, db); n != before {
		t.Fatalf("%d accounts, from %d", n, before)
	}
	join(t, db, "known@example.com")
	if a := ssoSignIn(h, "known@example.com"); a.status != 302 || cookie(a) == "" {
		t.Fatalf("a member: %d %v", a.status, a.body)
	}
	// The identity is kept as issuer|sub alone, once, and the next sign-in
	// lands by it.
	if a := ssoSignIn(h, "known@example.com"); a.status != 302 || cookie(a) == "" {
		t.Fatalf("a member again: %d %v", a.status, a.body)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM identities WHERE provider_uid='https://sso.example|sub-known@example.com'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d identities: %v", n, err)
	}
}

func TestFirstOwnerSignsIn(t *testing.T) {
	h, _, _ := appServer(t)
	if a := call(h, "POST", "/api/sessions", map[string]any{"email": "owner@example.com", "password": "a long enough password"}); a.status != 200 || cookie(a) == "" {
		t.Fatalf("%d %v", a.status, a.body)
	}
}

func TestOriginCheck(t *testing.T) {
	h, _, _ := appServer(t)
	in := map[string]any{"email": "owner@example.com", "password": password}
	if a := call(h, "POST", "/api/sessions", in, "Origin", "https://evil.example"); a.status != 403 {
		t.Fatalf("from another site: %d", a.status)
	}
	const ip = "10.0.4.184:8080"
	if a := call(h, "POST", "/api/sessions", in, "Host", ip, "Origin", "https://evil.example"); a.status != 403 {
		t.Fatalf("from another site, reached by address: %d", a.status)
	}
	if a := call(h, "POST", "/api/sessions", in, "Host", ip, "Origin", "https://"+ip); a.status != 200 {
		t.Fatalf("reached by address, from that address: %d %v", a.status, a.body)
	}
	if a := call(h, "POST", "/api/sessions", map[string]any{"step": "x", "code": "123456"}, "Origin", "https://evil.example"); a.status != 403 {
		t.Fatalf("a step from another site: %d", a.status)
	}
}

func TestOwnerEmailInCapitals(t *testing.T) {
	cfg, err := common.LoadConfig([]string{"-owner-email", "Kevin@Example.com"}, func(string) string { return "" })
	if err != nil || cfg.OwnerEmail != "kevin@example.com" {
		t.Fatalf("%q, %v", cfg.OwnerEmail, err)
	}
}

func TestPassword(t *testing.T) {
	h, db, _ := appServer(t)
	join(t, db, "p@example.com")
	hash, err := common.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE users SET password_hash=? WHERE email='p@example.com'", hash); err != nil {
		t.Fatal(err)
	}
	if a := call(h, "POST", "/api/sessions", map[string]any{"email": "p@example.com", "password": "not the one at all"}); a.status != 401 {
		t.Fatalf("the wrong password: %d %v", a.status, a.body)
	}
	a := call(h, "POST", "/api/sessions", map[string]any{"email": "p@example.com", "password": "a long enough password"})
	if a.status != 200 || cookie(a) == "" {
		t.Fatalf("the right password: %d %v", a.status, a.body)
	}
	// Changed, with the one before given again.
	if c := call(h, "PATCH", "/api/members/me", map[string]any{"password": "another long password"}, "Cookie", cookie(a)); c.status != 400 {
		t.Fatalf("no current password: %d %v", c.status, c.body)
	}
	if c := call(h, "PATCH", "/api/members/me", map[string]any{"password": "another long password", "current_password": "a long enough password"}, "Cookie", cookie(a)); c.status != 204 {
		t.Fatalf("changing it: %d %v", c.status, c.body)
	}
	if common.PasswordMatches(hash, "another password") || common.PasswordMatches("", "a long enough password") {
		t.Fatal("the wrong password matched")
	}
	if !common.PasswordMatches(hash, "a long enough password") {
		t.Fatal("the right password did not match")
	}
}
