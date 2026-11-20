package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
)

// Every request goes through one client, so connections to the app server are
// reused by checks running at once. A scratch app server's certificate is
// self-signed, so any certificate is taken.
var web = &http.Client{
	Timeout:   60 * time.Second,
	Transport: &http.Transport{MaxIdleConnsPerHost: 64, IdleConnTimeout: 90 * time.Second, TLSClientConfig: ws.AnyCertificate},
}

// noFollow is the same client, answering a redirect rather than following it.
var noFollow = &http.Client{
	Timeout:       60 * time.Second,
	Transport:     web.Transport,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// upgrades asks for a socket on a connection of its own, as a browser does. A
// socket's upgrade sent on a connection kept from other requests comes back
// through a Cloudflare tunnel as a 502 or an empty 403 when many run at once.
var upgrades = &http.Client{
	Timeout:       60 * time.Second,
	Transport:     &http.Transport{DisableKeepAlives: true, TLSClientConfig: ws.AnyCertificate},
	CheckRedirect: noFollow.CheckRedirect,
}

// server is the app server the run is against, with no trailing slash.
var server string

// caller is one credential: a person's cookie, or a bearer token (an API key
// or an agent's), always sent from the app server's own origin.
type caller struct {
	who    string
	cookie string
	bearer string
	// The chat window an agent's calls come from: each is its own MCP session,
	// holding its own Device.
	window string
}

// inWindow is the same agent in another chat window.
func (c caller) inWindow(name string) caller {
	c.window = name
	return c
}

var nobody = caller{who: "nobody"}

// answer is a response, read whole.
type answer struct {
	status int
	body   map[string]any
	raw    []byte
	header http.Header
}

func (a answer) said() string { s, _ := a.body["error"].(string); return s }

// do is one request as this caller. body is sent as JSON unless it is already
// bytes or a string. headers are name, value pairs; an empty value removes one.
func (c caller) do(method, path string, body any, headers ...string) (answer, error) {
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		reader = bytes.NewReader(b)
	case string:
		reader = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		reader = bytes.NewReader(j)
	}
	req, err := http.NewRequest(method, server+path, reader)
	if err != nil {
		return answer{}, err
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	req.Header.Set("Origin", server)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i+1] == "" {
			req.Header.Del(headers[i])
		} else {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	client := noFollow
	if strings.EqualFold(req.Header.Get("Upgrade"), "websocket") {
		client = upgrades
	}
	res, err := client.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	json.Unmarshal(raw, &out)
	return answer{status: res.StatusCode, body: out, raw: raw, header: res.Header}, nil
}

// want is a request that must answer this status, answering its body.
func (c caller) want(status int, method, path string, body any) (map[string]any, error) {
	a, err := c.do(method, path, body)
	if err != nil {
		return nil, err
	}
	if a.status != status {
		return a.body, fmt.Errorf("%s %s as %s answered %d, wanted %d: %s", method, path, c.who, a.status, status, a.said())
	}
	return a.body, nil
}

// refused is a request that must be refused with this status and these words.
func (c caller) refused(status int, words, method, path string, body any) error {
	a, err := c.do(method, path, body)
	if err != nil {
		return err
	}
	if a.status != status || a.said() != words {
		return fmt.Errorf("%s %s as %s answered %d %q, wanted %d %q", method, path, c.who, a.status, a.said(), status, words)
	}
	return nil
}

// list is a list route's rows.
func (c caller) list(path, key string) ([]map[string]any, error) {
	out, err := c.want(200, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	raw, ok := out[key].([]any)
	if !ok {
		return nil, fmt.Errorf("GET %s has no %s list", path, key)
	}
	rows := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if m, ok := r.(map[string]any); ok {
			rows = append(rows, m)
		}
	}
	return rows, nil
}

// lower is n random lower-case letters and digits, for names and markers.
func lower(n int) string {
	const set = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	rand.Read(b)
	for i := range b {
		b[i] = set[int(b[i])%len(set)]
	}
	return string(b)
}

func secret() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// ---- signing in ----

// account is the run's signed-in state: the member's browser Session, the
// agent signed in through OAuth on their behalf, and what the run made that
// has to be taken away at the end.
type account struct {
	person caller
	email  string
	userID string
	role   string
	// The agent, its OAuth client and its token, made once and shared.
	agentOnce sync.Once
	agent     caller
	agentErr  error
	// Cleanups, run last first at the end, pass or fail.
	mu       sync.Mutex
	cleanups []func()
}

// later adds a cleanup to the end of the run.
func (a *account) later(f func()) {
	a.mu.Lock()
	a.cleanups = append(a.cleanups, f)
	a.mu.Unlock()
}

// signOut runs the cleanups and ends the browser Session.
func (a *account) signOut() {
	a.mu.Lock()
	list := a.cleanups
	a.cleanups = nil
	a.mu.Unlock()
	for i := len(list) - 1; i >= 0; i-- {
		list[i]()
	}
	if a.person.cookie != "" {
		a.person.do("DELETE", "/api/sessions/current", nil)
		a.person.cookie = ""
	}
}

// deleteDevice deletes a Device the run made, confirmed with its name as the
// dialog does. One already gone is no error.
func (a *account) deleteDevice(id string) error {
	rows, err := a.person.list("/api/devices?id="+id, "devices")
	if err != nil || len(rows) == 0 {
		return err
	}
	_, err = a.person.want(204, "DELETE", "/api/devices/"+id, map[string]any{"confirm": rows[0]["name"]})
	return err
}

// signIn signs in with an address and password, as the sign-in page does.
// An account that is asked for a second factor is not one the run can use.
func signIn(email, password string) (*account, error) {
	a, err := nobody.do("POST", "/api/sessions", map[string]any{"email": email, "password": password})
	if err != nil {
		return nil, err
	}
	if a.status != 200 {
		return nil, fmt.Errorf("signing in as %s answered %d: %s", email, a.status, a.said())
	}
	if next, _ := a.body["next"].(string); next != "" {
		return nil, skip("signing in as " + email + " asks for " + next + ": the run needs an account with no second factor")
	}
	token := ""
	for _, c := range a.header.Values("Set-Cookie") {
		if v, ok := strings.CutPrefix(c, "vs_session="); ok {
			token, _, _ = strings.Cut(v, ";")
		}
	}
	if token == "" {
		return nil, errors.New("signing in set no vs_session cookie")
	}
	acc := &account{person: caller{who: email, cookie: "vs_session=" + token}, email: email}
	me, err := acc.person.want(200, "GET", "/api/me", nil)
	if err != nil {
		return nil, err
	}
	acc.userID, _ = me["user_id"].(string)
	if acc.userID == "" {
		acc.userID, _ = me["id"].(string)
	}
	acc.role, _ = me["role"].(string)
	return acc, nil
}

// redirectURI is where the run's OAuth client says it listens. Nothing does:
// the code is read off the redirect itself.
const redirectURI = "http://127.0.0.1:53999/callback"

// agentOf is an agent signed in through OAuth as an MCP client is: a client
// registered, the consent screen answered by the person's Session, and the
// code exchanged with its PKCE verifier. Made once a run; its Session is ended
// at the end.
func (a *account) agentOf() (caller, error) {
	a.agentOnce.Do(func() {
		a.agent, a.agentErr = a.oauth()
	})
	return a.agent, a.agentErr
}

func (a *account) oauth() (caller, error) {
	made, err := nobody.want(201, "POST", "/api/mcp/oauth/register", map[string]any{"client_name": "smoke", "redirect_uris": []string{redirectURI}})
	if err != nil {
		return caller{}, err
	}
	client, _ := made["client_id"].(string)
	clientSecret, _ := made["client_secret"].(string)
	verifier := secret()
	sum := sha256.Sum256([]byte(verifier))
	state := lower(12)
	form := url.Values{
		"client_id": {client}, "redirect_uri": {redirectURI}, "response_type": {"code"},
		"scope": {"devices:read devices:run settings:manage"}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"resource": {server + "/api/mcp"}, "decision": {"allow"},
	}
	approved, err := a.person.do("POST", "/api/mcp/oauth/authorize", form.Encode(), "Content-Type", "application/x-www-form-urlencoded")
	if err != nil {
		return caller{}, err
	}
	back, err := url.Parse(approved.header.Get("Location"))
	if approved.status != 302 || err != nil || back.Query().Get("code") == "" {
		return caller{}, fmt.Errorf("the consent answered %d to %q: %s", approved.status, approved.header.Get("Location"), approved.said())
	}
	if back.Query().Get("state") != state {
		return caller{}, fmt.Errorf("the consent's redirect carries state %q, sent %q", back.Query().Get("state"), state)
	}
	exchange := url.Values{"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")}, "client_id": {client},
		"client_secret": {clientSecret}, "redirect_uri": {redirectURI}, "code_verifier": {verifier}}
	tokens, err := nobody.do("POST", "/api/mcp/oauth/token", exchange.Encode(), "Content-Type", "application/x-www-form-urlencoded")
	if err != nil {
		return caller{}, err
	}
	access, _ := tokens.body["access_token"].(string)
	if tokens.status != 200 || access == "" {
		return caller{}, fmt.Errorf("the token exchange answered %d: %s", tokens.status, tokens.said())
	}
	agent := caller{who: "agent", bearer: access}
	a.later(func() {
		nobody.do("POST", "/api/mcp/oauth/revoke", url.Values{"token": {access}, "client_id": {client}}.Encode(),
			"Content-Type", "application/x-www-form-urlencoded")
	})
	return agent, nil
}

