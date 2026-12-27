package routes_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

const verifier = "a-verifier-long-enough-for-anybody-to-be-happy-with-it"

func form(w *world, cookie, path string, v url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(v.Encode()))
	r.Host = host
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != "" {
		r.Header.Set("Cookie", cookie)
	}
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	return rec
}

// signIn is an agent connected the whole way: registered, consented to, its
// code exchanged. It answers the client's id and the token's answer.
func (w *world) signIn(scope string) (string, map[string]any) {
	w.t.Helper()
	reg := w.want(201, "", "", "POST", "/api/mcp/oauth/register", map[string]any{"client_name": "An app", "redirect_uris": []string{"http://127.0.0.1:53999/callback"}})
	client := reg["client_id"].(string)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	resource := origin + "/api/mcp"
	q := url.Values{"client_id": {client}, "redirect_uri": {"http://127.0.0.1:61000/callback"}, "scope": {scope}, "state": {"st"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "resource": {resource}}

	// Signed out, the consent screen sends the person to sign in, on this
	// site, and back.
	r := httptest.NewRequest("GET", "/api/mcp/oauth/authorize?"+q.Encode(), nil)
	r.Host = host
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	if loc := rec.Header().Get("Location"); rec.Code != 302 || !strings.HasPrefix(loc, "/login?next=%2Fapi%2Fmcp%2Foauth%2Fauthorize") {
		w.t.Fatalf("signed out: %d %q", rec.Code, loc)
	}
	r = httptest.NewRequest("GET", "/api/mcp/oauth/authorize?"+q.Encode(), nil)
	r.Host = host
	r.Header.Set("Cookie", w.cookies[w.owner])
	rec = httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Connect An app") || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "'none'") {
		w.t.Fatalf("the consent screen: %d %s", rec.Code, rec.Body)
	}

	q.Set("decision", "allow")
	rec = form(w, w.cookies[w.owner], "/api/mcp/oauth/authorize", q)
	to, err := url.Parse(rec.Header().Get("Location"))
	if rec.Code != 302 || err != nil || to.Query().Get("state") != "st" {
		w.t.Fatalf("approved: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	code := to.Query().Get("code")
	exchange := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {client},
		"redirect_uri": {"http://127.0.0.1:61000/callback"}, "code_verifier": {verifier}}
	rec = form(w, "", "/api/mcp/oauth/token", exchange)
	var token map[string]any
	json.Unmarshal(rec.Body.Bytes(), &token)
	if rec.Code != 200 || token["access_token"] == nil {
		w.t.Fatalf("exchanged: %d %s", rec.Code, rec.Body)
	}
	// A code answered twice is not a code.
	if again := form(w, "", "/api/mcp/oauth/token", exchange); again.Code != 400 {
		w.t.Fatalf("a code spent twice: %d", again.Code)
	}
	return client, token
}

// rpc is one JSON-RPC call with a bearer token.
func (w *world) rpc(token string, body map[string]any) (*httptest.ResponseRecorder, map[string]any) {
	w.t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "/api/mcp", bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

// tool is a tool's answer, and whether it was an error.
func (w *world) tool(token, name string, args map[string]any) (map[string]any, bool) {
	w.t.Helper()
	_, out := w.rpc(token, map[string]any{"id": 2, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	result, _ := out["result"].(map[string]any)
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		w.t.Fatalf("%s answered %v", name, out)
	}
	var said map[string]any
	json.Unmarshal([]byte(content[0].(map[string]any)["text"].(string)), &said)
	return said, result["isError"] == true
}

func TestOAuthAndItsTokens(t *testing.T) {
	w := newWorld(t)
	_, token := w.signIn("devices:read settings:manage")
	access := token["access_token"].(string)
	if token["scope"] != "devices:read settings:manage" {
		t.Fatalf("scope %v", token["scope"])
	}

	// Refreshing gives a new pair, and the old refresh token is spent.
	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token["refresh_token"].(string)}}
	rec := form(w, "", "/api/mcp/oauth/token", refresh)
	var next map[string]any
	json.Unmarshal(rec.Body.Bytes(), &next)
	if rec.Code != 200 || next["access_token"] == access {
		t.Fatalf("refreshed: %d %s", rec.Code, rec.Body)
	}
	if again := form(w, "", "/api/mcp/oauth/token", refresh); again.Code != 400 {
		t.Fatalf("a refresh token used twice: %d", again.Code)
	}
	if old, _ := w.rpc(access, map[string]any{"id": 1, "method": "initialize"}); old.Code != 401 {
		t.Fatalf("the replaced token: %d", old.Code)
	}

	// Revoked, the Session is what ends: the token stops with it.
	fresh := next["access_token"].(string)
	if rec := form(w, "", "/api/mcp/oauth/revoke", url.Values{"token": {next["refresh_token"].(string)}}); rec.Code != 200 {
		t.Fatalf("revoked: %d", rec.Code)
	}
	if gone, _ := w.rpc(fresh, map[string]any{"id": 1, "method": "initialize"}); gone.Code != 401 || !strings.Contains(gone.Header().Get("WWW-Authenticate"), "resource_metadata=") {
		t.Fatalf("a revoked token: %d %v", gone.Code, gone.Header())
	}
}

func TestAWrongVerifierGetsNothing(t *testing.T) {
	w := newWorld(t)
	reg := w.want(201, "", "", "POST", "/api/mcp/oauth/register", map[string]any{"redirect_uris": []string{"https://app.example/cb"}})
	client := reg["client_id"].(string)
	sum := sha256.Sum256([]byte(verifier))
	v := url.Values{"client_id": {client}, "redirect_uri": {"https://app.example/cb"}, "scope": {"devices:read"}, "decision": {"allow"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
	rec := form(w, w.cookies[w.owner], "/api/mcp/oauth/authorize", v)
	to, _ := url.Parse(rec.Header().Get("Location"))
	bad := form(w, "", "/api/mcp/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {to.Query().Get("code")}, "client_id": {client},
		"redirect_uri": {"https://app.example/cb"}, "code_verifier": {"wrong"}})
	if bad.Code != 400 || !strings.Contains(bad.Body.String(), "code_verifier does not match code_challenge.") {
		t.Fatalf("%d %s", bad.Code, bad.Body)
	}
	// A redirect nobody registered is refused before anything is shown.
	v.Set("redirect_uri", "https://evil.example/cb")
	if rec := form(w, w.cookies[w.owner], "/api/mcp/oauth/authorize", v); rec.Code != 400 {
		t.Fatalf("an unregistered redirect: %d", rec.Code)
	}
}

func TestToolsGoThroughTheRoutes(t *testing.T) {
	w := newWorld(t)
	_, token := w.signIn("devices:read settings:manage")
	access := token["access_token"].(string)

	// Stateless Streamable HTTP: initialize answers with no Mcp-Session-Id,
	// and calls work without one.
	if rec, _ := w.rpc(access, map[string]any{"id": 1, "method": "initialize"}); rec.Code != 200 || rec.Header().Get("Mcp-Session-Id") != "" {
		t.Fatalf("initialize: %d %q", rec.Code, rec.Header().Get("Mcp-Session-Id"))
	}
	if rec, _ := w.rpc(access, map[string]any{"id": 1, "method": "ping"}); rec.Code != 200 {
		t.Fatalf("ping: %d", rec.Code)
	}
	// DELETE is not allowed on the stateless endpoint.
	r := httptest.NewRequest(http.MethodDelete, "/api/mcp", nil)
	r.Header.Set("Authorization", "Bearer "+access)
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	if rec.Code != 405 {
		t.Fatalf("DELETE /api/mcp: %d", rec.Code)
	}

	_, listed := w.rpc(access, map[string]any{"id": 1, "method": "tools/list"})
	tools := listed["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 53 {
		t.Fatalf("%d tools", len(tools))
	}
	// Each is <resource>_<verb>, or connect; a _list, _read and _view are
	// read-only, and a _delete destructive.
	for _, x := range tools {
		tl := x.(map[string]any)
		name := tl["name"].(string)
		hints := tl["annotations"].(map[string]any)
		verb := name[strings.LastIndex(name, "_")+1:]
		if name != "connect" && !slices.Contains([]string{"list", "read", "view", "create", "update", "delete", "type", "run", "use"}, verb) {
			t.Fatalf("tool %s", name)
		}
		if hints["readOnlyHint"] != (verb == "list" || verb == "read" || verb == "view") || hints["destructiveHint"] != (verb == "delete") {
			t.Fatalf("%s hints %v", name, hints)
		}
		if _, there := tl["inputSchema"].(map[string]any)["properties"].(map[string]any)["action"]; there {
			t.Fatalf("%s takes action", name)
		}
	}

	// A tool makes a record as the route does, and it is on the trail by
	// tool and argument names alone.
	made, failed := w.tool(access, "groups_create", map[string]any{"name": "From an agent", "description": "secret words"})
	if failed || made["name"] != "From an agent" {
		t.Fatalf("group: %v", made)
	}
	var payload string
	w.db.QueryRow("SELECT payload FROM audit WHERE path LIKE '%/api/mcp' ORDER BY id DESC LIMIT 1").Scan(&payload)
	if !strings.Contains(payload, `"tool":"groups_create"`) || strings.Contains(payload, "secret words") {
		t.Fatalf("the trail keeps %q", payload)
	}

	// An id is one part of a path, whatever it holds: it never reaches another
	// route.
	for _, id := range []string{"../members/" + w.member, "..", "x/../../members/" + w.member} {
		said, failed := w.tool(access, "groups_delete", map[string]any{"id": id})
		if !failed || said["error"] != "Group not found." {
			t.Fatalf("group %q: %v", id, said)
		}
	}
	var members int
	w.db.QueryRow("SELECT COUNT(*) FROM users").Scan(&members)
	if members != 2 {
		t.Fatalf("%d members left", members)
	}

	// What the token was not lent is refused by name.
	if said, failed := w.tool(access, "policies_update", map[string]any{"id": "pol_x", "agent_commands": "allow"}); !failed || said["error"] != "Insufficient permissions." {
		t.Fatalf("policy: %v", said)
	}
	// Never over MCP.
	if said, failed := w.tool(access, "settings_update", map[string]any{"key": "sign_in", "value": signIn("password")}); !failed || said["error"] != "Cannot change sign_in over MCP." {
		t.Fatalf("settings: %v", said)
	}
	if said, failed := w.tool(access, "settings_update", map[string]any{"key": "two_factor", "value": map[string]any{"method": "off"}}); !failed || said["error"] != "Cannot change two_factor over MCP." {
		t.Fatalf("settings: %v", said)
	}
	if said, failed := w.tool(access, "settings_update", map[string]any{"key": "mail", "value": map[string]any{"host": ""}}); !failed || said["error"] != "Cannot change mail over MCP." {
		t.Fatalf("settings: %v", said)
	}
	if said, failed := w.tool(access, "members_update", map[string]any{"id": w.member, "role": "owner"}); !failed || said["error"] != "Cannot change role to owner over MCP." {
		t.Fatalf("member: %v", said)
	}
	if said, failed := w.tool(access, "settings_list", map[string]any{}); failed || said["retention_limit"] != float64(3650) || said["total"] != float64(6) {
		t.Fatalf("settings: %v", said)
	}
	if said, failed := w.tool(access, "settings_update", map[string]any{"key": "retention_days", "value": 9}); failed {
		t.Fatalf("settings: %v", said)
	}
	if days, _ := w.setting(w.owner, "retention_days"); days != float64(9) {
		t.Fatalf("retention_days reads %v", days)
	}
	// The old names are gone, with no aliases.
	for _, old := range []string{"describe_settings", "list_devices", "group", "member", "settings", "connection", "api_key", "instructions"} {
		if said, failed := w.tool(access, old, map[string]any{}); !failed || said["error"] != "Unknown tool: "+old+"." {
			t.Fatalf("%s is still a tool: %v", old, said)
		}
	}
}

func TestAnAgentOnADevice(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	id, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}
	d.next("policy.set")
	_, token := w.signIn("devices:read devices:run settings:manage")
	access := token["access_token"].(string)

	// Not held, a call is told what to do.
	if said, failed := w.tool(access, "terminal_type", map[string]any{"device": id, "text": "true"}); !failed || !strings.Contains(said["error"].(string), "no connection is held") {
		t.Fatalf("not held: %v", said)
	}
	// Connecting before the instructions are read is refused, and nothing
	// is opened on the Device.
	if said, failed := w.tool(access, "connect", map[string]any{"device": id}); !failed || !strings.Contains(said["error"].(string), "its instructions were not read") {
		t.Fatalf("connect unread: %v", said)
	}
	// The instructions first, minting a handle; stale handles are swept when
	// a new one is made, while live ones stay.
	staleRules, failed := w.tool(access, "instructions_list", map[string]any{"device": id})
	if failed || staleRules["handle"] == nil {
		t.Fatalf("stale instructions: %v", staleRules)
	}
	stale := staleRules["handle"].(string)
	w.exec("UPDATE mcp_sessions SET last_used_at=? WHERE id=?", time.Now().Unix()-2*3600, stale)

	rules, failed := w.tool(access, "instructions_list", map[string]any{"device": id})
	if failed || rules["device_id"] != id || rules["policy"] == nil || rules["handle"] == nil {
		t.Fatalf("instructions: %v", rules)
	}
	handle := rules["handle"].(string)
	var left int
	w.db.QueryRow("SELECT COUNT(*) FROM mcp_sessions WHERE id IN (?,?)", stale, handle).Scan(&left)
	if left != 1 {
		t.Fatalf("%d of the stale and the live handle left", left)
	}
	if said, failed := w.tool(access, "connect", map[string]any{"device": id, "handle": stale}); !failed || !strings.Contains(said["error"].(string), "its instructions were not read") {
		t.Fatalf("connect with swept handle: %v", said)
	}
	var read sql.NullString
	w.db.QueryRow("SELECT instructions_device_id FROM mcp_sessions WHERE id=?", handle).Scan(&read)
	if read.String != id {
		t.Fatalf("the handle read %q", read.String)
	}
	// Another OAuth Session cannot use this handle.
	_, otherToken := w.signIn("devices:read devices:run")
	otherAccess := otherToken["access_token"].(string)
	if said, failed := w.tool(otherAccess, "connect", map[string]any{"device": id, "handle": handle}); !failed || !strings.Contains(said["error"].(string), "its instructions were not read") {
		t.Fatalf("other session connect with handle: %v", said)
	}
	done := make(chan map[string]any, 1)
	go func() {
		said, _ := w.tool(access, "connect", map[string]any{"device": id, "handle": handle})
		done <- said
	}()
	open := d.next("channel.open")
	if open.Params["audience"] != "agent" || open.Params["client"] != "agent" || open.Params["viewer_key"] == nil {
		t.Fatalf("opened with %v", open.Params)
	}
	d.openAgent(open)
	if said := <-done; said["connected"] != true || said["name"] != "desk" || said["device_id"] != id || said["handle"] != handle {
		t.Fatalf("connect: %v", said)
	}
	// Another OAuth Session cannot act on this handle either.
	if said, failed := w.tool(otherAccess, "terminal_type", map[string]any{"device": id, "handle": handle, "text": "true"}); !failed || !strings.Contains(said["error"].(string), "no connection is held") {
		t.Fatalf("other session terminal_type with handle: %v", said)
	}

	// Reading instructions for a second handle does not overwrite or clobber
	// the first handle's instructions or held connection, and refreshing the
	// OAuth token keeps the same handle working.
	otherRules, failed := w.tool(access, "instructions_list", map[string]any{"device": id})
	if failed || otherRules["handle"] == nil || otherRules["handle"] == handle {
		t.Fatalf("second handle: %v", otherRules)
	}
	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token["refresh_token"].(string)}}
	refRec := form(w, "", "/api/mcp/oauth/token", refresh)
	var nextTok map[string]any
	json.Unmarshal(refRec.Body.Bytes(), &nextTok)
	if refRec.Code != 200 || nextTok["access_token"] == nil {
		t.Fatalf("refresh: %d %s", refRec.Code, refRec.Body)
	}
	access = nextTok["access_token"].(string)

	// A call is one ask on the channel, answered as it came. A channel the
	// Device no longer has is the hold gone.
	go func() {
		said, _ := w.tool(access, "terminal_type", map[string]any{"device": id, "handle": handle, "text": "uptime"})
		done <- said
	}()
	ask := d.nextAsk()
	if ask.Params["method"] != "terminal.type" || ask.Params["channel_id"] != open.Params["channel_id"] {
		t.Fatalf("asked %v", ask.Params)
	}
	d.answerAsk(ask, map[string]any{"typed": true})
	if said := <-done; said["typed"] != true {
		t.Fatalf("type: %v", said)
	}
	if ask.Params["params"].(map[string]any)["enter"] != true {
		t.Fatalf("text alone without Return: %v", ask.Params["params"])
	}
	// A key is how Ctrl+C arrives, with no Return after it unless asked.
	go func() {
		said, _ := w.tool(access, "terminal_type", map[string]any{"device": id, "handle": handle, "key": "ctrl+c"})
		done <- said
	}()
	ask = d.nextAsk()
	if p := ask.Params["params"].(map[string]any); p["key"] != "ctrl+c" || p["text"] != "" || p["enter"] != false {
		t.Fatalf("key asked as %v", p)
	}
	d.answerAsk(ask, map[string]any{"typed": true})
	<-done
	if said, _ := w.tool(access, "terminal_type", map[string]any{"device": id, "handle": handle}); !strings.Contains(serverText(said["error"]), "text or key is required.") {
		t.Fatalf("neither text nor key: %v", said)
	}
	go func() {
		said, _ := w.tool(access, "terminal_type", map[string]any{"device": id, "handle": handle, "text": "uptime"})
		done <- said
	}()
	ask = d.nextAsk()
	d.say(map[string]any{"jsonrpc": "2.0", "id": *ask.ID, "error": map[string]any{"code": 1, "message": "No such channel.", "reason": "no_such_channel"}})
	if said := <-done; !strings.Contains(serverText(said["error"]), "ten minutes unused") {
		t.Fatalf("a channel gone: %v", said)
	}
	var held any
	w.db.QueryRow("SELECT held_device_id FROM mcp_sessions WHERE id=?", handle).Scan(&held)
	if held != nil {
		t.Fatalf("the hold is still %v", held)
	}

	// An instruction changing throws the agent out of its hold, and connect
	// refuses until they are read again.
	go func() {
		said, _ := w.tool(access, "connect", map[string]any{"device": id, "handle": handle})
		done <- said
	}()
	open = d.next("channel.open")
	d.openAgent(open)
	<-done
	w.want(204, "", w.owner, "PATCH", w.path("/instructions/settings"), map[string]any{"agent_instruction": "Ask first."})
	// The settings as read by the next call carry the new instruction.
	if said, failed := w.tool(access, "terminal_type", map[string]any{"device": id, "handle": handle, "text": "true"}); !failed || !strings.Contains(said["error"].(string), "its instructions changed") {
		t.Fatalf("after an instruction changed: %v", said)
	}
	if said, failed := w.tool(access, "connect", map[string]any{"device": id, "handle": handle}); !failed || !strings.Contains(said["error"].(string), "its instructions changed") {
		t.Fatalf("connect after an instruction changed: %v", said)
	}
	// Read over an hour ago is read no longer.
	freshRules, _ := w.tool(access, "instructions_list", map[string]any{"device": id})
	freshHandle := freshRules["handle"].(string)
	w.db.Exec("UPDATE mcp_sessions SET instructions_at=instructions_at-3601 WHERE id=?", freshHandle)
	if said, failed := w.tool(access, "connect", map[string]any{"device": id, "handle": freshHandle}); !failed || !strings.Contains(said["error"].(string), "over an hour ago") {
		t.Fatalf("connect on old instructions: %v", said)
	}
}

