package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The fast tier is the app server, its API and MCP over HTTP, with no lab VM
// and no ssh. It checks what a deploy can break -- the pages served, their
// headers, every route's door, the database answering, the manifest,
// OAuth and the agent endpoint, a daemon's channel -- and leaves the rules
// behind each route to app-server/tests.

func fastTier(t *table, acc *account, scr *scratch) {
	together(
		func() { pageChecks(t) },
		func() { downloadChecks(t, scr) },
		func() { doorChecks(t, acc) },
		func() { apiChecks(t, acc) },
		func() { mcpChecks(t, acc) },
	)
	daemonChecks(t, acc)
	scratchChecks(t, acc, scr)
}

// get is a GET with no credential, read whole.
func get(path string, headers ...string) (answer, error) {
	return nobody.do("GET", path, nil, headers...)
}

// ---- pages ----

func pageChecks(t *table) {
	const group = "Pages"
	t.check(group, "signed out, the bare address is the sign-in page", func() error {
		a, err := get("/")
		if err != nil {
			return err
		}
		if a.status != 200 || !bytes.Contains(a.raw, []byte(`id="usecode"`)) {
			return fmt.Errorf("/ answered %d without the sign-in form", a.status)
		}
		return nil
	})

	t.check(group, "each page answers with its own script and the security headers", func() error {
		for page, script := range map[string]string{
			"/login": `src="/js/common.js"`, "/join": "", "/devices": `src="/js/devices.js"`,
			"/team/connections": `src="/js/connections.js"`, "/connect/mch_smokenone00": `src="/js/connect.js"`,
			"/js/app.js": "", "/css/common.css": "", "/licenses.txt": "",
		} {
			a, err := get(page)
			if err != nil {
				return err
			}
			if a.status != 200 || !bytes.Contains(a.raw, []byte(script)) {
				return fmt.Errorf("%s answered %d, wanted 200 with %s", page, a.status, script)
			}
			h := a.header
			if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") == "" || !strings.HasPrefix(h.Get("Content-Security-Policy"), "frame-ancestors ") {
				return fmt.Errorf("%s: nosniff %q, Referrer-Policy %q, CSP %q", page, h.Get("X-Content-Type-Options"), h.Get("Referrer-Policy"), h.Get("Content-Security-Policy"))
			}
		}
		return nil
	})

	t.check(group, "the API answers JSON with nosniff and hands another site no CORS", func() error {
		evil := "https://evil.example"
		for _, p := range []string{"/api/members?user_id=me", "/api/devices", "/api/sign-in", "/api/mcp/oauth/register"} {
			a, err := get(p, "Origin", evil)
			if err != nil {
				return err
			}
			if !strings.HasPrefix(a.header.Get("Content-Type"), "application/json") || a.header.Get("X-Content-Type-Options") != "nosniff" {
				return fmt.Errorf("%s answered %q, nosniff %q", p, a.header.Get("Content-Type"), a.header.Get("X-Content-Type-Options"))
			}
			if a.header.Get("Access-Control-Allow-Origin") != "" || a.header.Get("Access-Control-Allow-Credentials") != "" {
				return fmt.Errorf("%s hands %s CORS", p, evil)
			}
			pre, err := nobody.do("OPTIONS", p, nil, "Origin", evil, "Access-Control-Request-Method", "POST")
			if err != nil {
				return err
			}
			if pre.header.Get("Access-Control-Allow-Origin") != "" {
				return fmt.Errorf("a preflight to %s from %s is allowed", p, evil)
			}
		}
		return nil
	})

	t.check(group, "a marker in a path or query is not echoed into a page or a header", func() error {
		marker := "smk" + lower(6) + `<i x="'>`
		escaped, q := url.PathEscape(marker), url.QueryEscape(marker)
		for _, p := range []string{
			"/login?next=" + q + "&email=" + q, "/connect/" + escaped, "/guests/mch_smokenone00/inv_smokenone00/" + escaped,
			"/join?code=" + q, "/join.sh?code=" + q, "/join.ps1?code=" + q,
			"/" + escaped, "/api/" + escaped, "/api/guests/" + escaped, "/api/devices?sort=" + q,
			"/api/mcp/oauth/authorize?client_id=" + q + "&redirect_uri=" + q + "&state=" + q,
			"/api/sign-in/" + escaped, "/.well-known/" + escaped + "/api/mcp",
		} {
			a, err := get(p)
			if err != nil {
				return err
			}
			for name, values := range a.header {
				for _, v := range values {
					if strings.Contains(v, "<i x=") {
						return fmt.Errorf("GET %s puts the marker in its %s header", p, name)
					}
				}
			}
			if bytes.Contains(a.raw, []byte(marker)) && !strings.HasPrefix(a.header.Get("Content-Type"), "application/json") {
				return fmt.Errorf("GET %s echoes the marker raw in %q", p, a.header.Get("Content-Type"))
			}
		}
		return nil
	})
}