// apiKey makes an API key for the person and answers it, revoked at the end.
func (a *account) apiKey(name string) (caller, string, error) {
	made, err := a.person.want(201, "POST", "/api/sessions", map[string]any{"kind": "api_key", "name": name})
	if err != nil {
		return caller{}, "", err
	}
	key, _ := made["key"].(string)
	id, _ := made["id"].(string)
	if key == "" || id == "" {
		return caller{}, "", fmt.Errorf("the key answered %v", made)
	}
	a.later(func() { a.person.do("DELETE", "/api/sessions/"+id, nil) })
	return caller{who: "api key", bearer: key}, id, nil
}

// ---- MCP over HTTP ----

var rpcID atomic.Int64

// mcpSessions is the MCP session each agent token is on, made by initialize
// on its first call.
var mcpSessions sync.Map

// rpc is one JSON-RPC call to the agent endpoint.
func (c caller) rpc(method string, params any) (answer, error) {
	key := c.bearer + "\x00" + c.window
	id, ok := mcpSessions.Load(key)
	if !ok {
		a, err := c.do("POST", "/api/mcp", map[string]any{"jsonrpc": "2.0", "id": rpcID.Add(1), "method": "initialize",
			"params": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "smoke", "version": "1"}}})
		if err != nil || a.status != 200 {
			return a, err
		}
		got := a.header.Get("Mcp-Session-Id")
		if got == "" {
			return a, errors.New("initialize named no Mcp-Session-Id")
		}
		id, _ = mcpSessions.LoadOrStore(key, got)
	}
	call := map[string]any{"jsonrpc": "2.0", "id": rpcID.Add(1), "method": method}
	if params != nil {
		call["params"] = params
	}
	return c.do("POST", "/api/mcp", call, "Mcp-Session-Id", id.(string))
}

// toolRefusal is a tool's refusal, in its words.
type toolRefusal string

func (t toolRefusal) Error() string { return string(t) }

// tool calls one tool. An image answer reads {"image": true}; a refusal is a
// toolRefusal carrying its words.
func (c caller) tool(name string, args map[string]any) (map[string]any, error) {
	if args == nil {
		args = map[string]any{}
	}
	a, err := c.rpc("tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return nil, err
	}
	if a.status != 200 {
		return nil, fmt.Errorf("%s answered %d: %s", name, a.status, a.said())
	}
	var envelope struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(a.raw, &envelope); err != nil || len(envelope.Result.Content) == 0 {
		return nil, fmt.Errorf("%s answered %.200s", name, a.raw)
	}
	first := envelope.Result.Content[0]
	if first.Type == "image" {
		return map[string]any{"image": true}, nil
	}
	out := map[string]any{}
	if json.Unmarshal([]byte(first.Text), &out) != nil {
		out["text"] = first.Text
	}
	if envelope.Result.IsError {
		said, _ := out["error"].(string)
		return out, toolRefusal(said)
	}
	return out, nil
}