// An agent connects to a Jump Device as a person does: by name or id, on a
// channel its Jump Server opens and holds to the Jump Device's own Policy.
// Its sign-in passes through as one ask, and the audit keeps only that it
// was sent, never the password.
func TestAnAgentOnAJumpDevice(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	jumpServer, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, jumpServer, key)
	if err != nil {
		t.Fatal(err)
	}
	d.next("policy.set")
	var policy string
	w.db.QueryRow("SELECT policy_id FROM devices WHERE id=?", jumpServer).Scan(&policy)
	w.want(204, "", w.owner, "PATCH", w.path("/policies/"+policy), map[string]any{"jump_server": "allow"})
	d.next("policy.set")
	id := w.want(201, "", w.owner, "POST", w.path("/devices"), map[string]any{"name": "switch", "jump_server_id": jumpServer, "address": "10.0.0.5", "protocol": "ssh"})["id"].(string)
	d.next("jump_devices.set")
	// Its Jump Server says the port answers.
	connection := w.firstConnection(w.owner, id)["id"].(string)
	w.db.Exec("UPDATE device_connections SET online_since=?, offline_since=NULL WHERE id=?", time.Now().Unix(), connection)

	_, token := w.signIn("devices:read devices:run")
	access := token["access_token"].(string)
	rules, failed := w.tool(access, "instructions_list", map[string]any{"device": "switch"})
	if failed || rules["handle"] == nil {
		t.Fatalf("instructions not read: %v", rules)
	}
	handle := rules["handle"].(string)
	done := make(chan map[string]any, 1)
	go func() {
		said, _ := w.tool(access, "connect", map[string]any{"device": "switch", "handle": handle})
		done <- said
	}()
	open := d.next("channel.open")
	if open.Params["jump_device"] != connection || open.Params["audience"] != "agent" {
		t.Fatalf("opened with %v", open.Params)
	}
	d.openAgent(open)
	if said := <-done; said["connected"] != true || said["device_id"] != id {
		t.Fatalf("connect: %v", said)
	}

	if said, failed := w.tool(access, "sign_in_create", map[string]any{"device": "switch", "handle": handle, "user": "admin"}); !failed || !strings.Contains(serverText(said["error"]), "password or key is required.") {
		t.Fatalf("no password: %v", said)
	}
	go func() {
		said, _ := w.tool(access, "sign_in_create", map[string]any{"device": "switch", "handle": handle, "user": "admin", "password": "hunter2"})
		done <- said
	}()
	ask := d.nextAsk()
	if p := ask.Params["params"].(map[string]any); ask.Params["method"] != "sign_in.create" || ask.Params["channel_id"] != open.Params["channel_id"] || p["user"] != "admin" || p["password"] != "hunter2" {
		t.Fatalf("asked %v", ask.Params)
	}
	d.answerAsk(ask, map[string]any{"signed_in": true})
	if said := <-done; said["signed_in"] != true {
		t.Fatalf("sign in: %v", said)
	}
	var kept int
	w.db.QueryRow("SELECT COUNT(*) FROM audit WHERE payload LIKE '%hunter2%'").Scan(&kept)
	if kept != 0 {
		t.Fatal("the password is in the audit")
	}

	go func() {
		said, _ := w.tool(access, "terminal_type", map[string]any{"device": id, "handle": handle, "text": "show version"})
		done <- said
	}()
	ask = d.nextAsk()
	if ask.Params["method"] != "terminal.type" || ask.Params["channel_id"] != open.Params["channel_id"] {
		t.Fatalf("asked %v", ask.Params)
	}
	d.answerAsk(ask, map[string]any{"typed": true})
	if said := <-done; said["typed"] != true {
		t.Fatalf("type: %v", said)
	}
}

