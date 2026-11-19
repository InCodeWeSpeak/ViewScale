package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The app server and the web app: pages, sign-in, every list, and the records a
// person makes and deletes. Nothing here needs a Device.
func appServerSuite(s *session) {
	const suite = "app-server"

	for _, page := range []string{"/", "/web/", "/web/login", "/web/join", "/web/js/app.js", "/web/js/connect.js", "/web/js/common.js", "/web/css/common.css", "/web/css/connect.css", "/web/licenses.txt"} {
		check(suite, "page "+page, func() error {
			res, err := web.Get(*appServer + page)
			if err != nil {
				return err
			}
			res.Body.Close()
			if res.StatusCode != 200 {
				return fmt.Errorf("answered %d", res.StatusCode)
			}
			return nil
		})
	}

	// Signed in nowhere, the bare address is the sign-in, not the join page:
	// /web/join is the address read out at a computer joining.
	check(suite, "the bare address, signed out, is the sign-in", func() error {
		res, err := web.Get(*appServer + "/")
		if err != nil {
			return err
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if !strings.Contains(string(body), `id="usecode"`) {
			return errors.New("not the sign-in page")
		}
		return nil
	})

	// Each page is its own file, loading its scripts from /web/js.
	for page, script := range map[string]string{
		"/web/devices":          `src="/web/js/devices.js"`,
		"/web/team/connections": `src="/web/js/connections.js"`,
		"/web/login":            `src="/web/js/common.js"`,
		"/web/connect/mch_x1":   `src="/web/js/connect.js"`,
	} {
		check(suite, "page "+page, func() error {
			res, err := web.Get(*appServer + page)
			if err != nil {
				return err
			}
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode != 200 {
				return fmt.Errorf("answered %d", res.StatusCode)
			}
			if !strings.Contains(string(body), script) {
				return fmt.Errorf("not the page that loads %s", script)
			}
			return nil
		})
	}

	// The agent endpoint: refused without a token, saying where sign-in starts,
	// and that says the endpoint is the resource.
	check(suite, "the agent endpoint says where to sign in", func() error {
		res, err := web.Post(*appServer+"/api/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		if err != nil {
			return err
		}
		res.Body.Close()
		meta := *appServer + "/.well-known/oauth-protected-resource/api/mcp"
		if got := res.Header.Get("WWW-Authenticate"); res.StatusCode != 401 || !strings.Contains(got, `resource_metadata="`+meta+`"`) {
			return fmt.Errorf("answered %d, WWW-Authenticate %q", res.StatusCode, got)
		}
		res, err = web.Get(meta)
		if err != nil {
			return err
		}
		var doc struct {
			Resource string   `json:"resource"`
			Servers  []string `json:"authorization_servers"`
		}
		json.NewDecoder(res.Body).Decode(&doc)
		res.Body.Close()
		if doc.Resource != *appServer+"/api/mcp" || len(doc.Servers) != 1 || doc.Servers[0] != *appServer+"/api/mcp" {
			return fmt.Errorf("the resource reads %+v", doc)
		}
		return nil
	})

	check(suite, "manifest is signed and names a version", func() error {
		m, err := manifest()
		if err != nil {
			return err
		}
		if m.Version == "" || len(m.Builds) == 0 {
			return fmt.Errorf("manifest has version %q and %d builds", m.Version, len(m.Builds))
		}
		res, err := web.Get(*appServer + "/api/daemon/downloads/manifest.sig")
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("manifest.sig answered %d", res.StatusCode)
		}
		return nil
	})

	check(suite, "sign-in page names its ways in", func() error {
		out, err := public("GET", "/api/sign-in", nil)
		if err != nil {
			return err
		}
		if _, ok := out["password"].(bool); !ok {
			return fmt.Errorf("no ways in: %v", out)
		}
		return nil
	})

	// Accounts are added by an Admin: the page offers nothing else, and an
	// address nobody added is answered as any address is and made nothing.
	check(suite, "the sign-in page has no Sign up", func() error {
		res, err := web.Get(*appServer + "/web/login")
		if err != nil {
			return err
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			return err
		}
		if res.StatusCode != 200 || strings.Contains(string(body), "Sign up") {
			return fmt.Errorf("answered %d, saying Sign up: %v", res.StatusCode, strings.Contains(string(body), "Sign up"))
		}
		return nil
	})

	// A password sign-in sweeps expired Sessions first. An expired Session with
	// a request on the trail once made that sweep fail, and the sign-in with it
	// -- so the full tier makes one, and the Session must be gone. One sign-in
	// does for both: four a minute is all an address gets.
	check(suite, "a password for an unknown address makes no account", func() error {
		expired := "ses_smokeexpired" + fmt.Sprint(time.Now().Unix())
		if full() {
			if _, err := sqlAll(fmt.Sprintf(
				`INSERT INTO sessions (id,user_id,kind,via,token_hash,user_agent,created_at,last_used_at,expires_at)
				 VALUES (%s,%s,'person','password',%s,'smoke',1,1,2);
				 INSERT INTO audit (ts,connection_id,method,path,status) VALUES (1,%s,'GET','/smoke',200)`,
				quote(expired), quote(s.userID), quote(hash(random())), quote(expired))); err != nil {
				return err
			}
		}
		stranger := fmt.Sprintf("smoke-stranger-%d@example.com", time.Now().UnixNano())
		out, status, err := caller{who: "nobody"}.call("POST", "/api/sessions", map[string]any{"email": stranger, "password": random()})
		if err != nil {
			return err
		}
		if status != 401 || out["error"] != "Invalid email or password." {
			return fmt.Errorf("answered %d: %v", status, out)
		}
		rows, err := sql("SELECT id FROM users WHERE email=" + quote(stranger))
		if err != nil {
			return err
		}
		if len(rows) != 0 {
			return fmt.Errorf("an account was made: %v", rows)
		}
		if !full() {
			return nil
		}
		left, err := sqlAll("SELECT id FROM sessions WHERE id=" + quote(expired) + "; DELETE FROM audit WHERE path='/smoke'")
		if err != nil {
			return err
		}
		if len(left[0]) != 0 {
			return errors.New("the expired Session was not swept")
		}
		return nil
	})

	check(suite, "the ways in that were removed are gone", func() error {
		out, err := public("GET", "/api/sign-in", nil)
		if err != nil {
			return err
		}
		if len(out) != 2 || out["password"] == nil || out["sso"] == nil {
			return fmt.Errorf("sign-in answered %v", out)
		}
		for _, name := range []string{"google", "microsoft"} {
			res, err := noFollow.Get(*appServer + "/api/sign-in/" + name)
			if err != nil {
				return err
			}
			res.Body.Close()
			if res.StatusCode != 404 {
				return fmt.Errorf("%s answered %d", name, res.StatusCode)
			}
		}
		return nil
	})

	signInSuite(s, suite)

	// /api/me is one object: the caller's member row, their Session and 2FA,
	// and what the web app draws itself from. The members list carries none of
	// the account.
	check(suite, "/api/me answers the caller, their Session and what the page needs", func() error {
		me, err := s.want(200, "GET", "/api/me", nil)
		if err != nil {
			return err
		}
		for _, f := range []string{"members", "total", "memberships", "name", "email_codes"} {
			if _, held := me[f]; held {
				return fmt.Errorf("/api/me answers %s: %v", f, me)
			}
		}
		if me["user_id"] != s.userID || me["email"] != *email || me["role"] != "owner" {
			return fmt.Errorf("/api/me reads %v %v %v", me["user_id"], me["email"], me["role"])
		}
		for _, f := range []string{"first_name", "last_name", "session_id", "via", "two_factor", "sign_in", "version"} {
			if v, ok := me[f].(string); !ok || (v == "" && f != "first_name" && f != "last_name") {
				return fmt.Errorf("/api/me %s is %v", f, me[f])
			}
		}
		for _, f := range []string{"totp", "personal_devices"} {
			if _, ok := me[f].(bool); !ok {
				return fmt.Errorf("/api/me %s is %v", f, me[f])
			}
		}
		for _, f := range []string{"segment_ids", "policy_ids", "device_ids"} {
			if _, ok := me[f].([]any); !ok {
				return fmt.Errorf("/api/me %s is %v", f, me[f])
			}
		}
		if m := me["two_factor"]; m != "off" && m != "totp" && m != "email" {
			return fmt.Errorf("/api/me two_factor is %v", m)
		}
		if m := me["sign_in"]; m != "password" && m != "sso" {
			return fmt.Errorf("/api/me sign_in is %v", m)
		}
		if _, err := s.want(400, "GET", "/api/me?resolve=true", nil); err != nil {
			return err
		}
		listed, err := s.want(200, "GET", "/api/members?user_id=me", nil)
		if err != nil {
			return err
		}
		for _, f := range []string{"session_id", "via", "totp", "two_factor"} {
			if _, held := ownRow(listed)[f]; held {
				return fmt.Errorf("the members list still answers %s on your own row", f)
			}
		}
		return nil
	})

	check(suite, "me and my role, and the settings", func() error {
		me, err := s.want(200, "GET", "/api/me", nil)
		if err != nil {
			return err
		}
		if me["role"] != "owner" {
			return fmt.Errorf("the owner reads as %v", me["role"])
		}
		// A name is a first and a last name, and 2FA no switch of a person's own.
		if _, ok := me["first_name"].(string); !ok {
			return fmt.Errorf("me answers no first_name: %v", me)
		}
		if _, ok := me["last_name"].(string); !ok {
			return fmt.Errorf("me answers no last_name: %v", me)
		}
		for _, gone := range []string{"name", "email_codes"} {
			if _, held := me[gone]; held {
				return fmt.Errorf("me still answers %s", gone)
			}
		}
		out, err := settingsRow(s)
		if err != nil {
			return err
		}
		if out["personal_devices"] == nil || out["archive_inactive_days"] == nil || out["retention_limit"] == nil {
			return fmt.Errorf("the settings read %v", out)
		}
		if _, held := out["name"]; held {
			return errors.New("the settings still answer a name")
		}
		signIn, _ := out["sign_in"].(map[string]any)
		sso, _ := signIn["sso"].(map[string]any)
		if _, held := sso["client_secret"]; held || sso == nil {
			return errors.New("the settings answer the SSO secret")
		}
		// One way in, and one 2FA method for everybody.
		if m := signIn["method"]; len(signIn) != 2 || (m != "password" && m != "sso") {
			return fmt.Errorf("sign_in reads %v", signIn)
		}
		if _, held := sso["enabled"]; held {
			return fmt.Errorf("sign_in.sso still answers enabled: %v", sso)
		}
		twoFactor, _ := out["two_factor"].(map[string]any)
		if m := twoFactor["method"]; len(twoFactor) != 1 || (m != "off" && m != "totp" && m != "email") {
			return fmt.Errorf("two_factor reads %v", out["two_factor"])
		}
		return nil
	})

	// Every list is read the same way: a page, a count, and a 400 for a
	// parameter that is not a column.
	lists := map[string]string{
		"devices": "devices", "groups": "groups", "segments": "segments", "policies": "policies",
		"members":  "members",
		"sessions": "sessions", "join-codes": "codes", "audit": "audit",
	}
	for route, key := range lists {
		check(suite, "list "+route, func() error {
			out, err := s.want(200, "GET", "/api/"+withQuery(route, "limit=2&sort=created_at"), nil)
			if err != nil && strings.Contains(err.Error(), "400") {
				// Not every table has created_at; the first column does for all.
				out, err = s.want(200, "GET", "/api/"+withQuery(route, "limit=2"), nil)
			}
			if err != nil {
				return err
			}
			if _, ok := out[key]; !ok || out["total"] == nil {
				return fmt.Errorf("no %s or total in the answer", key)
			}
			if _, err := s.want(400, "GET", "/api/"+withQuery(route, "not_a_column=1"), nil); err != nil {
				return err
			}
			return nil
		})
	}
	// A plain read is the table's own columns; resolve=true puts the record each
	// id names beside it, and anything but true is a 400.
	check(suite, "resolve: ids with their records", func() error {
		out, err := s.want(200, "GET", "/api/members?resolve=true&user_id="+s.userID, nil)
		if err != nil {
			return err
		}
		list, _ := out["members"].([]any)
		if len(list) != 1 {
			return fmt.Errorf("%d members answered", len(list))
		}
		m, _ := list[0].(map[string]any)
		if _, resolved := m["user"]; resolved || m["email"] == nil || m["segment_ids"] == nil {
			return fmt.Errorf("the member answered %v", m)
		}
		// Beside each list of ids, the records the owner reads.
		for _, l := range [][2]string{{"segment_ids", "segments"}, {"policy_ids", "policies"}, {"device_ids", "devices"}} {
			ids, records := toStrings(m[l[0]]), firstListOf(m[l[1]])
			if len(ids) != len(records) {
				return fmt.Errorf("%s %v resolved to %d records", l[0], ids, len(records))
			}
		}
		return s.refused(400, "resolve must be true or omitted.", "GET", "/api/devices?resolve=yes", nil)
	})
	// More lists, each id beside its record as the owner reads it: a Device's
	// Segment and Policy, a code's issuer and a trail row's Connection.
	check(suite, "resolve: devices, codes and the trail", func() error {
		for path, sides := range map[string][]string{
			"/devices?resolve=true&archived_at=&limit=20":        {"segment", "policy"},
			"/join-codes?resolve=true&limit=20":                  {"issuer"},
			"/audit?resolve=true&limit=20&actor_type=user":       {"connection"},
			"/members?resolve=true&limit=20&user_id=" + s.userID: {"added_by"},
		} {
			read := func() error {
				out, err := s.want(200, "GET", "/api"+path, nil)
				if err != nil {
					return err
				}
				var list []any
				for k, v := range out {
					if l, ok := v.([]any); ok && k != "total" {
						list = l
					}
				}
				for _, raw := range list {
					r, _ := raw.(map[string]any)
					for _, side := range sides {
						id, _ := r[side+"_id"].(string)
						rec, isRecord := r[side].(map[string]any)
						if _, there := r[side]; !there {
							return fmt.Errorf("%s: a row has no %s beside %s_id", path, side, side)
						}
						// A person no longer a member, and a Connection since deleted,
						// are null; a record the owner reads is there.
						gone := (side == "issuer" || side == "user" || side == "connection") && r[side] == nil
						if id != "" && !gone && (!isRecord || fmt.Sprint(rec["id"]) != id) {
							return fmt.Errorf("%s: %s_id %s resolved to %v", path, side, id, r[side])
						}
						if id == "" && r[side] != nil {
							return fmt.Errorf("%s: no %s_id, and %s is %v", path, side, side, r[side])
						}
					}
				}
				return nil
			}
			// A suite alongside can delete a record between the rows and their
			// records, which reads as null: a list that does not add up is read
			// once more.
			if read() != nil {
				if err := read(); err != nil {
					return err
				}
			}
		}
		return nil
	})
	check(suite, "list my Sessions", func() error {
		_, err := s.want(200, "GET", "/api/sessions?user_id=me&limit=2", nil)
		return err
	})

	// Every code names a Segment and a Policy: there is no default for either
	// left out.
	check(suite, "join code: make, find, delete", func() error {
		if err := s.refused(400, "segment_id is required.", "POST", "/api/join-codes", map[string]any{"label": "smoke"}); err != nil {
			return err
		}
		segment, err := aSegment(s)
		if err != nil {
			return err
		}
		if err := s.refused(400, "policy_id is required.", "POST", "/api/join-codes", map[string]any{"label": "smoke", "segment_id": segment}); err != nil {
			return err
		}
		policy, err := aPolicy(s)
		if err != nil {
			return err
		}
		out, err := s.want(201, "POST", "/api/join-codes", map[string]any{"label": "smoke", "segment_id": segment, "policy_id": policy})
		if err != nil {
			return err
		}
		code := joinCodeOf(out["code"])
		found, err := s.want(200, "GET", "/api/join-codes?code="+code, nil)
		if err != nil {
			return err
		}
		if fmt.Sprint(found["total"]) != "1" {
			return fmt.Errorf("%s not listed", code)
		}
		if _, err := s.want(204, "DELETE", "/api/join-codes/"+code, nil); err != nil {
			return err
		}
		return nil
	})

	// A code names where its Devices go, never whose they are: no kind of code
	// answers an owner, and personal is not one of its fields.
	check(suite, "join code: no code has an owner", func() error {
		segment, err := aSegment(s)
		if err != nil {
			return err
		}
		policy, err := aPolicy(s)
		if err != nil {
			return err
		}
		for _, kind := range []string{"temporary", "permanent"} {
			out, err := s.want(201, "POST", "/api/join-codes", map[string]any{"label": "smoke", "kind": kind, "segment_id": segment, "policy_id": policy, "personal": true})
			if err != nil {
				return err
			}
			code := joinCodeOf(out["code"])
			listed, _ := s.want(200, "GET", "/api/join-codes?code="+code, nil)
			s.want(204, "DELETE", "/api/join-codes/"+code, nil)
			if _, has := out["owner_id"]; has {
				return fmt.Errorf("a %s code answers owner_id %v", kind, out["owner_id"])
			}
			if rows, _ := listed["codes"].([]any); len(rows) == 1 {
				if _, has := rows[0].(map[string]any)["owner_id"]; has {
					return fmt.Errorf("a %s code lists an owner_id", kind)
				}
			}
		}
		_, err = s.want(200, "GET", "/api/devices?owner_id="+s.userID+"&limit=1", nil)
		return err
	})

	// The code's kind decides what joining is, whatever the daemon asks for: a
	// temporary code only ever starts a session, and a permanent one only ever
	// installs. A temporary code a join refuses is spent all the same, or the
	// refusal would be a way to test codes without joining.
	check(suite, "join: a code of the other kind is refused", func() error {
		daemon := caller{who: "a daemon"}
		join := func(code string, installed bool) map[string]any {
			return map[string]any{"code": code, "publicKey": "smoke", "hostname": "smoke-join", "os": "linux", "arch": "amd64",
				"vsmachineVersion": "0.0.0", "installed": installed, "runAs": "user"}
		}
		segment, err := aSegment(s)
		if err != nil {
			return err
		}
		policy, err := aPolicy(s)
		if err != nil {
			return err
		}
		temp, err := s.want(201, "POST", "/api/join-codes", map[string]any{"label": "smoke", "segment_id": segment, "policy_id": policy})
		if err != nil {
			return err
		}
		code := joinCodeOf(temp["code"])
		defer s.call("DELETE", "/api/join-codes/"+code, nil)
		if err := daemon.refused(409, "A temporary code requires installed false.", "POST", "/api/daemon", join(code, true)); err != nil {
			return err
		}
		found, err := s.want(200, "GET", "/api/join-codes?code="+code, nil)
		if err != nil {
			return err
		}
		if fmt.Sprint(found["total"]) != "0" {
			return fmt.Errorf("%s outlived the join it was refused at", code)
		}
		perm, err := s.want(201, "POST", "/api/join-codes", map[string]any{"label": "smoke", "kind": "permanent", "segment_id": segment, "policy_id": policy})
		if err != nil {
			return err
		}
		permanent := joinCodeOf(perm["code"])
		defer s.call("DELETE", "/api/join-codes/"+permanent, nil)
		return daemon.refused(409, "A permanent code requires installed true.", "POST", "/api/daemon", join(permanent, false))
	})

	// A temporary session is listed with every other Device, marked; the mark
	// narrows the list like any column, and must be a boolean.
	check(suite, "devices: a session is marked, and ?session= narrows by it", func() error {
		out, err := s.want(200, "GET", "/api/devices?session=false&limit=50", nil)
		if err != nil {
			return err
		}
		for _, raw := range out["devices"].([]any) {
			if m := raw.(map[string]any); m["session"] != false {
				return fmt.Errorf("?session=false answered %v with session %v", m["id"], m["session"])
			}
		}
		return s.refused(400, "session must be a boolean.", "GET", "/api/devices?session=1", nil)
	})

	check(suite, "Group: make, rename, delete", func() error {
		name := fmt.Sprintf("smoke-%d", time.Now().UnixNano())
		out, err := s.want(201, "POST", "/api/groups", map[string]any{"name": name})
		if err != nil {
			return err
		}
		id := fmt.Sprint(out["id"])
		if _, err := s.want(204, "PATCH", "/api/groups/"+id, map[string]any{"name": name + "-2"}); err != nil {
			return err
		}
		_, err = s.want(204, "DELETE", "/api/groups/"+id, nil)
		return err
	})

	// A Segment has no Policy: one sent is not kept and none is answered, and
	// the settings have no default Policy either.
	check(suite, "Segment: make with no Policy, delete", func() error {
		policy, err := aPolicy(s)
		if err != nil {
			return err
		}
		name := fmt.Sprintf("smoke-%d", time.Now().UnixNano())
		out, err := s.want(201, "POST", "/api/segments", map[string]any{"name": name, "policy_id": policy})
		if err != nil {
			return err
		}
		id := fmt.Sprint(out["id"])
		defer s.want(204, "DELETE", "/api/segments/"+id, nil)
		if _, has := out["policy_id"]; has {
			return fmt.Errorf("the Segment answers policy_id %v", out["policy_id"])
		}
		if _, err := s.want(200, "GET", "/api/members?policy_id="+id+"&limit=1", nil); err != nil {
			return err
		}
		settings, err := settingsRow(s)
		if err != nil {
			return err
		}
		if _, held := settings["default_policy_id"]; held {
			return errors.New("the settings still answer default_policy_id")
		}
		return nil
	})

	check(suite, "API key: make, reach the API with it, revoke", func() error {
		made, err := s.want(201, "POST", "/api/sessions", map[string]any{"kind": "api_key", "name": fmt.Sprintf("smoke-%d", time.Now().UnixNano())})
		if err != nil {
			return err
		}
		id := fmt.Sprint(made["id"])
		defer s.call("DELETE", "/api/sessions/"+id, nil)
		// Listed with the Connections, by its kind and its name.
		listed, err := s.want(200, "GET", "/api/sessions?kind=api_key&id="+id, nil)
		if err != nil {
			return err
		}
		if rows, _ := listed["sessions"].([]any); len(rows) != 1 || rows[0].(map[string]any)["name"] != made["name"] {
			return fmt.Errorf("the key is listed as %v", listed["sessions"])
		}
		ask := func() (int, error) {
			req, _ := http.NewRequest("GET", *appServer+"/api/devices?limit=1", nil)
			req.Header.Set("Authorization", "Bearer "+fmt.Sprint(made["key"]))
			res, err := web.Do(req)
			if err != nil {
				return 0, err
			}
			res.Body.Close()
			return res.StatusCode, nil
		}
		if got, err := ask(); err != nil || got != 200 {
			return fmt.Errorf("the key answered %d: %v", got, err)
		}
		// A key is a program's, not an agent's: the agent endpoint refuses it.
		req, _ := http.NewRequest("POST", *appServer+"/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("Authorization", "Bearer "+fmt.Sprint(made["key"]))
		req.Header.Set("Content-Type", "application/json")
		res, err := web.Do(req)
		if err != nil {
			return err
		}
		var said struct {
			Error string `json:"error"`
		}
		json.NewDecoder(res.Body).Decode(&said)
		res.Body.Close()
		if res.StatusCode != 401 || said.Error != "Authentication required." {
			return fmt.Errorf("the agent endpoint answered the key %d %q", res.StatusCode, said.Error)
		}
		if _, err := s.want(204, "DELETE", "/api/sessions/"+id, nil); err != nil {
			return err
		}
		if got, err := ask(); err != nil || got != 401 {
			return fmt.Errorf("a revoked key answered %d: %v", got, err)
		}
		return nil
	})

	// The Connect page and its sign-in page may be framed by any site, so a
	// helpdesk can show a Device's screen; the console by none.
	check(suite, "a page says who may frame it", func() error {
		for page, want := range map[string]string{
			"/web/devices":           "frame-ancestors 'none'",
			"/web/connect/mch_smoke": "frame-ancestors *",
			"/web/login":             "frame-ancestors *",
		} {
			res, err := web.Get(*appServer + page)
			if err != nil {
				return err
			}
			res.Body.Close()
			if got := res.Header.Get("Content-Security-Policy"); got != want {
				return fmt.Errorf("%s: Content-Security-Policy is %q, not %q", page, got, want)
			}
		}
		return nil
	})

	check(suite, "a session cookie from another site is refused", func() error {
		req, _ := http.NewRequest("GET", *appServer+"/api/devices?limit=1", nil)
		req.Header.Set("Cookie", s.caller.cookie)
		req.Header.Set("Origin", "https://example.com")
		res, err := web.Do(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			return fmt.Errorf("answered %d", res.StatusCode)
		}
		return nil
	})

	check(suite, "Policy: make, set Screen View and Control, Control above View refused, delete", func() error {
		name := fmt.Sprintf("smoke-%d", time.Now().UnixNano())
		out, err := s.want(201, "POST", "/api/policies", map[string]any{"name": name, "person_screen_view": "allow"})
		if err != nil {
			return err
		}
		id := fmt.Sprint(out["id"])
		defer s.call("DELETE", "/api/policies/"+id, nil)
		if out["person_screen_view"] != "allow" {
			return fmt.Errorf("person_screen_view came back %v", out["person_screen_view"])
		}
		// Every level, Control never above View.
		for _, level := range []string{"allow", "prompt", "off"} {
			if _, err := s.want(204, "PATCH", "/api/policies/"+id, map[string]any{"person_screen_control": level}); err != nil {
				return err
			}
		}
		if _, err := s.want(400, "PATCH", "/api/policies/"+id, map[string]any{"person_screen_view": "everywhere"}); err != nil {
			return err
		}
		// Control above View, either way round: View lowered under Control, or
		// Control raised over View.
		if _, err := s.want(204, "PATCH", "/api/policies/"+id, map[string]any{"person_screen_control": "allow"}); err != nil {
			return err
		}
		if err := s.refused(400, "person_screen_control cannot exceed person_screen_view.", "PATCH", "/api/policies/"+id, map[string]any{"person_screen_view": "prompt"}); err != nil {
			return err
		}
		if err := s.refused(400, "agent_screen_control cannot exceed agent_screen_view.", "PATCH", "/api/policies/"+id, map[string]any{"agent_screen_view": "off", "agent_screen_control": "prompt"}); err != nil {
			return err
		}
		_, err = s.want(204, "DELETE", "/api/policies/"+id, nil)
		return err
	})
}

type release struct {
	Version string                       `json:"version"`
	Builds  map[string]map[string]string `json:"builds"`
}

func manifest() (release, error) {
	var m release
	res, err := web.Get(*appServer + "/api/daemon/downloads/manifest.json")
	if err != nil {
		return m, err
	}
	defer res.Body.Close()
	return m, json.NewDecoder(res.Body).Decode(&m)
}

// joinCodeOf is a join code as a path or a query names it: the number, written
// out whole, or "" for none.
func joinCodeOf(v any) string {
	if n, ok := v.(float64); ok {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