// ---- discovery and downloads ----

func downloadChecks(t *table, scr *scratch) {
	const group = "Downloads"
	t.check(group, "the manifest names a version and a hash for each build", func() error {
		body, err := get("/api/daemon/downloads/manifest.json")
		if err != nil {
			return err
		}
		if scr != nil && body.status == 404 {
			return skip("a scratch app server has no daemon builds: the image build makes them")
		}
		if body.status != 200 {
			return fmt.Errorf("manifest.json %d", body.status)
		}
		for _, gone := range []string{"manifest.sig", "server_public_key.pub"} {
			if old, err := get("/api/daemon/downloads/" + gone); err != nil || old.status != 404 {
				return fmt.Errorf("%s still served", gone)
			}
		}
		var m struct {
			Version string                       `json:"version"`
			Builds  map[string]map[string]string `json:"builds"`
		}
		json.Unmarshal(body.raw, &m)
		if m.Version == "" {
			return errors.New("the manifest names no version")
		}
		if len(m.Builds) == 0 {
			return skip(m.Version + " names no builds: none were made for this app server")
		}
		for platform, build := range m.Builds {
			if len(build["sha256"]) != 64 {
				return fmt.Errorf("%s has no sha256", platform)
			}
		}
		return note(fmt.Sprintf("%s, %d builds", m.Version, len(m.Builds)))
	})

	t.check(group, "the join check says a code nobody has is not live, and the join scripts are served", func() error {
		a, err := get("/api/daemon/join-codes?code=000-000")
		if err != nil {
			return err
		}
		if a.status != 200 || a.body["live"] != false {
			return fmt.Errorf("the join check of 000-000 answered %d: %.100s", a.status, a.raw)
		}
		for _, p := range []string{"/join.sh?code=000-000", "/join.ps1?code=000-000"} {
			if a, err := get(p); err != nil || a.status != 200 {
				return fmt.Errorf("%s answered %d %v", p, a.status, err)
			}
		}
		return nil
	})

	t.check(group, "the agent endpoint, signed out, says where its sign-in starts", func() error {
		a, err := nobody.do("POST", "/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
		if err != nil {
			return err
		}
		meta := server + "/.well-known/oauth-protected-resource/api/mcp"
		if a.status != 401 || !strings.Contains(a.header.Get("WWW-Authenticate"), `resource_metadata="`+meta+`"`) {
			return fmt.Errorf("answered %d, WWW-Authenticate %q", a.status, a.header.Get("WWW-Authenticate"))
		}
		doc, err := get("/.well-known/oauth-protected-resource/api/mcp")
		if err != nil {
			return err
		}
		servers, _ := doc.body["authorization_servers"].([]any)
		if doc.body["resource"] != server+"/api/mcp" || len(servers) != 1 || servers[0] != server+"/api/mcp" {
			return fmt.Errorf("the resource document reads %.200s", doc.raw)
		}
		auth, err := get("/.well-known/oauth-authorization-server/api/mcp")
		if err != nil {
			return err
		}
		if auth.status != 200 || auth.body["token_endpoint"] != server+"/api/mcp/oauth/token" {
			return fmt.Errorf("the authorization server document answered %d: %.200s", auth.status, auth.raw)
		}
		return nil
	})
}

// ---- every route's door ----

func upgradeHeaders() []string {
	return []string{"Connection", "Upgrade", "Upgrade", "websocket", "Sec-WebSocket-Version", "13",
		"Sec-WebSocket-Key", base64.StdEncoding.EncodeToString([]byte("smoke-websocket!"))}
}

// knock is one request to a route, its variables made up, as this caller.
func knock(c caller, r route, body any, extra ...string) (answer, error) {
	path := fill(r.path, nil)
	headers := extra
	if r.upgrade() {
		path += "?viewerKey=" + base64.RawURLEncoding.EncodeToString(make([]byte, 32))
		headers = append(upgradeHeaders(), extra...)
	}
	if body == nil && r.method != "GET" && r.method != "DELETE" {
		body = map[string]any{}
	}
	return c.do(r.method, path, body, headers...)
}

func doorChecks(t *table, acc *account) {
	const group = "Doors"
	t.check(group, "every signed-in route refuses no, malformed and unknown credentials (401)", func() error {
		dead := []caller{
			nobody,
			{who: "cookie not-a-session", cookie: "vs_session=not-a-session"},
			{who: "cookie %zz", cookie: "vs_session=%zz"},
			{who: "bearer not-a-token", bearer: "not-a-token"},
		}
		return sweep(dead, func(c caller, r route) string {
			a, err := knock(c, r, nil)
			if err != nil || a.status != 401 || a.said() == "" {
				return fmt.Sprintf("%s %s with %s: %d %q %v", r.method, r.path, c.who, a.status, a.said(), err)
			}
			return ""
		})
	})

	needs := func(name string, test func() error) {
		t.check(group, name, func() error {
			if acc == nil {
				return skip("not signed in")
			}
			return test()
		})
	}

	needs("a cookie sent from another site is refused (403), the doubled slash too", func() error {
		for _, c := range []struct {
			method, path string
			upgrade      bool
		}{
			{"POST", "/api/join-codes", false}, {"PATCH", "/api/groups/grp_smokenone00", false},
			{"DELETE", "/api/sessions/current", false}, {"GET", "/api/members?user_id=me", false},
			{"POST", "//api/join-codes", false}, {"DELETE", "//api/sessions/current", false},
			{"GET", "/api/devices/mch_smokenone00/connect?viewerKey=" + base64.RawURLEncoding.EncodeToString(make([]byte, 32)), true},
		} {
			headers := []string{"Origin", "https://evil.example"}
			if c.upgrade {
				headers = append(headers, upgradeHeaders()...)
			}
			// A socket's upgrade carries no body, as a browser's never does:
			// Cloudflare answers 502 to a GET upgrade with a body on a
			// connection that closes after it.
			var body any = map[string]any{"label": "smoke"}
			if c.upgrade {
				body = nil
			}
			a, err := acc.person.do(c.method, c.path, body, headers...)
			if err != nil {
				return err
			}
			if a.status != 403 || a.said() != "Cross-origin request rejected." {
				return fmt.Errorf("%s %s from another site: %d %q", c.method, c.path, a.status, a.said())
			}
		}
		return nil
	})

	needs("an API key reaches the API, is refused at the agent endpoint, and is dead once revoked", func() error {
		key, id, err := acc.apiKey("smoke-key-" + lower(6))
		if err != nil {
			return err
		}
		if _, err := key.want(200, "GET", "/api/devices?limit=1", nil); err != nil {
			return err
		}
		if err := key.refused(401, "Authentication required.", "POST", "/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); err != nil {
			return err
		}
		if _, err := acc.person.want(204, "DELETE", "/api/sessions/"+id, nil); err != nil {
			return err
		}
		if _, err := acc.person.want(204, "DELETE", "/api/sessions/"+id, nil); err != nil {
			return fmt.Errorf("revoking twice: %v", err)
		}
		a, err := key.do("GET", "/api/devices?limit=1", nil)
		if err != nil {
			return err
		}
		if a.status != 401 {
			return fmt.Errorf("a revoked key answered %d", a.status)
		}
		return nil
	})

	needs("an agent's token reaches the agent endpoint and no other route", func() error {
		agent, err := acc.agentOf()
		if err != nil {
			return err
		}
		for _, p := range []string{"/api/devices?limit=1", "/api/me", "/api/members?user_id=me"} {
			if err := agent.refused(401, "Authentication required.", "GET", p, nil); err != nil {
				return err
			}
		}
		if err := acc.person.refused(401, "Authentication required.", "POST", "/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); err != nil {
			return fmt.Errorf("a browser cookie at the agent endpoint: %v", err)
		}
		a, err := agent.rpc("tools/list", nil)
		if err != nil || a.status != 200 {
			return fmt.Errorf("the agent's token at its own door: %d %v", a.status, err)
		}
		return nil
	})

	needs("hostile input on every route answers 4xx with an error, never a 5xx or a trace", func() error {
		bodies := []any{"{", "[]", map[string]any{"name": strings.Repeat("x", 70000), "value": map[string]any{"x": []any{nil}}}}
		return sweep([]caller{acc.person}, func(c caller, r route) string {
			if hostileSkips(r) {
				return ""
			}
			var asks []any
			if r.method == "GET" || r.method == "DELETE" {
				asks = []any{nil}
			} else {
				asks = bodies
			}
			for _, body := range asks {
				extra := []string{}
				rr := r
				if r.method == "GET" && len(r.query) > 0 {
					q := url.Values{}
					for _, k := range r.query {
						q.Set(k, `'"<>%00`+strings.Repeat("9", 30))
					}
					rr.path += map[bool]string{true: "&", false: "?"}[strings.Contains(rr.path, "?")] + q.Encode()
				}
				a, err := knock(c, rr, body, extra...)
				if why := judged(a, err); why != "" {
					return fmt.Sprintf("%s %s: %s", r.method, r.path, why)
				}
			}
			return ""
		})
	})
}

// sweep asks every route that needs a credential as each caller, 16 at a time,
// and fails with the first few wrong answers.
func sweep(callers []caller, ask func(caller, route) string) error {
	type pair struct {
		c caller
		r route
	}
	var pairs []pair
	for _, r := range routeList {
		if r.needsCredential() {
			for _, c := range callers {
				pairs = append(pairs, pair{c, r})
			}
		}
	}
	var mu sync.Mutex
	var wrong []string
	parallel(16, len(pairs), func(i int) {
		if why := ask(pairs[i].c, pairs[i].r); why != "" {
			mu.Lock()
			wrong = append(wrong, why)
			mu.Unlock()
		}
	})
	if len(wrong) > 0 {
		slices.Sort(wrong)
		return fmt.Errorf("%d of %d: %s", len(wrong), len(pairs), strings.Join(wrong[:min(5, len(wrong))], "; "))
	}
	return nil
}

// hostileSkips are routes a hostile sweep leaves alone: each signs the run out,
// takes its own TOTP away, counts against a limit every caller at this
// address shares, or sends mail.
func hostileSkips(r route) bool {
	switch {
	case r.method == "DELETE" && (r.path == "/api/sessions/current" || r.path == "/api/members/me/sessions" || r.path == "/api/members/me/totp"):
		return true
	case r.method == "POST" && (r.path == "/api/sessions" || r.path == "/api/members/me/totp" || strings.HasSuffix(r.path, "/join-codes") || r.path == "/api/settings/mail/test"):
		return true
	case strings.HasPrefix(r.path, "/api/daemon"), strings.HasPrefix(r.path, "/api/mcp/oauth/register"):
		return true
	}
	return false
}

// judged is why an answer to a hostile request is wrong, or "".
func judged(a answer, err error) string {
	if err != nil {
		return err.Error()
	}
	for _, trace := range []string{"goroutine ", "panic: ", ".go:"} {
		if bytes.Contains(a.raw, []byte(trace)) {
			return fmt.Sprintf("%d with a trace: %.120s", a.status, a.raw)
		}
	}
	switch {
	case a.status >= 500:
		return fmt.Sprintf("%d %.120s", a.status, a.raw)
	case a.status >= 400 && a.said() == "":
		return fmt.Sprintf("%d with no error: %.120s", a.status, a.raw)
	}
	return ""
}

// ---- the API, signed in ----

func apiChecks(t *table, acc *account) {
	const group = "API"
	needs := func(name string, test func() error) {
		t.check(group, name, func() error {
			if acc == nil {
				return skip("not signed in")
			}
			return test()
		})
	}

	needs("/api/me answers the signed-in member and the release", func() error {
		me, err := acc.person.want(200, "GET", "/api/me", nil)
		if err != nil {
			return err
		}
		if me["email"] != acc.email || me["role"] == nil || me["version"] == nil {
			return fmt.Errorf("/api/me reads %v", me)
		}
		return note(fmt.Sprintf("%s, %v, release %v", acc.email, me["role"], me["version"]))
	})

	needs("every list answers from the database", func() error {
		for path, key := range map[string]string{
			"/api/devices?limit=5": "devices", "/api/members?limit=5": "members", "/api/segments?limit=5": "segments",
			"/api/groups?limit=5": "groups", "/api/policies?limit=5": "policies", "/api/join-codes?limit=5": "codes",
			"/api/sessions?user_id=me&limit=5": "sessions", "/api/audit?limit=5": "audit",
		} {
			if _, err := acc.person.list(path, key); err != nil {
				return err
			}
		}
		_, err := acc.person.want(200, "GET", "/api/settings", nil)
		return err
	})

	needs("a Group is made, renamed and deleted", func() error {
		name := "smoke-group-" + lower(6)
		made, err := acc.person.want(201, "POST", "/api/groups", map[string]any{"name": name, "description": ""})
		if err != nil {
			return err
		}
		id := fmt.Sprint(made["id"])
		defer acc.person.do("DELETE", "/api/groups/"+id, nil)
		if _, err := acc.person.want(204, "PATCH", "/api/groups/"+id, map[string]any{"name": name + "-renamed"}); err != nil {
			return err
		}
		rows, err := acc.person.list("/api/groups?q="+url.QueryEscape(name), "groups")
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0]["name"] != name+"-renamed" {
			return fmt.Errorf("the Group reads %v", rows)
		}
		if _, err := acc.person.want(204, "DELETE", "/api/groups/"+id, nil); err != nil {
			return err
		}
		return acc.person.refused(404, "Group not found.", "PATCH", "/api/groups/"+id, map[string]any{"name": name})
	})

	needs("a join code is made, the join check says it is live, and not once deleted", func() error {
		segments, err := acc.person.list("/api/segments?limit=1", "segments")
		if err != nil {
			return err
		}
		policies, err := acc.person.list("/api/policies?limit=1", "policies")
		if err != nil {
			return err
		}
		if len(segments) == 0 || len(policies) == 0 {
			return skip("no Segment or Policy to name")
		}
		made, err := acc.person.want(201, "POST", "/api/join-codes", map[string]any{"kind": "temporary", "label": "smoke",
			"segment_id": segments[0]["id"], "policy_id": policies[0]["id"]})
		if err != nil {
			return err
		}
		code := joinCodeOf(made["code"])
		defer acc.person.do("DELETE", "/api/join-codes/"+code, nil)
		if a, err := get("/api/daemon/join-codes?code=" + code); err != nil || a.body["live"] != true {
			return fmt.Errorf("the join check of a live code answered %d %.100s %v", a.status, a.raw, err)
		}
		if a, err := get("/join.sh?code=" + code); err != nil || a.status != 200 || !bytes.Contains(a.raw, []byte(code)) {
			return fmt.Errorf("join.sh for a live code answered %d %v", a.status, err)
		}
		if _, err := acc.person.want(204, "DELETE", "/api/join-codes/"+code, nil); err != nil {
			return err
		}
		if a, err := get("/api/daemon/join-codes?code=" + code); err != nil || a.body["live"] != false {
			return fmt.Errorf("the join check of a deleted code answered %d %.100s %v", a.status, a.raw, err)
		}
		return nil
	})

	needs("an unknown body field is refused (400), not ignored", func() error {
		segments, err := acc.person.list("/api/segments?limit=1", "segments")
		if err != nil {
			return err
		}
		policies, err := acc.person.list("/api/policies?limit=1", "policies")
		if err != nil {
			return err
		}
		if len(segments) == 0 || len(policies) == 0 {
			return skip("no Segment or Policy to name")
		}
		// permanent is not a field: kind is. Ignoring it once made a
		// temporary code.
		if err := acc.person.refused(400, "Unknown field: permanent.", "POST", "/api/join-codes", map[string]any{"permanent": true,
			"segment_id": segments[0]["id"], "policy_id": policies[0]["id"]}); err != nil {
			return err
		}
		return acc.person.refused(400, "Unknown field: nmae.", "PATCH", fmt.Sprintf("/api/policies/%v", policies[0]["id"]), map[string]any{"nmae": "smoke"})
	})

	needs("a list with too many filters is refused (400), not a 500", func() error {
		// A thousand conditions once passed the database's limit and
		// answered 500.
		alternatives := make([]string, 101)
		for i := range alternatives {
			alternatives[i] = fmt.Sprintf("name=smoke-%d", i)
		}
		return acc.person.refused(400, "Request query exceeds 100 filters.", "GET", "/api/segments?any="+strings.Join(alternatives, ","), nil)
	})

	needs("a password change ends the member's API keys and agent tokens, and a key makes no key", func() error {
		if acc.role != "owner" && acc.role != "admin" {
			return skip("adding a member needs an Admin")
		}
		email, password := "smoke-"+lower(10)+"@example.com", secret()
		made, err := acc.person.want(201, "POST", "/api/members", map[string]any{"email": email, "role": "operator", "password": password})
		if err != nil {
			return err
		}
		id, _ := made["user_id"].(string)
		acc.later(func() { acc.person.do("DELETE", "/api/members/"+id, nil) })
		m, err := signIn(email, password)
		if err != nil {
			return err
		}
		key, _, err := m.apiKey("smoke password change")
		if err != nil {
			return err
		}
		// A stolen key that could make keys would outlast its own revoking.
		if err := key.refused(409, "API keys requires a browser Session.", "POST", "/api/sessions", map[string]any{"kind": "api_key", "name": "smoke"}); err != nil {
			return err
		}
		agent, err := m.oauth()
		if err != nil {
			return err
		}
		if _, err := key.want(200, "GET", "/api/me", nil); err != nil {
			return err
		}
		if _, err := agent.tool("devices_list", nil); err != nil {
			return err
		}
		if _, err := m.person.want(204, "PATCH", "/api/members/me", map[string]any{"password": secret(), "current_password": password}); err != nil {
			return err
		}
		if a, err := key.do("GET", "/api/me", nil); err != nil || a.status != 401 {
			return fmt.Errorf("after the password change the API key answered %d %v", a.status, err)
		}
		if a, err := agent.rpc("tools/list", nil); err != nil || a.status != 401 {
			return fmt.Errorf("after the password change the agent token answered %d %v", a.status, err)
		}
		// The browser that changed it stays signed in.
		_, err = m.person.want(200, "GET", "/api/me", nil)
		return err
	})

	needs("a made-up id and another record's id answer the same 404", func() error {
		policies, err := acc.person.list("/api/policies?limit=1", "policies")
		if err != nil {
			return err
		}
		segments, err := acc.person.list("/api/segments?limit=1", "segments")
		if err != nil {
			return err
		}
		if len(policies) == 0 || len(segments) == 0 {
			return skip("no Policy or Segment to borrow an id from")
		}
		policy, segment := fmt.Sprint(policies[0]["id"]), fmt.Sprint(segments[0]["id"])
		for _, p := range [][3]string{
			{"PATCH", "/api/devices/mch_smokenone00", "/api/devices/" + policy},
			{"PATCH", "/api/groups/grp_smokenone00", "/api/groups/" + segment},
			{"DELETE", "/api/policies/pol_smokenone00", "/api/policies/" + segment},
			{"DELETE", "/api/sessions/ses_smokenone00", "/api/sessions/" + segment},
		} {
			a, err := acc.person.do(p[0], p[1], map[string]any{"name": "smoke"})
			if err != nil {
				return err
			}
			b, err := acc.person.do(p[0], p[2], map[string]any{"name": "smoke"})
			if err != nil {
				return err
			}
			if a.status != 404 || b.status != 404 || !bytes.Equal(a.raw, b.raw) {
				return fmt.Errorf("%s %s answered %d %s; another record's id %d %s", p[0], p[1], a.status, a.raw, b.status, b.raw)
			}
		}
		return nil
	})
}