func serverText(v any) string {
	s, _ := v.(string)
	return s
}

func TestAConnectOutlastsItsCaller(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	id, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}
	d.next("policy.set")
	_, token := w.signIn("devices:read devices:run settings:manage")
	access := token["access_token"].(string)

	// The client gives up while the person at the computer is being asked.
	rules, _ := w.tool(access, "instructions_list", map[string]any{"device": id})
	handle := rules["handle"].(string)
	body, _ := json.Marshal(map[string]any{"id": 2, "method": "tools/call", "params": map[string]any{"name": "connect", "arguments": map[string]any{"device": id, "handle": handle}}})
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest("POST", "/api/mcp", bytes.NewReader(body)).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer "+access)
	done := make(chan struct{})
	go func() {
		w.h.ServeHTTP(httptest.NewRecorder(), r)
		close(done)
	}()
	open := d.next("channel.open")
	cancel()
	d.openAgent(open)
	<-done

	// The person said Allow: the channel is on the handle, and revoking the
	// agent closes it at once.
	var held sql.NullString
	w.db.QueryRow("SELECT held_channel_id FROM mcp_sessions WHERE id=?", handle).Scan(&held)
	if held.String != open.Params["channel_id"] {
		t.Fatalf("the handle holds %q, the Device opened %v", held.String, open.Params["channel_id"])
	}
	form(w, "", "/api/mcp/oauth/revoke", url.Values{"token": {access}})
	if c := d.next("channel.close"); c.Params["channel_id"] != open.Params["channel_id"] {
		t.Fatalf("the Device was told %+v", c)
	}
}

