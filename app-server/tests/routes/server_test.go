package routes_test

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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

// noMail refuses every message, as a mail server that is down does.
type noMail struct{}

func (noMail) Send(context.Context, string, string, string) error { return errors.New("no mail") }

func testDB(t *testing.T) *sql.DB {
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
	// Applied once: a second start applies nothing.
	if again, err := common.Migrate(ctx, db); err != nil || len(again) != 0 {
		t.Fatalf("a second start applied %v, %v", again, err)
	}
	return db
}

func testServer(t *testing.T) (*routes.Server, *sql.DB) {
	t.Helper()
	db := testDB(t)
	files, err := common.NewSite(fstest.MapFS{
		"index.html":   {Data: []byte("console")},
		"login.html":   {Data: []byte("login")},
		"connect.html": {Data: []byte("connect")},
		"app.js":       {Data: []byte("1")},

		"_headers": {Data: []byte("/*\n  Referrer-Policy: strict-origin-when-cross-origin\n  Content-Security-Policy: frame-ancestors 'none'\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := files.Mount("/api/daemon/downloads", fstest.MapFS{
		"join.sh":  {Data: []byte(`APP_SERVER="${VSMACHINE_APP_SERVER:-https://app.view-scale.com}"`)},
		"join.ps1": {Data: []byte(`$appServer = if ($env:VSMACHINE_APP_SERVER) { $env:VSMACHINE_APP_SERVER } else { 'https://app.view-scale.com' }`)},
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err := common.LoadConfig([]string{"-admin-email", "first@b.example"}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := routes.Bootstrap(t.Context(), db, cfg.AdminEmail, "a long enough password"); err != nil {
		t.Fatal(err)
	}
	return routes.NewServer(cfg, db, files, noMail{}, slog.New(slog.NewTextHandler(io.Discard, nil))), db
}

func do(s http.Handler, method, path string, body io.Reader, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, body)
	r.Host = host
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	if arrived := r.Header.Get("Host"); arrived != "" {
		r.Host = arrived
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestPages(t *testing.T) {
	s, _ := testServer(t)
	for _, c := range []struct {
		path, body, frame string
		status            int
	}{
		{"/web/", "login", "'none'", 200},
		{"/web/login", "login", "*", 200},
		{"/web/connect/mch_1", "connect", "*", 200},
		{"/web/guest/mch_1/inv_1/secret", "connect", "*", 200},
		{"/web/guest/secret", "", "", 404},
		{"//web//login", "login", "*", 200},
		// Every section of the console is its one document.
		{"/web/devices", "console", "'none'", 200},
		{"/web/devices/mch_1", "console", "'none'", 200},
		{"/web/devices/mch_1/other", "", "", 404},
		{"/web/devices/join-codes", "console", "'none'", 200},
		{"/web/team/connections/ses_1", "console", "'none'", 200},
		{"/web/audit/settings", "console", "'none'", 200},
		{"/web/connections", "", "", 404},
		{"/web/other/thing", "", "", 404},
		// Nothing of the web app's is outside /web.
		{"/login", "", "", 404},
		{"/devices", "", "", 404},
		{"/connect/mch_1", "", "", 404},
		{"/app.js", "", "", 404},
		{"/api/nothing", `{"error":"Endpoint not found."}`, "", 404},
		{"/api/members?user_id=me", `{"error":"Authentication required."}`, "", 401},
		{"/api/guests/inv_1", `{"error":"Authentication required."}`, "", 401},
		{"/.well-known/security.txt", `{"error":"Endpoint not found."}`, "'none'", 404},
		{"/web/app.js", "1", "'none'", 200},
	} {
		w := do(s, "GET", c.path, nil)
		frame := strings.TrimPrefix(w.Header().Get("Content-Security-Policy"), "frame-ancestors ")
		if w.Code != c.status || w.Body.String() != c.body || (c.frame != "" && frame != c.frame) {
			t.Errorf("GET %s: %d %q frame %q, want %d %q frame %q", c.path, w.Code, w.Body.String(), frame, c.status, c.body, c.frame)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("GET %s: no nosniff", c.path)
		}
	}
	if w := do(s, "GET", "/", nil); w.Code != 307 || w.Header().Get("Location") != "/web/" {
		t.Errorf("the bare address: %d to %q", w.Code, w.Header().Get("Location"))
	}
	if w := do(s, "get", "/web/devices", nil); w.Code != 200 {
		t.Errorf("a method in lower case: %d", w.Code)
	}
	if w := do(s, "GET", "/api/mcp", nil); w.Code != 405 {
		t.Errorf("the agent endpoint: %q", w.Body.String())
	}
	if w := do(s, "GET", "/api/members?user_id=me", nil); w.Header().Get("Content-Security-Policy") != "frame-ancestors 'none'" {
		t.Errorf("a JSON answer may be framed: %q", w.Header().Get("Content-Security-Policy"))
	}
	if w := do(s, "POST", "/web/devices", nil); w.Code != 405 || w.Body.String() != `{"error":"Method not allowed."}` {
		t.Errorf("POST a page: %d %q", w.Code, w.Body.String())
	}
	if w := do(s, "POST", "/.well-known/oauth-authorization-server", nil); w.Code != 405 {
		t.Errorf("POST .well-known: %d", w.Code)
	}
	// An agent's client reads discovery only at the root addresses RFC 8414
	// and 9728 build for /api/mcp; nothing answers it under /api/mcp.
	for _, c := range []struct {
		path, want string
		status     int
	}{
		{"/.well-known/oauth-authorization-server/api/mcp", `"issuer":"https://app.example/api/mcp"`, 200},
		{"/.well-known/openid-configuration/api/mcp", `"token_endpoint":"https://app.example/api/mcp/oauth/token"`, 200},
		{"/.well-known/openid-configuration/api/mcp", `"jwks_uri":"https://app.example/api/mcp/oauth/jwks"`, 200},
		{"/api/mcp/oauth/jwks", `{"keys":[]}`, 200},
		{"/.well-known/oauth-protected-resource/api/mcp", `"authorization_servers":["https://app.example/api/mcp"]`, 200},
		{"/.well-known/oauth-protected-resource/api/mcp", `"resource":"https://app.example/api/mcp"`, 200},
		{"/.well-known/oauth-protected-resource/mcp", "", 404},
		{"/api/mcp/.well-known/oauth-protected-resource", "", 404},
		{"/api/mcp/.well-known/openid-configuration", "", 404},
		{"/.well-known/oauth-authorization-server", "", 404},
		{"/api/mcp/oauth/nothing", "", 404},
		{"/mcp/oauth/register", "", 404},
	} {
		w := do(s, "GET", c.path, nil)
		if w.Code != c.status || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: %d %s", c.path, w.Code, w.Body)
		}
	}
}

func TestAnotherSite(t *testing.T) {
	s, _ := testServer(t)
	refused := `{"error":"Cross-origin request rejected."}`
	for _, c := range []struct {
		method, path, origin, cookie string
		refused                      bool
	}{
		{"POST", "/api/join-codes", "https://evil.example", "vs_session=t", true},
		{"DELETE", "//api/sessions/current", "https://evil.example", "a=b; vs_session=t", true},
		{"GET", "/api/members?user_id=me", "https://evil.example", "vs_guest=t", true},
		{"POST", "/api/mcp", "https://evil.example", "vs_session=t", true},
		{"POST", "/%61pi/join-codes", "https://evil.example", "vs_session=t", true},
		{"POST", "/%61%70%69/me", "https://evil.example", "vs_session=t", true},
		{"POST", "/api/%6Dcp", "https://evil.example", "vs_session=t", true},
		{"POST", "/api/members/me", origin, "vs_session=t", false},
		{"POST", "/api/members/me", "https://evil.example", "", false},
		{"POST", "/api/members/me", "https://evil.example", "my_vs_session=t", false},
		{"GET", "/web/devices", "https://evil.example", "vs_session=t", false},
	} {
		w := do(s, c.method, c.path, strings.NewReader("{}"), "Origin", c.origin, "Cookie", c.cookie)
		if got := w.Code == 403 && w.Body.String() == refused; got != c.refused {
			t.Errorf("%s %s from %s with %q: %d %q", c.method, c.path, c.origin, c.cookie, w.Code, w.Body.String())
		}
	}

	// Same-origin is the address the request reached.
	for _, c := range []struct {
		arrived, origin string
		refused         bool
	}{
		{"10.0.4.184:8080", "https://10.0.4.184:8080", false},
		{"10.0.4.184:8080", origin, true},
		{"10.0.4.184:8080", "https://evil.example", true},
		{"10.0.4.184:8080", "https://10.0.4.184:9090", true},
		{"10.0.4.184:8080", "http://10.0.4.184:8080", true},
		{"app.example:443", origin, false},
	} {
		w := do(s, "POST", "/api/members/me", strings.NewReader("{}"), "Host", c.arrived, "Origin", c.origin, "Cookie", "vs_session=t")
		if got := w.Code == 403 && w.Body.String() == refused; got != c.refused {
			t.Errorf("reached at %s from %s: %d %q", c.arrived, c.origin, w.Code, w.Body.String())
		}
	}
}

// The address a script names is the one it was fetched from, and only a Host
// that could be an address gets into it: both scripts go straight to a shell.
func TestJoinScriptAddress(t *testing.T) {
	s, _ := testServer(t)
	for _, c := range []struct{ arrived, want string }{
		{"10.0.4.184:8080", "https://10.0.4.184:8080"},
		{"[2001:db8::1]:8080", "https://[2001:db8::1]:8080"},
		{"app.example:8443", "https://app.example:8443"},
	} {
		sh := do(s, "GET", "/api/daemon/downloads/join.sh", nil, "Host", c.arrived)
		if want := `${VSMACHINE_APP_SERVER:-` + c.want + `}`; sh.Code != 200 || !strings.Contains(sh.Body.String(), want) {
			t.Errorf("join.sh at %s: %d %s", c.arrived, sh.Code, sh.Body)
		}
		ps := do(s, "GET", "/api/daemon/downloads/join.ps1", nil, "Host", c.arrived)
		if want := `else { '` + c.want + `' }`; ps.Code != 200 || !strings.Contains(ps.Body.String(), want) {
			t.Errorf("join.ps1 at %s: %d %s", c.arrived, ps.Code, ps.Body)
		}
	}
	for _, arrived := range []string{"'$(x)", "a.example:x@evil.example"} {
		if w := do(s, "GET", "/api/daemon/downloads/join.sh", nil, "Host", arrived); w.Code != 400 {
			t.Errorf("join.sh at %s: %d %s", arrived, w.Code, w.Body)
		}
	}
}

func TestBodyCap(t *testing.T) {
	s, _ := testServer(t)
	big := strings.Repeat("x", routes.BodyMax+1)
	if w := do(s, "POST", "/api/members/me", strings.NewReader(big)); w.Code != 413 || w.Body.String() != `{"error":"Request body exceeds the size limit."}` {
		t.Errorf("a body past the cap: %d %q", w.Code, w.Body.String())
	}
	// No declared length: stopped as it passes.
	r := httptest.NewRequest("POST", "/api/members/me", io.MultiReader(strings.NewReader(big)))
	r.ContentLength = -1
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 413 {
		t.Errorf("an undeclared body past the cap: %d", w.Code)
	}
	if w := do(s, "POST", "/api/nothing", strings.NewReader(strings.Repeat("x", routes.BodyMax))); w.Code != 404 {
		t.Errorf("a body at the cap: %d", w.Code)
	}
}

// seed is a member and a live Session, answering the Session's token.
func seed(t *testing.T, db *sql.DB, via string) string {
	t.Helper()
	now := time.Now().Unix()
	token := "tok-" + via
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT OR IGNORE INTO users (id,email,first_name,created_at,role) VALUES ('usr_1','a@b.example','A',?,'operator')", []any{now}},
		{"INSERT INTO sessions (id,user_id,kind,via,token_hash,created_at,expires_at) VALUES (?,'usr_1','person',?,?,?,?)",
			[]any{"ses_" + via, via, common.SessionHash(token), now, now + 3600}},
	} {
		if _, err := db.Exec(q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	return token
}

func TestSignedIn(t *testing.T) {
	s, db := testServer(t)
	token := seed(t, db, "password")
	if w := do(s, "GET", "/web/", nil, "Cookie", "vs_session="+token); w.Body.String() != "console" {
		t.Errorf("signed in, /web/ answered %q", w.Body.String())
	}
	if w := do(s, "GET", "/web/", nil, "Cookie", "vs_session=wrong"); w.Body.String() != "login" {
		t.Errorf("a wrong token, /web/ answered %q", w.Body.String())
	}
	if _, err := db.Exec("UPDATE sessions SET revoked_at=1"); err != nil {
		t.Fatal(err)
	}
	if w := do(s, "GET", "/web/", nil, "Cookie", "vs_session="+token); w.Body.String() != "login" {
		t.Errorf("an ended Session, /web/ answered %q", w.Body.String())
	}
}

func TestTrail(t *testing.T) {
	_, db := testServer(t)
	seed(t, db, "password")
	c := &common.Call{Method: "POST", Path: "/api/join-codes", Parts: routes.PartsOf("/api/join-codes"),
		IP: "192.0.2.1", Body: `{"code":"123456","label":"x"}`, Trailed: true, SessionID: "ses_password", ActorType: "user"}
	if err := common.RecordTrail(context.Background(), db, c, 201); err != nil {
		t.Fatal(err)
	}
	read := &common.Call{Method: "GET", Trailed: true, IP: "192.0.2.1"}
	if err := common.RecordTrail(context.Background(), db, read, 200); err != nil {
		t.Fatal(err)
	}
	// A call nobody was proved on leaves no row.
	anon := &common.Call{Method: "POST", Path: "/api/sessions", IP: "192.0.2.1"}
	if err := common.RecordTrail(context.Background(), db, anon, 200); err != nil {
		t.Fatal(err)
	}
	var n int
	var device sql.NullString
	var payload, actor string
	if err := db.QueryRow("SELECT COUNT(*),MAX(device_id),MAX(payload),MAX(actor_type) FROM audit").Scan(&n, &device, &payload, &actor); err != nil {
		t.Fatal(err)
	}
	if n != 1 || device.Valid || payload != `{"code":"withheld","label":"x"}` || actor != "user" {
		t.Fatalf("%d rows, device %v, payload %q, actor %q", n, device, payload, actor)
	}
}

func TestErrorDropsRouteHeaders(t *testing.T) {
	s, _ := testServer(t)
	s.Handle("POST /test/fails", func(w http.ResponseWriter, _ *http.Request) error {
		w.Header().Set("Set-Cookie", "vs_session=t")
		return common.Fail(400, "No.")
	})
	w := do(s, "POST", "/test/fails", nil)
	if w.Code != 400 || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("%d, Set-Cookie %q", w.Code, w.Header().Get("Set-Cookie"))
	}
}

func TestHijackIsAnUpgrade(t *testing.T) {
	a := &routes.ServerAnswer{ResponseWriter: hijacker{httptest.NewRecorder()}}
	if _, _, err := a.Hijack(); err != nil {
		t.Fatal(err)
	}
	if a.Status() != http.StatusSwitchingProtocols {
		t.Fatalf("recorded %d", a.Status())
	}
}

type hijacker struct{ *httptest.ResponseRecorder }

func (hijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) { return nil, nil, nil }
