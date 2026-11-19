package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// Who may call what, from the outside: every route against no credential and
// dead ones, each credential at the other's door, the refusals' words, the
// owner's membership, the cross-site guard, the release signature, the
// headers, reflected input and a rate limit.
func securitySuite(s *session) {
	const suite = "security"
	// A disabled member's every credential stops at once, and the membership
	// comes back when they are let in again. The subject is held for it, so the
	// roles suite is not changing them at the same time.
	check(suite, "a disabled member's key is refused, then the member is restored", func() error {
		// Whatever happens here, the roles suite may have the subject after it.
		defer releaseSubject()
		if s.subjectID == "" {
			return skip(*subject + " is not a member here")
		}
		subjectHeld.Lock()
		defer subjectHeld.Unlock()
		key := s.as("subject-key")
		member := "/api/members/" + s.subjectID
		if _, err := key.want(200, "GET", "/api/groups?limit=1", nil); err != nil {
			return err
		}
		if _, err := s.want(204, "PATCH", member, map[string]any{"disabled": true}); err != nil {
			return err
		}
		// Whatever happens next, they are let in again and their Sessions with
		// them.
		restored := false
		defer func() {
			if !restored {
				s.call("PATCH", member, map[string]any{"disabled": false})
				unrevoke(s)
			}
		}()
		refusal := key.refused(401, "Session expired or revoked.", "GET", "/api/groups?limit=1", nil)
		if _, err := s.want(204, "PATCH", member, map[string]any{"disabled": false}); err != nil {
			return err
		}
		listed, err := s.want(200, "GET", "/api/members?user_id="+s.subjectID, nil)
		if err != nil {
			return err
		}
		if rows, _ := listed["members"].([]any); len(rows) != 1 || rows[0].(map[string]any)["disabled_at"] != nil {
			return fmt.Errorf("the member reads %v after being let in again", listed["members"])
		}
		if err := unrevoke(s); err != nil {
			return err
		}
		restored = true
		if refusal != nil {
			return refusal
		}
		_, err = key.want(200, "GET", "/api/groups?limit=1", nil)
		return err
	})
	// Run or left out by -run, the subject is the roles suite's from here.
	releaseSubject()

	check(suite, "every route in the collection refuses no, malformed, lapsed and ended credentials (401)", func() error {
		list, err := routes()
		if err != nil {
			return err
		}
		cookie := func(v string) caller { return caller{who: "cookie " + v, cookie: "vs_session=" + v} }
		dead := []caller{
			{who: "nothing"},
			cookie("not-a-session"),
			cookie("%zz"),
			{who: "bearer not-a-token", bearer: "not-a-token"},
			s.as("owner-lapsed"),
			s.as("owner-ended"),
			s.as("owner-key-lapsed"),
			s.as("owner-key-ended"),
		}
		type ask struct {
			who caller
			r   route
		}
		var asks []ask
		for _, r := range list {
			if !r.needsCredential() {
				continue
			}
			for _, who := range dead {
				asks = append(asks, ask{who, r})
			}
		}
		var mu sync.Mutex
		var wrong []string
		parallel(24, len(asks), func(i int) {
			a := asks[i]
			path := fill(a.r.path, nil)
			var headers []string
			if a.r.upgrade() {
				path += "?viewerKey=" + base64.RawURLEncoding.EncodeToString(make([]byte, 32))
				headers = upgradeHeaders()
			}
			var body any
			if a.r.method != "GET" && a.r.method != "DELETE" {
				body = map[string]any{}
			}
			got, err := a.who.do(a.r.method, path, body, headers...)
			if err != nil || got.status != 401 || got.said() == "" {
				mu.Lock()
				wrong = append(wrong, fmt.Sprintf("%s %s with %s: %d %q %v", a.r.method, a.r.path, a.who.who, got.status, got.said(), err))
				mu.Unlock()
			}
		})
		if len(wrong) > 0 {
			return fmt.Errorf("%d of %d: %s", len(wrong), len(asks), strings.Join(first(wrong, 5), "; "))
		}
		return nil
	})

	check(suite, "each credential is refused at the other's door, in its words", func() error {
		agent, key := s.as("owner-agent"), s.as("owner-key")
		cases := []struct {
			who                 caller
			status              int
			words, method, path string
			upgrade             bool
		}{
			{agent, 401, "Authentication required.", "GET", "/api/devices?limit=1", false},
			{agent, 401, "Authentication required.", "POST", "/api/groups", false},
			{agent, 401, "Authentication required.", "GET", "/api/devices/mch_smokenone00/connect?viewerKey=" + base64.RawURLEncoding.EncodeToString(make([]byte, 32)), true},
			{agent, 401, "Authentication required.", "GET", "/api/members?user_id=me", false},
			{agent, 401, "Authentication required.", "GET", "/api/me", false},
			{key, 401, "Authentication required.", "POST", mcpPath(), false},
			{s.caller, 401, "Authentication required.", "POST", mcpPath(), false},
		}
		for _, c := range cases {
			var headers []string
			if c.upgrade {
				headers = upgradeHeaders()
			}
			var body any
			if c.method == "POST" {
				body = map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "name": "smoke"}
			}
			got, err := c.who.do(c.method, c.path, body, headers...)
			if err != nil {
				return err
			}
			if got.status != c.status || got.said() != c.words {
				return fmt.Errorf("%s %s with %s: %d %q, wanted %d %q", c.method, c.path, c.who.who, got.status, got.said(), c.status, c.words)
			}
			if c.path == mcpPath() && !strings.Contains(got.header.Get("WWW-Authenticate"), "resource_metadata=") {
				return fmt.Errorf("the agent endpoint's refusal does not say where its sign-in starts")
			}
		}
		// The key reaches the dashboard; the agent's token the agent endpoint.
		if _, err := key.want(200, "GET", "/api/devices?limit=1", nil); err != nil {
			return err
		}
		a, err := agent.rpc("tools/list", nil)
		if err != nil || a.status != 200 {
			return fmt.Errorf("the agent's token at its own door: %d %v", a.status, err)
		}
		return nil
	})

	// An id that is somebody else's answers exactly as one nobody has, so a
	// refusal confirms nothing about what exists.
	check(suite, "a made-up id and another record's id answer the same 404", func() error {
		policies, err := s.want(200, "GET", "/api/policies?limit=1", nil)
		if err != nil {
			return err
		}
		segments, err := s.want(200, "GET", "/api/segments?limit=1", nil)
		if err != nil {
			return err
		}
		policy, segment := firstID(policies["policies"]), firstID(segments["segments"])
		if policy == "" || segment == "" {
			return skip("no Policy or Segment to borrow an id from")
		}
		pairs := [][3]string{
			{"PATCH", "/devices/mch_smokenone00", "/devices/" + policy},
			{"PATCH", "/groups/grp_smokenone00", "/groups/" + segment},
			{"PATCH", "/segments/seg_smokenone00", "/segments/" + policy},
			{"DELETE", "/policies/pol_smokenone00", "/policies/" + segment},
			{"DELETE", "/sessions/ses_smokenone00", "/sessions/" + segment},
		}
		for _, p := range pairs {
			a, err := s.do(p[0], "/api"+p[1], map[string]any{"name": "smoke"})
			if err != nil {
				return err
			}
			b, err := s.do(p[0], "/api"+p[2], map[string]any{"name": "smoke"})
			if err != nil {
				return err
			}
			if a.status != 404 || b.status != 404 || !bytes.Equal(a.raw, b.raw) {
				return fmt.Errorf("%s %s answered %d %s, and with another record's id %d %s", p[0], p[1], a.status, a.raw, b.status, b.raw)
			}
		}
		return nil
	})

	check(suite, "the owner cannot be re-roled, disabled or removed, and nobody invites an owner", func() error {
		owner := "/api/members/" + s.userID
		const fixed = "Cannot change the owner except by transfer."
		for _, c := range []struct {
			method string
			body   any
		}{
			{"PATCH", map[string]any{"role": "admin"}},
			{"PATCH", map[string]any{"disabled": true}},
			{"DELETE", nil},
		} {
			if err := s.refused(403, fixed, c.method, owner, c.body); err != nil {
				return err
			}
		}
		// Refused before anything is written or sent: the address is a member's
		// already.
		if err := s.refused(400, "role must be one of limited, operator, power or admin.", "POST", "/api/members",
			map[string]any{"email": *subject, "role": "owner"}); err != nil {
			return err
		}
		listed, err := s.want(200, "GET", "/api/members?user_id="+s.userID, nil)
		if err != nil {
			return err
		}
		if rows, _ := listed["members"].([]any); len(rows) != 1 || rows[0].(map[string]any)["role"] != "owner" {
			return fmt.Errorf("the owner reads %v", listed["members"])
		}
		return nil
	})

	// A session cookie from another site is refused before any route reads it,
	// on every verb and on the channel's upgrade; so is one on a path written
	// with a doubled slash, which once slipped past. A request with no Origin
	// is not a browser's and is not refused for it.
	check(suite, "a cookie from another site is refused (403), the doubled slash too", func() error {
		const words = "Cross-origin request rejected."
		evil := "https://evil.example"
		for _, c := range []struct {
			method, path string
			headers      []string
		}{
			{"POST", "/api/join-codes", nil},
			{"PATCH", "/api/groups/grp_smokenone00", nil},
			{"DELETE", "/api/sessions/current", nil},
			{"GET", "/api/members?user_id=me", nil},
			{"POST", "/" + "/api/join-codes", nil},
			{"DELETE", "//api/sessions/current", nil},
			{"GET", "/api/devices/mch_smokenone00/connect?viewerKey=" + base64.RawURLEncoding.EncodeToString(make([]byte, 32)), upgradeHeaders()},
		} {
			got, err := s.do(c.method, c.path, map[string]any{"label": "smoke"}, append([]string{"Origin", evil}, c.headers...)...)
			if err != nil {
				return err
			}
			if got.status != 403 || got.said() != words {
				return fmt.Errorf("%s %s from %s: %d %q", c.method, c.path, evil, got.status, got.said())
			}
		}
		// Nothing was made: no code labelled smoke by this Session.
		return nil
	})

	check(suite, "manifest.sig verifies against the app server's public key", func() error {
		pub, err := fetch("/api/daemon/downloads/server_public_key.pub")
		if err != nil {
			return err
		}
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(pub)))
		if err != nil || len(key) != ed25519.PublicKeySize {
			return errors.New("the server public key does not read")
		}
		body, err := fetch("/api/daemon/downloads/manifest.json")
		if err != nil {
			return err
		}
		sig, err := fetch("/api/daemon/downloads/manifest.sig")
		if err != nil {
			return err
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
		if err != nil {
			return errors.New("manifest.sig is not base64")
		}
		if !ed25519.Verify(key, body, raw) {
			return errors.New("manifest.sig does not verify against the server key")
		}
		// And a manifest changed by one byte does not.
		changed := append([]byte(nil), body...)
		changed[len(changed)/2] ^= 1
		if ed25519.Verify(key, changed, raw) {
			return errors.New("a changed manifest verifies")
		}
		return nil
	})

	check(suite, "devices has no stored online column", func() error {
		if s.onlineColumn {
			return errors.New("the devices table has a column for online: it is worked out, never stored")
		}
		got, err := s.want(200, "GET", "/api/devices?limit=1", nil)
		if err != nil {
			return err
		}
		if rows, _ := got["devices"].([]any); len(rows) > 0 {
			if _, held := rows[0].(map[string]any)["online"]; held {
				return errors.New("a Device row answers online")
			}
		}
		return nil
	})

	// The pages say who may frame them and how to read them; the API's
	// answers are JSON and say so. Neither is handed to another site.
	check(suite, "security headers on pages and API answers, and no CORS for another site", func() error {
		for _, page := range []string{"/", "/web/", "/web/join", "/web/devices", "/web/login", "/web/js/app.js"} {
			res, err := web.Get(*appServer + page)
			if err != nil {
				return err
			}
			res.Body.Close()
			h := res.Header
			if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") == "" || !strings.HasPrefix(h.Get("Content-Security-Policy"), "frame-ancestors ") {
				return fmt.Errorf("%s: nosniff %q, Referrer-Policy %q, CSP %q", page, h.Get("X-Content-Type-Options"), h.Get("Referrer-Policy"), h.Get("Content-Security-Policy"))
			}
		}
		evil := "https://evil.example"
		var bare []string
		for _, p := range []string{"/api/members?user_id=me", "/api/devices", "/api/sign-in", "/api/mcp/oauth/register"} {
			got, err := caller{who: "nobody"}.do("GET", p, nil, "Origin", evil)
			if err != nil {
				return err
			}
			if !strings.HasPrefix(got.header.Get("Content-Type"), "application/json") {
				return fmt.Errorf("%s answered %q", p, got.header.Get("Content-Type"))
			}
			if got.header.Get("Access-Control-Allow-Origin") != "" || got.header.Get("Access-Control-Allow-Credentials") != "" {
				return fmt.Errorf("%s hands %s CORS: %q %q", p, evil, got.header.Get("Access-Control-Allow-Origin"), got.header.Get("Access-Control-Allow-Credentials"))
			}
			if got.header.Get("X-Content-Type-Options") != "nosniff" {
				bare = append(bare, p)
			}
			pre, err := caller{who: "nobody"}.do("OPTIONS", p, nil, "Origin", evil, "Access-Control-Request-Method", "POST")
			if err != nil {
				return err
			}
			if pre.header.Get("Access-Control-Allow-Origin") != "" {
				return fmt.Errorf("a preflight to %s from %s is allowed", p, evil)
			}
		}
		if len(bare) > 0 {
			return fmt.Errorf("the API's JSON answers carry no X-Content-Type-Options: %s", strings.Join(bare, ", "))
		}
		return nil
	})

	// Something written into an address comes back, if at all, as JSON data:
	// never in a page, a script or a header.
	check(suite, "a marker in a path or query is not echoed into a page or a header", func() error {
		marker := "smk" + lower(6) + `<i x="'>`
		escaped := url.PathEscape(marker)
		q := url.QueryEscape(marker)
		for _, p := range []string{
			"/web/login?next=" + q + "&email=" + q,
			"/web/connect/" + escaped,
			"/web/guest/mch_smokenone00/inv_smokenone00/" + escaped,
			"/web/join?code=" + q,
			"/api/daemon/downloads/join.sh?code=" + q,
			"/api/daemon/downloads/join.ps1?code=" + q,
			"/" + escaped,
			"/web/" + escaped,
			"/api/" + escaped,
			"/api/guests/" + escaped,
			"/api/devices?" + q + "=1",
			"/api/devices?sort=" + q,
			"/api/devices/" + escaped + "/connect",
			"/api/sign-in?" + q + "=1",
			"/api/mcp/oauth/authorize?client_id=" + q + "&redirect_uri=" + q + "&state=" + q,
			"/api/sign-in/" + escaped,
			"/.well-known/" + escaped + "/api/mcp",
		} {
			got, err := s.do("GET", p, nil)
			if err != nil {
				return err
			}
			for name, values := range got.header {
				for _, v := range values {
					if strings.Contains(v, marker) || strings.Contains(v, "<i x=") {
						return fmt.Errorf("GET %s puts the marker in its %s header", p, name)
					}
				}
			}
			kind := got.header.Get("Content-Type")
			if bytes.Contains(got.raw, []byte(marker)) && !strings.HasPrefix(kind, "application/json") {
				return fmt.Errorf("GET %s echoes the marker raw in %q", p, kind)
			}
		}
		return nil
	})

	check(suite, "ending a Session twice: the second changes nothing", func() error {
		made, err := s.want(201, "POST", "/api/sessions", map[string]any{"kind": "api_key", "name": "smoke-twice-" + s.seed.tag})
		if err != nil {
			return err
		}
		id := fmt.Sprint(made["id"])
		if _, err := s.want(204, "DELETE", "/api/sessions/"+id, nil); err != nil {
			return err
		}
		if _, err := s.want(204, "DELETE", "/api/sessions/"+id, nil); err != nil {
			return err
		}
		return s.refused(404, "Session not found.", "DELETE", "/api/sessions/ses_smokenone00", nil)
	})

	// Signing in comes back to this site and nowhere else: the consent screen
	// sends somebody signed out to the sign-in with a next that is a path here.
	check(suite, "the sign-in redirect stays on this site", func() error {
		// The client seeded for the run takes one loopback redirect.
		ask := url.Values{"client_id": {s.seed.client}, "redirect_uri": {"http://127.0.0.1:53999/callback"}, "response_type": {"code"},
			"code_challenge": {"smoke"}, "code_challenge_method": {"S256"}, "state": {"smoke"},
			"resource": {*appServer + "/api/mcp"}}
		res, err := noFollow.Get(*appServer + "/api/mcp/oauth/authorize?" + ask.Encode())
		if err != nil {
			return err
		}
		res.Body.Close()
		where := res.Header.Get("Location")
		prefix := "/web/login?next="
		if res.StatusCode != 302 || !strings.HasPrefix(where, prefix) {
			return fmt.Errorf("the consent screen signed out answered %d to %q", res.StatusCode, where)
		}
		next, _ := url.QueryUnescape(strings.TrimPrefix(where, prefix))
		if !strings.HasPrefix(next, "/api/mcp/oauth/authorize?") || strings.HasPrefix(next, "//") || strings.Contains(next, `\`) {
			return fmt.Errorf("next is %q", next)
		}
		return nil
	})
}

// joinLimitCrossed is a limit crossed once and left: the join check's, which
// a person's sign-in never uses. It runs after every other suite, since
// joining is counted against the same limit and would be refused for a minute.
func joinLimitCrossed() error {
	// Ten at a time until one is refused, eighty at most.
	for round := 0; round < 8; round++ {
		var mu sync.Mutex
		var said []string
		var other error
		parallel(10, 10, func(int) {
			got, err := caller{who: "nobody"}.do("GET", "/api/daemon/join-codes?code=x", nil)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				other = err
			case got.status == 429:
				said = append(said, got.said())
			case got.status != 200:
				other = fmt.Errorf("the join check answered %d", got.status)
			}
		})
		if other != nil {
			return other
		}
		if len(said) > 0 {
			if said[0] != "Rate limit exceeded. Retry in 60 seconds." {
				return fmt.Errorf("429 said %q", said[0])
			}
			return nil
		}
	}
	return errors.New("no 429 in 80 asks of a limit of 30 a minute")
}

// forbiddenWords is every 403 the fast suites were answered, each in one of
// the sentences a 403 is said in. A role's refusal never names the role.
func forbiddenWords() error {
	documented := map[string]bool{
		// A role too low, whatever the role: one sentence.
		"Insufficient permissions.":      true,
		"Cross-origin request rejected.": true,
		"Account disabled.":              true,
		// A member outside their access time frame, after it ends; before it
		// starts the sentence names the start, so it is matched below.
		"Account access expired.": true,
	}
	said := func(words string) bool {
		return documented[words] ||
			strings.HasPrefix(words, "Account access starts ") && strings.HasSuffix(words, " UTC.") ||
			// What a Policy's level refuses, and a field this caller cannot
			// change, each naming the field.
			strings.HasPrefix(words, "Not allowed by Policy: ") ||
			strings.HasPrefix(words, "Cannot change ") ||
			strings.HasPrefix(words, "Not connected to ") ||
			strings.HasPrefix(words, "Account not allowed to sign in by ")
	}
	refusals.Lock()
	defer refusals.Unlock()
	if len(refusals.seen) == 0 {
		return skip("no 403 was answered")
	}
	var odd []string
	for _, r := range refusals.seen {
		if !said(r.words) {
			odd = append(odd, fmt.Sprintf("%s %s: %q", r.method, r.path, r.words))
		}
	}
	if len(odd) > 0 {
		return fmt.Errorf("%d of %d: %s", len(odd), len(refusals.seen), strings.Join(first(odd, 5), "; "))
	}
	return nil
}

// refusals is every 403 any caller was answered this run.
var refusals struct {
	sync.Mutex
	seen []struct{ method, path, words string }
}

// unrevoke lets the subject's Sessions made for this run back in, after a
// check disabled the subject and that ended them.
func unrevoke(s *session) error {
	var ids []string
	for _, m := range made {
		if m.whose == "subject" {
			ids = append(ids, quote(s.seed.id[m.name]))
		}
	}
	_, err := sql("UPDATE sessions SET revoked_at=NULL WHERE id IN (" + strings.Join(ids, ",") + ")")
	return err
}

// upgradeHeaders are a WebSocket upgrade's.
func upgradeHeaders() []string {
	return []string{"Connection", "Upgrade", "Upgrade", "websocket", "Sec-WebSocket-Version", "13",
		"Sec-WebSocket-Key", base64.StdEncoding.EncodeToString([]byte("smoke-websocket!"))}
}

// fetch is a file from the app server, whole.
func fetch(path string) ([]byte, error) {
	res, err := web.Get(*appServer + path)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %d", path, res.StatusCode)
	}
	return io.ReadAll(res.Body)
}

// parallel runs fn for 0..n-1, at most width at a time.
func parallel(width, n int, fn func(int)) {
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < width; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				fn(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		next <- i
	}
	close(next)
	wg.Wait()
}

func first(list []string, n int) []string {
	if len(list) > n {
		return append(list[:n:n], fmt.Sprintf("and %d more", len(list)-n))
	}
	return list
}

func firstID(list any) string {
	rows, _ := list.([]any)
	if len(rows) == 0 {
		return ""
	}
	r, _ := rows[0].(map[string]any)
	return fmt.Sprint(r["id"])
}