// devices_create, devices_install_create and members_sessions_delete are their
// routes: what each answers is what the route answers, and each change is on
// the trail.
func TestToolsForTheirRoutes(t *testing.T) {
	w := newWorld(t)
	_, token := w.signIn("devices:read settings:manage")
	access := token["access_token"].(string)

	if said, failed := w.tool(access, "devices_create", map[string]any{"name": "x", "jump_server_id": "mch_none", "address": "10.0.0.5", "protocol": "gopher"}); !failed || said["error"] != "protocol must be one of ssh, http, https or rdp." {
		t.Fatalf("devices_create: %v", said)
	}
	if said, failed := w.tool(access, "devices_install_create", map[string]any{"device": "no-such-device"}); !failed || said["error"] != "Device not found." {
		t.Fatalf("devices_install_create: %v", said)
	}

	// The member signed in from a browser is signed out of it.
	w.want(200, "", w.member, "GET", "/api/me", nil)
	if said, failed := w.tool(access, "members_sessions_delete", map[string]any{"id": w.member}); failed {
		t.Fatalf("members_sessions_delete: %v", said)
	}
	w.want(401, "", w.member, "GET", "/api/me", nil)
	var payload string
	w.db.QueryRow("SELECT payload FROM audit WHERE path LIKE '%/api/mcp' ORDER BY id DESC LIMIT 1").Scan(&payload)
	if !strings.Contains(payload, `"tool":"members_sessions_delete"`) {
		t.Fatalf("the trail keeps %q", payload)
	}
}