// ---- MCP ----

var toolName = regexp.MustCompile(`^[a-z]+(_[a-z]+)*_(list|create|update|delete|read|view|use|type|run)$|^connect$`)

func mcpChecks(t *table, acc *account) {
	const group = "MCP"
	needs := func(name string, test func(agent caller) error) {
		t.check(group, name, func() error {
			if acc == nil {
				return skip("not signed in")
			}
			agent, err := acc.agentOf()
			if err != nil {
				return fmt.Errorf("OAuth: %v", err)
			}
			return test(agent)
		})
	}

	needs("an agent signs in by OAuth: register, consent, token", func(caller) error { return nil })

	needs("tools/list names every tool <resource>_<verb>, each described", func(agent caller) error {
		a, err := agent.rpc("tools/list", nil)
		if err != nil {
			return err
		}
		var out struct {
			Result struct {
				Tools []struct {
					Name        string `json:"name"`
					Description string `json:"description"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal(a.raw, &out); err != nil || len(out.Result.Tools) == 0 {
			return fmt.Errorf("tools/list answered %d: %.200s", a.status, a.raw)
		}
		var odd []string
		for _, tool := range out.Result.Tools {
			if !toolName.MatchString(tool.Name) || tool.Description == "" {
				odd = append(odd, tool.Name)
			}
		}
		if len(odd) > 0 {
			return fmt.Errorf("named or described oddly: %s", strings.Join(odd, ", "))
		}
		return note(fmt.Sprintf("%d tools", len(out.Result.Tools)))
	})

	needs("devices_list answers what GET /api/devices answers", func(agent caller) error {
		got, err := agent.tool("devices_list", map[string]any{"limit": 200})
		if err != nil {
			return err
		}
		want, err := acc.person.want(200, "GET", "/api/devices?limit=200", nil)
		if err != nil {
			return err
		}
		if fmt.Sprint(got["total"]) != fmt.Sprint(want["total"]) {
			return fmt.Errorf("devices_list total %v, the route's %v", got["total"], want["total"])
		}
		return nil
	})

	needs("a consent with no Session is sent to sign in, and stays on this site", func(caller) error {
		ask := url.Values{"client_id": {"cli_smokenone00"}, "redirect_uri": {redirectURI}, "response_type": {"code"},
			"code_challenge": {"smoke"}, "code_challenge_method": {"S256"}, "state": {"smoke"}, "resource": {server + "/api/mcp"}}
		made, err := nobody.want(201, "POST", "/api/mcp/oauth/register", map[string]any{"client_name": "smoke", "redirect_uris": []string{redirectURI}})
		if err != nil {
			return err
		}
		ask.Set("client_id", fmt.Sprint(made["client_id"]))
		a, err := get("/api/mcp/oauth/authorize?" + ask.Encode())
		if err != nil {
			return err
		}
		where := a.header.Get("Location")
		next, _ := url.QueryUnescape(strings.TrimPrefix(where, "/login?next="))
		if a.status != 302 || !strings.HasPrefix(where, "/login?next=") || !strings.HasPrefix(next, "/api/mcp/oauth/authorize?") {
			return fmt.Errorf("answered %d to %q", a.status, where)
		}
		return nil
	})
}

// ---- only against a scratch app server ----

// scratchChecks need the database, so they run only against an app server
// this run started.
func scratchChecks(t *table, acc *account, scr *scratch) {
	const group = "Scratch"
	t.check(group, "a lapsed browser Session and a lapsed API key are refused (401)", func() error {
		if scr == nil {
			return skip("needs the database: run with -scratch")
		}
		if acc == nil {
			return skip("not signed in")
		}
		now := time.Now().Unix()
		person, key := secret(), "vsk_"+secret()
		tag := lower(10)
		_, err := scr.sql(strings.Join([]string{
			fmt.Sprintf(`INSERT INTO sessions (id,user_id,kind,via,token_hash,user_agent,created_at,last_used_at,expires_at)
				VALUES ('ses_smokelapsed%s',%s,'person','password',%s,'smoke',%d,%d,%d)`, tag, quote(acc.userID), quote(tokenHash(person)), now-7200, now-7200, now-60),
			fmt.Sprintf(`INSERT INTO sessions (id,user_id,kind,name,via,token_hash,user_agent,created_at,last_used_at,expires_at,scopes,token_expires_at)
				VALUES ('ses_smokelapsedkey%s',%s,'api_key','smoke lapsed','password',%s,'smoke',%d,%d,%d,'devices:read devices:run settings:manage',%d)`,
				tag, quote(acc.userID), quote(tokenHash(key)), now-7200, now-7200, now+3600, now-60),
		}, ";\n"))
		if err != nil {
			return err
		}
		for _, c := range []caller{{who: "lapsed cookie", cookie: "vs_session=" + person}, {who: "lapsed key", bearer: key}} {
			a, err := c.do("GET", "/api/devices?limit=1", nil)
			if err != nil {
				return err
			}
			if a.status != 401 {
				return fmt.Errorf("%s answered %d", c.who, a.status)
			}
		}
		return nil
	})
}

// tokenHash is how the app server keeps a token: its SHA-256, base64url.
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
