// Package mcp is /api/mcp: the tools an agent calls. Every one of
// them travels through this one POST as JSON-RPC, over a bearer token.
//
// An agent may do what the person whose token it holds may do in the web app,
// and no more: every tool goes through the web app's own routes (via) or the
// same checks they make, so the member's role, Segments and Devices bound an
// agent exactly as they bound the person. The token's scopes and the
// Policy's agent rules narrow it further. What is never done over MCP:
// transferring ownership, and how the app server is signed into.
package routes

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// Args are a tool's arguments.
type Args = common.Body

// Routes is the agent endpoint.
type MCP struct {
	DB      *sql.DB
	Hub     *common.Hub
	Connect *Connect
	// Mux is the app server's own routes, which a tool calls as the web app does.
	Mux http.Handler
	Log *slog.Logger
}

// Register adds the route.
func (m *MCP) Register(handle common.Handle) {
	handle("/api/mcp", m.serve)
}

func (m *MCP) serve(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return common.NotAllowed()
	}
	ctx := r.Context()
	call := common.From(ctx)

	// Every method, not only the ones that act: what tells the two surfaces
	// apart is the credential, never which method was named. A refusal says
	// where sign-in starts (RFC 9728).
	c, err := common.RequireToken(ctx, m.DB, r, "agent")
	if e, ok := common.As(err); ok && e.Status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+ResourceMetadata(r)+`"`)
		common.WriteError(w, e)
		return nil
	}
	if err != nil {
		return err
	}

	// Read only now, for a caller already known.
	if call.ReadBody != nil {
		if _, err := call.ReadBody(); err != nil {
			return err
		}
	}
	b, err := common.ParseObject(call.Body)
	if err != nil {
		return err
	}
	method, isText := b["method"].(string)
	if b.Has("method") && !isText {
		return common.MustBe("Request body", "a JSON object")
	}
	reply := func(result any) error {
		return common.JSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": b["id"], "result": result})
	}

	// Stateless Streamable HTTP: no Mcp-Session-Id header. Each chat carries
	// the handle instructions_list answers as a tool argument instead, so
	// calls from one chat work even when a client does not pin a transport
	// session.
	if method == "initialize" {
		return reply(map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "ViewScale", "version": common.Version}})
	}
	switch {
	case method == "tools/list":
		return reply(map[string]any{"tools": toolList()})
	// A notification is answered with nothing, and anything else unknown with
	// a JSON-RPC error carrying the call's id: a client waits on that id, and
	// a bare HTTP refusal left it waiting.
	case strings.HasPrefix(method, "notifications/"):
		w.WriteHeader(http.StatusAccepted)
		return nil
	case method == "ping":
		return reply(map[string]any{})
	case method != "tools/call":
		return common.JSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": b["id"], "error": map[string]any{"code": -32601, "message": "Unknown method: " + method + "."}})
	}

	params, _ := b["params"].(map[string]any)
	name := mcpText(params["name"])
	a, _ := params["arguments"].(map[string]any)
	if a == nil {
		a = Args{}
	}
	// A person's commands, chat, files and screen travel sealed and leave no
	// trail row; an agent's travel in the clear and leave none either, and a
	// read leaves none. What is recorded here is changing a record; taking up
	// a Device is the connect gate's row.
	call.Unrecorded = !recordedTool(name)

	t := &turn{m: m, ctx: ctx, req: r, c: c}
	out, err := t.tool(name, a)
	// Everything a call can be refused for is answered the way a tool answers,
	// for the same reason.
	if err != nil {
		e, ok := common.As(err)
		if !ok {
			// Its error, never the arguments, which can hold a password.
			m.Log.Error("mcp", "tool", name, "err", err)
			e = common.ErrInternal.(*common.Error)
		}
		said, _ := common.Marshal(map[string]string{"error": e.Message})
		return reply(map[string]any{"content": []any{map[string]any{"type": "text", "text": string(said)}}, "isError": true})
	}
	// Every answer is JSON except screen_view, which answers with an image.
	if o, ok := out.(Args); ok && o.Has("image") {
		return reply(map[string]any{"content": []any{map[string]any{"type": "image", "data": o["image"], "mimeType": "image/jpeg"}}})
	}
	said, err := common.Marshal(out)
	if err != nil {
		return err
	}
	return reply(map[string]any{"content": []any{map[string]any{"type": "text", "text": string(said)}}})
}

// windowOf is a row of mcp_sessions as the Window it is.
func windowOf(s *data.MCPSession) *Window {
	return &Window{ID: s.ID, SessionID: s.SessionID, HeldDevice: s.HeldDevice, HeldChannel: s.HeldChannel, HeldConnection: s.HeldConnection,
		InstructionsDevice: s.InstructionsDevice, InstructionsHash: s.InstructionsHash, InstructionsAt: s.InstructionsAt, LastUsedAt: s.LastUsedAt}
}

// turn is one tool call: who made it, in which window.
type turn struct {
	m   *MCP
	ctx context.Context
	req *http.Request
	c   *common.Caller
	w   *Window
}

func (t *turn) tool(name string, a Args) (any, error) {
	tl := tools[name]
	if tl == nil {
		return nil, common.Unknown("tool", name)
	}
	scopes := tl.needs(a)
	if err := t.c.NeedScope(scopes...); err != nil {
		return nil, err
	}
	if err := tl.check(a); err != nil {
		return nil, err
	}

	var m *common.Row
	// Connecting is coming in, and the connect gate finds the Device for that
	// itself.
	comingIn := name == "connect"
	if comingIn || tl.held {
		if handle := mcpText(a["handle"]); handle != "" {
			x, err := data.MCPSessionOf(t.ctx, t.m.DB, handle, t.c.Session.ID)
			if err != nil {
				return nil, err
			}
			if x != nil {
				t.w = windowOf(x)
				// Moved forward lazily, as a Session's is: the sweep measures
				// idle by the hour, so a write a call would buy nothing.
				if t.w.LastUsedAt < common.Now()-300 {
					if err := data.MCPSessionUsed(t.ctx, t.m.DB, t.w.ID, common.Now()); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	// instructions_list names a Device or lists every record.
	if tl.named() && !comingIn && a.Has("device") {
		var err error
		if m, err = t.c.DeviceNamed(t.ctx, t.m.DB, mcpText(a["device"])); err != nil {
			return nil, err
		}
	}
	if tl.held && m != nil {
		id, _ := m.String("id")
		why, err := t.heldOn(tl, m, id)
		if err != nil {
			return nil, err
		}
		if why != "" {
			return nil, notConnected(m, why)
		}
	}
	return tl.run(t, a, m)
}

// heldOn is why the handle does not hold the Device, or "". A call that only
// reads what an earlier one started needs the Device connect bound and
// nothing re-read; one that acts is held to the rules as they stand.
func (t *turn) heldOn(tl *tool, m *common.Row, id string) (string, error) {
	if t.w == nil {
		return "no connection is held", nil
	}
	if tl.reads {
		switch {
		case t.w.HeldDevice.String == id:
			return "", nil
		case t.w.HeldDevice.Valid:
			return "another Device is held", nil
		}
		return "no connection is held", nil
	}
	_, hash, err := t.m.Connect.RulesOf(t.ctx, m, t.c.Settings)
	if err != nil {
		return "", err
	}
	return t.m.Connect.Holds(t.ctx, t.w, id, hash)
}

// notConnected is a call on a Device the agent is not connected to, refused
// with why and what to call.
func notConnected(m *common.Row, why string) error {
	name, _ := m.String("name")
	return NotConnected(name, why)
}

// ask is one ask on the held channel, and the Device's answer to it. The
// channel is opened by connect and by nothing else: a hold with no channel,
// the Device having been offline when it was agreed, is refused until the
// agent connects again. An agent holds no key, so what is asked passes here
// in the clear. A channel the Device no longer has is the connection gone:
// the hold goes with it.
func (t *turn) ask(m *common.Row, method string, params map[string]any) (Args, error) {
	if !tried(connectionNamed(m, t.w.HeldConnection.String)) {
		return nil, common.ErrOffline
	}
	if !t.w.HeldChannel.Valid {
		return nil, notConnected(m, "no channel is open")
	}
	out, err := t.m.Hub.AgentAsk(t.ctx, t.w.HeldChannel.String, method, params)
	if e, ok := common.As(err); ok && e.Reason == "no_such_channel" {
		if err := t.m.Connect.LetHoldGo(t.ctx, t.w); err != nil {
			return nil, err
		}
		return nil, notConnected(m, "the connection went ten minutes unused, or the Device restarted")
	}
	return out, err
}

// levelOf is what one Policy setting says for one audience. No Policy, a
// setting the audience does not have, or a value with no name is disabled.
func levelOf(p *common.Row, audience, what string) string {
	if p != nil {
		if v, _ := p.String(audience + "_" + what); slices.Contains(common.PolicyLevels, v) {
			return v
		}
	}
	return "disabled"
}

// policyOf is a Device's Policy row, or nil for a Device with none.
func (t *turn) policyOf(m *common.Row) (*common.Row, error) {
	id, _ := m.String("policy_id")
	if id == "" {
		return nil, nil
	}
	return data.MCPPolicy(t.ctx, t.m.DB, id)
}

// agentMay is what the Device's Policy lets an agent do, read once, and each
// refusal in the one sentence it is said in. Only off is refused here: prompt
// is the Device's to ask, at the computer. The Device checks again.
func (t *turn) agentMay(m *common.Row, need string) error {
	p, err := t.policyOf(m)
	if err != nil {
		return err
	}
	if need == "elevate" || need == "credentials" {
		level := levelOf(p, "agent", "elevate")
		if level == "disabled" {
			return common.PolicyForbids("agent_elevate", "disabled")
		}
		if need == "credentials" && level != "allow" {
			return common.PolicyForbids("agent_elevate", "prompt")
		}
		return nil
	}
	setting := map[string]string{"view": "screen_view", "control": "screen_control"}[need]
	if setting == "" {
		setting = need
	}
	if levelOf(p, "agent", setting) == "disabled" {
		return common.PolicyForbids("agent_"+setting, "disabled")
	}
	return nil
}

// reply is what a route answered, kept for the tool that called it.
type reply struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (r *reply) Header() http.Header { return r.header }
func (r *reply) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
}
func (r *reply) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.body.Write(b)
}

// seg is an id as one part of a path, whatever it holds: an agent's words
// never reach another route by way of a slash or two dots.
func seg(id string) string { return strings.ReplaceAll(url.PathEscape(id), ".", "%2E") }

// via is one of the web app's own routes, called with the caller this token
// already proved. The route does the role check and the
// write. A read carries its arguments as the query, a write as the body.
func (t *turn) via(method, path string, a Args) (Args, error) {
	return t.route(method, "/api"+path, a)
}

func (t *turn) route(method, target string, a Args) (Args, error) {
	u, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	sub := &common.Call{Method: method, Path: u.EscapedPath(), IP: common.From(t.ctx).IP}
	if method == http.MethodGet {
		q := u.Query()
		for k, v := range a {
			if v != nil && k != "device" {
				q.Set(k, mcpText(v))
			}
		}
		u.RawQuery = q.Encode()
	} else {
		body, err := common.Marshal(a)
		if err != nil {
			return nil, err
		}
		sub.Body = string(body)
	}
	req, err := http.NewRequestWithContext(common.APIWith(common.WithCaller(t.ctx, t.c), sub), method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	res := &reply{header: http.Header{}}
	t.m.Mux.ServeHTTP(res, req)
	if res.status == http.StatusNoContent {
		return Args{"ok": true}, nil
	}
	out := Args{}
	dec := json.NewDecoder(&res.body)
	dec.UseNumber()
	decodeErr := dec.Decode(&out)
	if res.status >= 400 {
		said, _ := out["error"].(string)
		if said == "" {
			said = common.ErrInternal.Error()
		}
		return nil, common.Fail(res.status, said)
	}
	return out, decodeErr
}

// rowsOf are the rows a route answered under key.
func rowsOf(a Args, key string) []Args {
	raw, _ := a[key].([]any)
	out := make([]Args, 0, len(raw))
	for _, v := range raw {
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// text is a value as JavaScript's String writes the ones an argument holds.
func mcpText(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case json.Number:
		return v.String()
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	}
	return fmt.Sprint(v)
}

// only are the fields a tool hands its route, as they were sent: one the tool
// does not take never reaches the route.
func mcpOnly(a Args, fields []string) Args {
	out := Args{}
	for _, f := range fields {
		if a.Has(f) {
			out[f] = a[f]
		}
	}
	return out
}

// idsOf are ids, as a list or as one string of them, separated by commas or
// spaces.
func idsOf(v any) []string {
	var parts []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			parts = append(parts, mcpText(x))
		}
	} else {
		parts = strings.FieldsFunc(mcpText(v), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
	}
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// setOf is a set written the way the web app's Save writes it, each row
// through its route, so each is the route's to refuse. Taken off first, so a
// set swapped at a cap is not refused on the way. had is the set as it
// stands, and pathOf is where one is added and taken away.
func (t *turn) setOf(had []string, want any, pathOf func(id string) string) error {
	wanted := idsOf(want)
	for _, x := range had {
		if !slices.Contains(wanted, x) {
			if _, err := t.via(http.MethodDelete, pathOf(x), Args{}); err != nil {
				return err
			}
		}
	}
	for _, x := range wanted {
		if !slices.Contains(had, x) {
			if _, err := t.via(http.MethodPost, pathOf(x), Args{}); err != nil {
				return err
			}
		}
	}
	return nil
}

// Sweep takes away up to a thousand MCP handles unused for an hour, whose
// hold and instructions have lapsed by then anyway: each one's channel is
// closed and its row goes. It runs on every instructions_list for a Device, so
// old handles are cleared as new ones are made, with no job of its own.
func (m *MCP) Sweep(ctx context.Context) {
	t := common.Now() - HoldLife
	idle, err := data.MCPSessionsIdle(ctx, m.DB, t)
	if err != nil {
		m.Log.Error("mcp sessions not swept", "err", err)
		return
	}
	for _, s := range idle {
		w := windowOf(s)
		m.Connect.CloseHeld(w)
		if err := data.MCPSessionDelete(ctx, m.DB, w.ID); err != nil {
			m.Log.Error("mcp session not swept", "err", err)
		}
	}
}

const (
	// reconnectWindow is how lately a Device went offline for it to be
	// probably reconnecting, and reconnectWait how long connect waits for it
	// once.
	reconnectWindow = 10
	reconnectWait   = 3 * time.Second
)

// arg is one argument of a tool. A type ending in [] is a list of that type.
type arg struct {
	name, kind, desc string
	required         bool
}

func s(name, desc string) arg    { return arg{name, "string", desc, false} }
func must(name, desc string) arg { return arg{name, "string", desc, true} }
func b(name, desc string) arg    { return arg{name, "boolean", desc, false} }
func n(name, desc string) arg    { return arg{name, "number", desc, false} }

// deviceArg is the argument of every tool that names a Device.
var deviceArg = must("device", "A Device, by name or id.")

// handleArg is the opaque handle instructions_list answers, carried on connect
// and every tool that acts on the held Device.
var handleArg = must("handle", "The handle instructions_list answered for this Device.")

// tool is one tool.
type tool struct {
	name, desc string
	args       []arg
	// scope is what the token must be lent, or scopes what these arguments
	// need.
	scope  string
	scopes func(Args) []string
	// writes is a tool with no scope that still changes something: taking up
	// a Device, saying a line in its chat.
	writes bool
	// held is a tool that needs the connection connect agrees, and reads one
	// that only reads what an earlier call started: it needs the Device to
	// be the one connect bound, and nothing about the rules re-read.
	held, reads bool
	run         func(t *turn, a Args, m *common.Row) (any, error)
}

func (tl *tool) needs(a Args) []string {
	if tl.scopes != nil {
		return tl.scopes(a)
	}
	if tl.scope != "" {
		return []string{tl.scope}
	}
	return nil
}

// named is whether it names a Device.
func (tl *tool) named() bool {
	return slices.ContainsFunc(tl.args, func(x arg) bool { return x.name == "device" })
}

// fits is each argument type, and the words a wrong one is refused with. A
// number sent as text is taken, and so is text for a list.
func fits(kind string, v any) (bool, string) {
	switch kind {
	case "string":
		_, ok := v.(string)
		return ok, "a string"
	case "number":
		switch x := v.(type) {
		case json.Number:
			return true, ""
		case string:
			f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
			return strings.TrimSpace(x) != "" && err == nil && !math.IsInf(f, 0) && !math.IsNaN(f), "a number"
		}
		return false, "a number"
	case "boolean":
		_, ok := v.(bool)
		return ok, "a boolean"
	case "string[]":
		if _, ok := v.(string); ok {
			return true, ""
		}
		l, ok := v.([]any)
		for _, x := range l {
			if _, isText := x.(string); !isText {
				ok = false
			}
		}
		return ok, "a string or a list of strings"
	case "object[]":
		l, ok := v.([]any)
		for _, x := range l {
			switch x.(type) {
			case map[string]any, []any:
			default:
				ok = false
			}
		}
		return ok, "a list"
	case "any":
		return true, ""
	}
	return false, kind
}

// check is every argument a tool marks required there, and every one sent of
// its type, before the tool runs. Null is the same as left out.
func (tl *tool) check(a Args) error {
	for _, x := range tl.args {
		v := a[x.name]
		if v == nil || (x.required && v == "") {
			// A missing handle is refused by connect or heldOn with the
			// NotConnected wording that names instructions_list and connect.
			if x.required && x.name != "handle" {
				return common.Required(x.name)
			}
			continue
		}
		if ok, words := fits(x.kind, v); !ok {
			return common.MustBe(x.name, words)
		}
	}
	return nil
}

// toolList is tools/list. The hints let a client tell a tool that only reads
// from one that changes something: without them a client treats every tool
// as if it acts, and can gate the harmless ones behind the same permission as
// running a command.
func toolList() []any {
	out := make([]any, 0, len(toolOrder))
	for _, tl := range toolOrder {
		props := map[string]any{}
		required := []string{}
		for _, x := range tl.args {
			if item, isList := strings.CutSuffix(x.kind, "[]"); isList {
				props[x.name] = map[string]any{"type": "array", "items": map[string]any{"type": item}, "description": x.desc}
			} else if x.kind == "any" {
				// What its description says, of whichever type: the route checks it.
				props[x.name] = map[string]any{"description": x.desc}
			} else {
				props[x.name] = map[string]any{"type": x.kind, "description": x.desc}
			}
			if x.required {
				required = append(required, x.name)
			}
		}
		out = append(out, map[string]any{
			"name":        tl.name,
			"description": tl.desc,
			"inputSchema": map[string]any{"type": "object", "properties": props, "required": required},
			"annotations": map[string]any{
				"readOnlyHint":    strings.HasSuffix(tl.name, "_list") || strings.HasSuffix(tl.name, "_read") || strings.HasSuffix(tl.name, "_view"),
				"destructiveHint": strings.HasSuffix(tl.name, "_delete"),
				"openWorldHint":   false,
			},
		})
	}
	return out
}

const (
	// What is typed and a line of chat are 8 KB at most, from anybody.
	typedMost = 8 << 10
	lineMost  = 8 << 10
)

// rulesFor is one audience's rules on a Policy, as the policy tool takes
// them: the route's own field names.
func rulesFor(who string) []arg {
	them := "agents"
	if who == "person" {
		them = "people"
	}
	level := func(field, what string) arg { return s(who+"_"+field, what+" for "+them+": disabled, prompt or allow.") }
	out := []arg{
		level("connect", "Connecting, the gate before every other setting"),
		level("commands", "The Shell"),
		level("screen_view", "Seeing the screen and hearing the sound"),
		level("screen_control", "The pointer and the keyboard, never above screen_view"),
		level("files", "The computer's files"),
	}
	return append(out,
		s(who+"_elevate", "Raising the Device to administrator for "+them+": disabled, prompt (Windows asks at the computer) or allow (that, or an administrator's name and password)."),
	)
}

func names(args []arg) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = a.name
	}
	return out
}

var (
	policyRules = append(rulesFor("person"), rulesFor("agent")...)
	// agentRules decide what an agent may run on a Device: writing them is
	// running something there, as run is, so it needs devices:run beside
	// settings:manage.
	agentRules = names(rulesFor("agent"))
	// managed is what devices_update changes that is managing a Device
	// rather than working on it, and so needs settings:manage.
	managed = []string{"name", "policy_id", "segment_id", "group_id", "person_notes"}
)

func has(a Args, fields []string) bool { return slices.ContainsFunc(fields, a.Has) }

// listArgs are a list route's paging, search and sort, as the route takes
// them. Any column of its rows is also a filter, ?<col>= as the route reads it.
var listArgs = []arg{
	s("q", "Search."),
	n("page", "Page, from 0."),
	n("limit", "Rows a page, 1 to 200. Default 50."),
	s("sort", "Column to sort by."),
	s("dir", "asc or desc."),
	b("resolve", "true: the record beside each *_id."),
}

// idArg is the record a tool on one names, the route's :id.
var idArg = must("id", "The record's id.")

// listOf is <resource>_list: GET path with the arguments as its query.
func listOf(name, path, desc, scope string, filters ...arg) *tool {
	return &tool{name: name, desc: desc, args: append(filters, listArgs...), scope: scope,
		run: func(t *turn, a Args, _ *common.Row) (any, error) { return t.via(http.MethodGet, path, a) }}
}

// createOf is <resource>_create: POST path with fields as its body.
func createOf(name, path, desc, scope string, fields ...arg) *tool {
	return &tool{name: name, desc: desc, args: fields, scope: scope,
		run: func(t *turn, a Args, _ *common.Row) (any, error) {
			return t.via(http.MethodPost, path, mcpOnly(a, names(fields)))
		}}
}

// updateOf is <resource>_update: PATCH path/:id with fields as its body.
func updateOf(name, path, desc, scope string, fields ...arg) *tool {
	return &tool{name: name, desc: desc, args: append([]arg{idArg}, fields...), scope: scope,
		run: func(t *turn, a Args, _ *common.Row) (any, error) {
			return t.via(http.MethodPatch, path+"/"+seg(mcpText(a["id"])), mcpOnly(a, names(fields)))
		}}
}

// deleteOf is <resource>_delete: DELETE path/:id.
func deleteOf(name, path, desc, scope string) *tool {
	return &tool{name: name, desc: desc, args: []arg{idArg}, scope: scope,
		run: func(t *turn, a Args, _ *common.Row) (any, error) {
			return t.via(http.MethodDelete, path+"/"+seg(mcpText(a["id"])), Args{})
		}}
}

// namedFields are a Group's and a Segment's body.
var namedFields = []arg{s("name", "name."), s("description", "description.")}

// policyFields are a Policy's body.
var policyFields = append([]arg{s("name", "name."), s("description", "description.")}, policyRules...)

// policyScopes are what a Policy write needs: settings:manage, and
// devices:run beside it to write an agent's rules.
func policyScopes(a Args) []string {
	out := []string{"settings:manage"}
	if has(a, agentRules) {
		out = append(out, "devices:run")
	}
	return out
}

// deviceFields are what devices_update hands PATCH /api/devices/:id.
var deviceFields = []arg{
	s("name", "name."),
	s("policy_id", "policy_id; Power User and up, from one of your policy_ids to another."),
	s("segment_id", "segment_id. Not for a personal Device."),
	s("group_id", "group_id; empty clears it."),
	s("person_notes", "person_notes, replaced."),
	s("agent_notes", "agent_notes, replaced."),
	s("agent_notes_append", "Appended to agent_notes, dated."),
}

var toolOrder = []*tool{
	// Taking up a Device.
	{
		name: "instructions_list",
		desc: "GET /api/instructions. With device: what applies to it in order (organization, Segment, Policy, Group, Device), its Policy's agent and person levels, and its agent_notes; answers handle, which connect requires (unchanged, under an hour old).",
		args: []arg{s("device", "A Device, by name or id.")},
		run: func(t *turn, a Args, m *common.Row) (any, error) {
			if m == nil {
				return t.via(http.MethodGet, "/instructions", Args{})
			}
			return instructionsRead(t, a, m)
		},
	},
	{
		name:   "connect",
		desc:   `GET /api/devices/:id/connect?connection= for an agent: holds the Device on the instructions handle read, on connection, by id or name; default its daemon, or its first connection. connect prompt asks at the computer, up to a minute, unless an agent was let in this session. Refusals: "User refused." (declined), "User did not respond." (no_answer), "Approval unavailable: no user is signed in." (nobody_signed_in), "Not allowed by Policy: agent_connect is disabled." (not_allowed)`,
		args:   []arg{deviceArg, s("connection", "A connection of the Device, by id or name.")},
		writes: true,
		run:    connectTool,
	},
	// Working on the held Device: each is one ask on its channel.
	{
		name:  "terminal_run",
		desc:  "terminal.run: command into the Device's one shared shell, then its output and exit_code once it ends. Waits up to 20 seconds; still running, answers running true with the output so far, and terminal_read and terminal_type take over. POSIX shell, or PowerShell on a Windows Device's own shell.",
		args:  []arg{deviceArg, must("command", "command, at most 8 KB.")},
		scope: "devices:run",
		held:  true,
		run: func(t *turn, a Args, m *common.Row) (any, error) {
			if err := t.agentMay(m, "commands"); err != nil {
				return nil, err
			}
			command := mcpText(a["command"])
			if common.Length(command) > typedMost {
				return nil, common.Exceeds("command", "8 KB")
			}
			return t.ask(m, "terminal.run", map[string]any{"command": command})
		},
	},
	{
		name: "terminal_type",
		desc: "terminal.type: text, then key, into the Device's one shared shell. Answers at once; terminal_read shows the result. key: ctrl+a to ctrl+z (ctrl+c interrupts, ctrl+d ends input), esc, tab, enter, backspace, delete, up, down, left, right, home, end, pageup, pagedown.",
		args: []arg{deviceArg, s("text", "text, at most 8 KB."),
			s("key", "A named key pressed after text."),
			b("enter", "Return after text and key. Default true without key, false with it.")},
		scope: "devices:run",
		held:  true,
		run: func(t *turn, a Args, m *common.Row) (any, error) {
			if err := t.agentMay(m, "commands"); err != nil {
				return nil, err
			}
			text, key := mcpText(a["text"]), mcpText(a["key"])
			if text == "" && key == "" {
				return nil, common.Required("text or key")
			}
			// 8 KB at most, from anybody; the Device checks it again, and
			// knows the keys.
			if common.Length(text) > typedMost {
				return nil, common.Exceeds("text", "8 KB")
			}
			enter := key == ""
			if v, ok := a["enter"].(bool); ok {
				enter = v
			}
			return t.ask(m, "terminal.type", map[string]any{"text": text, "key": key, "enter": enter})
		},
	},
	// A Jump Device's own sign-in, which an agent sends in the clear: it has no
	// key to seal it with. Used once and kept nowhere, as a person's is.
	{
		name: "sign_in_create",
		desc: "sign_in.create: signs in to an SSH or RDP Jump Device nobody is signed in to. The login is then shared, as a person's is, until session.clear. user, then password or key. Not stored; it passes the app server unsealed. A host key not trusted yet, or changed, is refused naming it; host_key trusts it and is kept.",
		args: []arg{deviceArg, must("user", "user, DOMAIN\\user or user@domain."),
			s("password", "password."), s("key", "SSH private key, PEM. SSH only."),
			s("host_key", "host key to trust, as a host_key refusal said it.")},
		scope: "devices:run",
		held:  true,
		run: func(t *turn, a Args, m *common.Row) (any, error) {
			protocol := heldProtocol(t, m)
			setting := "commands"
			switch protocol {
			case "daemon", "":
				return nil, common.InState("Connection", "not SSH or RDP")
			case "rdp", "http", "https":
				setting = "control"
			}
			if err := t.agentMay(m, setting); err != nil {
				return nil, err
			}
			user, password, key := mcpText(a["user"]), mcpText(a["password"]), mcpText(a["key"])
			if password == "" && key == "" {
				return nil, common.Required("password or key")
			}
			return t.ask(m, "sign_in.create", map[string]any{"user": user, "password": password, "key": key, "host_key": mcpText(a["host_key"])})
		},
	},
	{
		name:  "terminal_read",
		desc:  "terminal.read: the Shell's screen as text.",
		args:  []arg{deviceArg},
		held:  true,
		reads: true,
		run:   askHeld("commands", "terminal.read"),
	},
	{
		name: "files_read",
		desc: "files.read: read lines of a text file on the Device (1-indexed, inclusive, up to 500 lines / 64 KiB). Gated by agent_files.",
		args: []arg{
			deviceArg,
			must("path", "Absolute path to the file."),
			n("start_line", "First line to read, 1-indexed. Default 1."),
			n("end_line", "Last line to read, 1-indexed inclusive. Default start_line + 499."),
		},
		scope: "devices:run",
		held:  true,
		run: func(t *turn, a Args, m *common.Row) (any, error) {
			if err := t.agentMay(m, "files"); err != nil {
				return nil, err
			}
			params := map[string]any{"path": mcpText(a["path"])}
			if a.Has("start_line") {
				params["start_line"] = common.Whole(a["start_line"], 1)
			}
			if a.Has("end_line") {
				params["end_line"] = common.Whole(a["end_line"], 0)
			}
			return t.ask(m, "files.read", params)
		},
	},
	{
		name: "files_update",
		desc: "files.update: exact search-and-replace in a text file on the Device. Refuses if target matches more than once unless all is true. Gated by agent_files.",
		args: []arg{
			deviceArg,
			must("path", "Absolute path to the file."),
			must("target", "Exact existing text to replace."),
			s("replacement", "Replacement text (empty string deletes target)."),
			b("all", "Replace every occurrence instead of requiring a unique match. Default false."),
		},
		scope: "devices:run",
		held:  true,
		run: func(t *turn, a Args, m *common.Row) (any, error) {
			if err := t.agentMay(m, "files"); err != nil {
				return nil, err
			}
			if !a.Has("replacement") || a["replacement"] == nil {
				return nil, common.Required("replacement")
			}
			all, _ := a["all"].(bool)
			return t.ask(m, "files.update", map[string]any{
				"path":        mcpText(a["path"]),
				"target":      mcpText(a["target"]),
				"replacement": mcpText(a["replacement"]),
				"all":         all,
			})
		},
	},
	{
		name: "files_create",
		desc: "files.create: create or overwrite a text file on the Device (at most 512 KiB). Creates parent directories; refuses existing files unless overwrite is true. Gated by agent_files.",
		args: []arg{
			deviceArg,
			must("path", "Absolute path to the file."),
			s("content", "File contents."),
			b("overwrite", "Replace an existing file. Default false."),
		},
		scope: "devices:run",
		held:  true,
		run: func(t *turn, a Args, m *common.Row) (any, error) {
			if err := t.agentMay(m, "files"); err != nil {
				return nil, err
			}
			if !a.Has("content") || a["content"] == nil {
				return nil, common.Required("content")
			}
			overwrite, _ := a["overwrite"].(bool)
			return t.ask(m, "files.create", map[string]any{
				"path":      mcpText(a["path"]),
				"content":   mcpText(a["content"]),
				"overwrite": overwrite,
			})
		},
	},
	{
		name: "screen_read",
		desc: "screen.read: visible UI elements on the screen as structured text with normalized 0..1 center coordinates (x, y) for screen_use.",
		args: []arg{deviceArg},
		held: true,
		run:  askHeld("view", "screen.read"),
	},
	{
		name: "screen_view",
		desc: "screen.view: the whole screen at its own size, image/jpeg.",
		args: []arg{deviceArg},
		held: true,
		run:  askHeld("view", "screen.view"),
	},
	{
		name: "screen_use",
		desc: "screen.use: pointer and keyboard events in order, then the updated screen_read elements (or ok when accessibility is unavailable).",
		args: []arg{
			deviceArg,
			{"actions", "object[]", "Events, in order.", true},
		},
		scope: "devices:run",
		held:  true,
		// Held to Screen Control, never to Commands: a keystroke is not a
		// command.
		run: func(t *turn, a Args, m *common.Row) (any, error) {
			if err := t.agentMay(m, "control"); err != nil {
				return nil, err
			}
			actions, ok := a["actions"].([]any)
			if !ok {
				actions = []any{}
			}
			return t.ask(m, "screen.use", map[string]any{"actions": actions})
		},
	},
	{
		name:  "screens_list",
		desc:  "screens.list: the Device's screens and the one shown.",
		args:  []arg{deviceArg},
		scope: "devices:read",
		held:  true,
		run:   askHeld("view", "screens.list"),
	},
	{
		name: "screens_update",
		desc: "screens.update: the screen shown, for everybody watching.",
		args: []arg{deviceArg, must("chosen", "A screen id from screens_list; empty for every screen together.")},
		// Choosing changes the picture under everybody watching, so it is
		// driving the screen.
		scope: "devices:run",
		held:  true,
		run: func(t *turn, a Args, m *common.Row) (any, error) {
			if err := t.agentMay(m, "control"); err != nil {
				return nil, err
			}
			return t.ask(m, "screens.update", map[string]any{"chosen": a["chosen"]})
		},
	},
	{
		name:  "chat_list",
		desc:  "chat.list: the Device's chat since the last read.",
		args:  []arg{deviceArg},
		held:  true,
		reads: true,
		run: func(t *turn, _ Args, m *common.Row) (any, error) {
			return t.ask(m, "chat.list", map[string]any{})
		},
	},
	{
		name:   "chat_create",
		desc:   "chat.create: a line in the Device's chat. Answers the message as the Device kept it.",
		args:   []arg{deviceArg, must("text", "text, at most 8 KB.")},
		held:   true,
		writes: true,
		run: func(t *turn, a Args, m *common.Row) (any, error) {
			if common.Length(mcpText(a["text"])) > lineMost {
				return nil, common.Exceeds("text", "8 KB")
			}
			return t.ask(m, "chat.create", map[string]any{"text": a["text"]})
		},
	},
	{
		name: "people_list",
		desc: "people.list: the channels on the Device, each with its account and client.",
		args: []arg{deviceArg},
		held: true,
		run: func(t *turn, _ Args, m *common.Row) (any, error) {
			return t.ask(m, "people.list", map[string]any{})
		},
	},
	{
		name: "elevation_create",
		desc: "elevation.create: the Device as administrator for the session, by the Policy's agent_elevate. Answers elevated, or status while the prompt waits.",
		args: []arg{
			deviceArg,
			s("mode", "prompt (asked at the computer, agent_elevate prompt or allow) or credentials (agent_elevate allow). Default prompt."),
			s("username", "Administrator, for credentials."),
			s("password", "Password, for credentials. Used once, kept nowhere."),
		},
		scope: "devices:run",
		held:  true,
		run:   elevationCreate,
	},
	{
		name:  "elevation_delete",
		desc:  "elevation.delete: ends the elevated session. The Device is deleted and its service removed.",
		args:  []arg{deviceArg},
		scope: "devices:run",
		held:  true,
		run: func(t *turn, _ Args, m *common.Row) (any, error) {
			if err := t.agentMay(m, "elevate"); err != nil {
				return nil, err
			}
			if _, err := t.ask(m, "elevation.delete", map[string]any{}); err != nil {
				return nil, err
			}
			return map[string]any{"elevated": false}, nil
		},
	},
	// Managing the app server: each is one route.
	withRows(listOf("devices_list", "/devices", "GET /api/devices: the Devices you reach, without person_notes, which are people's.", "",
		s("id", "One Device."), b("installed", "installed."), s("segment_id", "segment_id."), s("policy_id", "policy_id."),
		s("group_id", "group_id."), s("os", "os.")), "devices", func(row Args) { delete(row, "person_notes") }),
	createOf("devices_create", "/devices", "POST /api/devices: a Jump Device, nothing installed on it, with one connection named for its protocol, reached through jump_server_id. Power User and up.", "settings:manage",
		s("name", "name."), s("jump_server_id", "jump_server_id: an installed Device whose Policy's jump_server is allow."),
		s("address", "address."), s("protocol", "ssh, http, https or rdp."), n("port", "port. Default 22, 80, 443 or 3389 by protocol."), s("path", "path an http or https page opens at, starting with /."),
		s("segment_id", "segment_id; default the Segment of jump_server_id."), s("policy_id", "policy_id; default the Policy of jump_server_id.")),
	{
		name: "devices_update",
		desc: "PATCH /api/devices/:id. A personal Device stays out of every Segment; owner_id is never changed.",
		args: append([]arg{deviceArg}, deviceFields...),
		// Leaving notes is part of working on a Device; the rest is managing
		// it.
		scopes: func(a Args) []string {
			var out []string
			if has(a, managed) {
				out = append(out, "settings:manage")
			}
			if a.Has("agent_notes") || a.Has("agent_notes_append") {
				out = append(out, "devices:run")
			}
			return out
		},
		held: true,
		run:  devicesUpdate,
	},
	{
		name: "devices_connections_create",
		desc: "POST /api/devices/:id/connections: an http, https, ssh or rdp connection on the Device, reached through jump_server_id. Power User and up.",
		args: []arg{deviceArg, s("name", "name; default the protocol's."), must("jump_server_id", "jump_server_id: an installed Device whose Policy's jump_server is allow."),
			must("address", "address."), must("protocol", "ssh, http, https or rdp."), n("port", "port. Default 22, 80, 443 or 3389 by protocol."),
			s("path", "path an http or https page opens at, starting with /.")},
		scope: "settings:manage",
		run: func(t *turn, a Args, _ *common.Row) (any, error) {
			m, err := t.c.DeviceNamed(t.ctx, t.m.DB, mcpText(a["device"]))
			if err != nil {
				return nil, err
			}
			id, _ := m.String("id")
			return t.via(http.MethodPost, "/devices/"+seg(id)+"/connections", mcpOnly(a, []string{"name", "jump_server_id", "address", "protocol", "port", "path"}))
		},
	},
	{
		name: "devices_connections_update",
		desc: "PATCH /api/devices/:id/connections/:id. A daemon takes name alone.",
		args: []arg{deviceArg, must("connection", "The connection's id."), s("name", "name."), s("jump_server_id", "jump_server_id."),
			s("address", "address."), s("protocol", "ssh, http, https or rdp."), n("port", "port."),
			s("path", "path an http or https page opens at, starting with /.")},
		scope: "settings:manage",
		run: func(t *turn, a Args, _ *common.Row) (any, error) {
			m, err := t.c.DeviceNamed(t.ctx, t.m.DB, mcpText(a["device"]))
			if err != nil {
				return nil, err
			}
			id, _ := m.String("id")
			return t.via(http.MethodPatch, "/devices/"+seg(id)+"/connections/"+seg(mcpText(a["connection"])),
				mcpOnly(a, []string{"name", "jump_server_id", "address", "protocol", "port", "path"}))
		},
	},
	{
		name: "devices_connections_delete",
		desc: "DELETE /api/devices/:id/connections/:id: an http, https, ssh or rdp connection; the Device's last deletes the Device.",
		args: []arg{deviceArg, must("connection", "The connection's id.")},
		scope: "settings:manage",
		run: func(t *turn, a Args, _ *common.Row) (any, error) {
			m, err := t.c.DeviceNamed(t.ctx, t.m.DB, mcpText(a["device"]))
			if err != nil {
				return nil, err
			}
			id, _ := m.String("id")
			return t.via(http.MethodDelete, "/devices/"+seg(id)+"/connections/"+seg(mcpText(a["connection"])), Args{})
		},
	},
	{
		name:  "devices_delete",
		desc:  "DELETE /api/devices/:id, with its connections and those it carries. Its activity stays in audit.",
		args:  []arg{deviceArg},
		scope: "settings:manage",
		held:  true,
		run: func(t *turn, _ Args, m *common.Row) (any, error) {
			id, _ := m.String("id")
			return t.via(http.MethodDelete, "/devices/"+seg(id), Args{})
		},
	},
	{
		name:  "devices_install_create",
		desc:  "POST /api/devices/:id/install: a session installed, on segment_id, policy_id and name, each left out keeping the session's own, or personal true in place of segment_id.",
		args:  []arg{deviceArg, s("segment_id", "segment_id."), s("policy_id", "policy_id; one of your policy_ids, as the session's own must be."), s("name", "name."), b("personal", "true: your own Device, in no Segment.")},
		scope: "settings:manage",
		run: func(t *turn, a Args, m *common.Row) (any, error) {
			id, _ := m.String("id")
			return t.via(http.MethodPost, "/devices/"+seg(id)+"/install", mcpOnly(a, []string{"segment_id", "policy_id", "name", "personal"}))
		},
	},
	listOf("groups_list", "/groups", "GET /api/groups.", "", s("id", "One Group.")),
	createOf("groups_create", "/groups", "POST /api/groups.", "settings:manage", namedFields...),
	updateOf("groups_update", "/groups", "PATCH /api/groups/:id.", "settings:manage", namedFields...),
	deleteOf("groups_delete", "/groups", "DELETE /api/groups/:id.", "settings:manage"),
	listOf("segments_list", "/segments", "GET /api/segments: below Admin, the ones you are given.", "", s("id", "One Segment.")),
	createOf("segments_create", "/segments", "POST /api/segments.", "settings:manage", namedFields...),
	updateOf("segments_update", "/segments", "PATCH /api/segments/:id.", "settings:manage", namedFields...),
	deleteOf("segments_delete", "/segments", "DELETE /api/segments/:id. Refused while a Device or join code names it.", "settings:manage"),
	listOf("policies_list", "/policies", "GET /api/policies: every one from Power User up; below that, those on Devices you reach. Each level is disabled, prompt or allow.", "", s("id", "One Policy.")),
	withScopes(createOf("policies_create", "/policies", "POST /api/policies. Levels left out take the column defaults.", "", policyFields...), policyScopes),
	withScopes(updateOf("policies_update", "/policies", "PATCH /api/policies/:id. screen_control never above screen_view.", "", policyFields...), policyScopes),
	deleteOf("policies_delete", "/policies", "DELETE /api/policies/:id. Refused while a Device or join code names it.", "settings:manage"),
	listOf("members_list", "/members", "GET /api/members: an Operator and up every member, below that your own row. Each row carries segment_ids, device_ids and policy_ids.", "settings:manage",
		s("user_id", "One member; me for yours."), s("role", "role."), s("segment_id", "Given this Segment."),
		s("device_id", "Given this Device."), s("policy_id", "Given this Policy."), s("disabled_at", "Empty: not disabled.")),
	createOf("members_create", "/members", "POST /api/members. Nothing is sent to them.", "settings:manage",
		s("email", "email."), s("role", "admin, power, operator or limited. Default operator."),
		s("password", "password. Only with sign_in.password.enabled, where it is required."),
		s("first_name", "first_name."), s("last_name", "last_name.")),
	{
		name: "members_update",
		desc: "PATCH /api/members/:id, one call a field, and segment_ids, device_ids and policy_ids as whole sets through POST and DELETE /api/members/:id/<kind>/:id. role owner is not taken over MCP.",
		args: []arg{
			idArg,
			s("first_name", "first_name; with last_name, both sent, either left out blank. Admin and up, your own included."),
			s("last_name", "last_name."),
			s("role", "admin, power, operator or limited."),
			b("disabled", "disabled."),
			n("active_from", "Unix seconds, UTC; null clears it. Below Admin only."),
			n("active_until", "Unix seconds, UTC; null clears it. Below Admin only."),
			b("new_segments", "Given every Segment made from now on."),
			b("new_policies", "Given every Policy made from now on."),
			{"segment_ids", "string[]", "The whole set; empty is none.", false},
			{"device_ids", "string[]", "The whole set; empty is none.", false},
			{"policy_ids", "string[]", "The whole set; empty is none. The Policies they may put on a Device; not reach.", false},
		},
		scope: "settings:manage",
		run:   membersUpdate,
	},
	deleteOf("members_delete", "/members", "DELETE /api/members/:id: the account and everything it was given.", "settings:manage"),
	{
		name:  "members_sessions_delete",
		desc:  "DELETE /api/members/:id/sessions: every browser and agent Session the member holds, not their API keys. Nobody but the owner signs the owner out.",
		args:  []arg{idArg},
		scope: "settings:manage",
		run: func(t *turn, a Args, _ *common.Row) (any, error) {
			return t.via(http.MethodDelete, "/members/"+seg(mcpText(a["id"]))+"/sessions", Args{})
		},
	},
	updateOf("instructions_update", "/instructions", "PATCH /api/instructions/:id. id is settings or a Segment, Policy, Group or Device id; empty clears.", "settings:manage",
		s("person_instruction", "person_instruction, at most 1000."), s("agent_instruction", "agent_instruction, at most 1000.")),
	listOf("settings_list", "/settings", "GET /api/settings: { key, value } a panel.", "", s("key", "One key.")),
	{
		name: "settings_update",
		desc: "PATCH /api/settings/:key {value}, whole. Keys: personal_devices {enabled, limit 0-10000}, delete_inactive_days 0-3650, retention_days 0-3650. sign_in, two_factor and mail are not taken over MCP; nor is POST /api/settings/mail/test.",
		args: []arg{
			must("key", "personal_devices, delete_inactive_days or retention_days."),
			{"value", "any", "The key's value.", true},
		},
		scope: "settings:manage",
		run: func(t *turn, a Args, _ *common.Row) (any, error) {
			key := mcpText(a["key"])
			// Refused by name rather than sent: how the app server is signed
			// into is the owner's.
			if k := common.SettingOf(key); k != nil && k.Owner {
				return nil, common.CannotChange(key, "over MCP")
			}
			return t.via(http.MethodPatch, "/settings/"+seg(key), Args{"value": a["value"]})
		},
	},
	listOf("sessions_list", "/sessions", "GET /api/sessions: every member's for an Admin, your own for anybody else. kind is person, agent, api_key or guest. API keys are made in the web app.", "settings:manage",
		s("user_id", "One member; me for yours."), s("kind", "kind."), s("revoked_at", "Empty: not revoked."),
		n("expires_at_from", "Unix seconds.")),
	deleteOf("sessions_delete", "/sessions", "DELETE /api/sessions/:id: revoked. Nobody but the owner revokes the owner's.", "settings:manage"),
	listOf("join_codes_list", "/join-codes", "GET /api/join-codes.", "settings:manage", s("kind", "temporary or permanent.")),
	createOf("join_codes_create", "/join-codes", "POST /api/join-codes. permanent is Power User and up.", "settings:manage",
		s("kind", "temporary or permanent. Default temporary."), s("label", "label."),
		s("segment_id", "segment_id."), s("policy_id", "policy_id; one of your policy_ids.")),
	{
		name:  "join_codes_delete",
		desc:  "DELETE /api/join-codes/:code.",
		args:  []arg{must("code", "The code, dashes or none.")},
		scope: "settings:manage",
		run: func(t *turn, a Args, _ *common.Row) (any, error) {
			return t.via(http.MethodDelete, "/join-codes/"+seg(mcpText(a["code"])), Args{})
		},
	},
	listOf("audit_list", "/audit", "GET /api/audit: everything for an Admin, a reached Device's (device_id) for anyone else.", "settings:manage",
		s("device_id", "device_id."), s("connection_id", "connection_id."), s("actor_type", "actor_type."),
		n("ts_from", "Unix seconds."), n("ts_to", "Unix seconds.")),
}

// withRows is tl, each row it answers under key passed through edit.
func withRows(tl *tool, key string, edit func(Args)) *tool {
	run := tl.run
	tl.run = func(t *turn, a Args, m *common.Row) (any, error) {
		out, err := run(t, a, m)
		if o, ok := out.(Args); ok && err == nil {
			for _, row := range rowsOf(o, key) {
				edit(row)
			}
		}
		return out, err
	}
	return tl
}

// withScopes is tl, its scopes worked out from its arguments.
func withScopes(tl *tool, scopes func(Args) []string) *tool {
	tl.scope, tl.scopes = "", scopes
	return tl
}

// tools are the tools by name.
var tools = map[string]*tool{}

func init() {
	for _, tl := range toolOrder {
		if tl.name == "connect" || tl.held {
			args := make([]arg, 0, len(tl.args)+1)
			args = append(args, tl.args[0], handleArg)
			tl.args = append(args, tl.args[1:]...)
		}
		tools[tl.name] = tl
	}
}

// recordedTool is whether the trail records a call of the tool: one that
// changes a record through the web app's routes. Connecting is recorded by
// the connect gate, as every channel opened is.
func recordedTool(name string) bool {
	resource, _, _ := strings.Cut(name, "_")
	if strings.HasPrefix(name, "join_codes_") {
		resource = "join_codes"
	}
	verb := name[strings.LastIndex(name, "_")+1:]
	switch resource {
	case "devices", "groups", "segments", "policies", "members", "instructions", "settings", "sessions", "join_codes":
		return verb == "create" || verb == "update" || verb == "delete"
	}
	return false
}

func orDefault(v, d any) any {
	if v == nil {
		return d
	}
	return v
}

// policyRead is what the Device's Policy allows an agent, and people beside.
func policyRead(t *turn, m *common.Row) (map[string]any, error) {
	// A Device with no Policy answers every level off, in the same shape as
	// one that has a Policy, so a caller reads one answer and not two.
	p, err := t.policyOf(m)
	if err != nil {
		return nil, err
	}
	var id, name, says any
	if p != nil {
		id, _ = p.Get("id")
		name, _ = p.Get("name")
		pid, _ := p.String("id")
		if says, err = data.ConnectPolicyInstruction(t.ctx, t.m.DB, pid); err != nil {
			return nil, err
		}
	}
	out := map[string]any{"id": id, "name": name, "agent_instruction": says}
	for _, who := range []string{"agent", "person"} {
		for _, what := range []string{"connect", "commands", "screen_view", "screen_control", "files", "elevate"} {
			out[who+"_"+what] = levelOf(p, who, what)
		}
	}
	return out, nil
}

// instructionsRead hands over the Device's instructions, its Policy and its
// notes for agents, and mints a handle recording what was read, which connect
// holds it to. Notes are not in the hash: they change constantly and are not
// what was read to come in.
func instructionsRead(t *turn, _ Args, m *common.Row) (any, error) {
	rules, hash, err := t.m.Connect.RulesOf(t.ctx, m, t.c.Settings)
	if err != nil {
		return nil, err
	}
	policy, err := policyRead(t, m)
	if err != nil {
		return nil, err
	}
	t.m.Sweep(t.ctx)
	id, _ := m.String("id")
	handle, now := common.NewID("mcs"), common.Now()
	if err := data.MCPInstructionsRead(t.ctx, t.m.DB, handle, t.c.Session.ID, id, hash, now); err != nil {
		return nil, err
	}
	rules["device_id"] = id
	rules["handle"] = handle
	rules["policy"] = policy
	rules["agent_notes"], _ = m.Get("agent_notes")
	return rules, nil
}

// heldProtocol is the protocol of the connection the window holds on m.
func heldProtocol(t *turn, m *common.Row) string {
	for _, c := range connectionsOf(m) {
		if c["id"] == t.w.HeldConnection.String {
			p, _ := c["protocol"].(string)
			return p
		}
	}
	return ""
}

// connectTool is coming in, through the gate every way onto a Device goes
// through: it finds the Device, holds it on the instructions the window read,
// opens the channel the app server holds for the agent, and writes the row.
// An offline Device is held without a channel.
func connectTool(t *turn, a Args, _ *common.Row) (any, error) {
	seen, err := t.c.DeviceNamed(t.ctx, t.m.DB, mcpText(a["device"]))
	if err != nil {
		return nil, err
	}
	if err := t.agentMay(seen, "connect"); err != nil {
		return nil, err
	}
	if t.w == nil {
		return nil, notConnected(seen, "its instructions were not read")
	}
	_, _, picked, online, err := carrier(seen, mcpText(a["connection"]))
	if err != nil {
		return nil, err
	}
	at, _ := connectionNamed(seen, picked)["offline_since"].(float64)
	if !online && int64(at) > common.Now()-reconnectWindow {
		// A socket can drop without a word and the daemon be back in about
		// two seconds, so a Device that went offline just now is given
		// one wait before it is held without a channel; the gate reads it
		// again afterwards.
		select {
		case <-time.After(reconnectWait):
		case <-t.ctx.Done():
			return nil, t.ctx.Err()
		}
	}
	held, err := t.m.Connect.Agent(t.ctx, t.c, t.w, mcpText(a["device"]), mcpText(a["connection"]))
	if err != nil {
		return nil, err
	}
	id, _ := held.String("id")
	name, _ := held.String("name")
	return map[string]any{"device_id": id, "name": name, "handle": t.w.ID, "connected": true}, nil
}

// elevationCreate is elevation.create. Checked here first, in the Device's own
// words, so a password is not sent to a Device that would refuse it. The
// Device checks again.
func elevationCreate(t *turn, a Args, m *common.Row) (any, error) {
	mode := orDefault(a["mode"], "prompt")
	if mode != "prompt" && mode != "credentials" {
		return nil, common.MustBe("mode", common.OneOf("prompt", "credentials"))
	}
	need := "elevate"
	if mode == "credentials" {
		need = "credentials"
	}
	if err := t.agentMay(m, need); err != nil {
		return nil, err
	}
	asked := map[string]any{"mode": mode}
	if mode == "credentials" {
		user, _ := a["username"].(string)
		pass, _ := a["password"].(string)
		if user == "" || pass == "" {
			return nil, common.Required("username and password")
		}
		// In memory for this one ask, and nowhere else: the trail keeps the
		// argument names, and nothing here writes or answers it.
		asked["username"], asked["password"] = user, pass
	}
	r, err := t.ask(m, "elevation.create", asked)
	if err != nil {
		return nil, err
	}
	if r["elevated"] == true {
		// The elevated service takes the Device over: connect again to reach
		// it, and devices_list shows run_as system.
		return map[string]any{"elevated": true}, nil
	}
	// A prompt waits on the secure desktop for as long as nobody answers it,
	// which is longer than one call is held open.
	status := "elevating"
	if mode == "prompt" {
		status = "waiting_for_approval"
	}
	return map[string]any{"elevated": false, "status": status}, nil
}

// devicesUpdate is PATCH /api/devices/:id, answered with agent_notes as they
// stand.
func devicesUpdate(t *turn, a Args, m *common.Row) (any, error) {
	id, _ := m.String("id")
	path := "/devices/" + seg(id)
	body := mcpOnly(a, names(deviceFields))
	if len(body) > 0 {
		if _, err := t.via(http.MethodPatch, path, body); err != nil {
			return nil, err
		}
	}
	notes, _ := m.Get("agent_notes")
	if a.Has("agent_notes") || a.Has("agent_notes_append") {
		row, err := data.MCPDeviceNotes(t.ctx, t.m.DB, id)
		if err != nil {
			return nil, err
		}
		notes = nil
		if row != nil {
			notes, _ = row.Get("agent_notes")
		}
	}
	return map[string]any{"ok": true, "agent_notes": notes}, nil
}

// membersUpdate is PATCH /api/members/:id, one call a field as the route
// takes them, and the three sets as whole sets, each grant through its own
// route.
func membersUpdate(t *turn, a Args, _ *common.Row) (any, error) {
	id := mcpText(a["id"])
	path := "/members/" + seg(id)
	// Ownership moves in the web app.
	if a["role"] == string(common.Owner) {
		return nil, common.CannotChange("role to owner", "over MCP")
	}
	sets := []string{"segment_ids", "device_ids", "policy_ids"}
	patch := mcpOnly(a, []string{"role", "disabled"})
	// Unix seconds, taken as text as well, and null clears an end.
	frame := Args{}
	for k, v := range mcpOnly(a, []string{"active_from", "active_until"}) {
		if s, ok := v.(string); ok {
			v = json.Number(strings.TrimSpace(s))
		}
		frame[k] = v
	}
	later := mcpOnly(a, []string{"new_segments", "new_policies"})
	named := mcpOnly(a, []string{"first_name", "last_name"})
	if !has(a, sets) && len(patch) == 0 && len(frame) == 0 && len(later) == 0 && len(named) == 0 {
		return nil, common.ExactlyOne("first_name", "last_name", "role", "disabled", "active_from", "active_until", "new_segments", "new_policies", "segment_ids", "device_ids", "policy_ids")
	}
	// The name first, then the role, so a refusal there leaves the rest as it
	// was; then the time frame, which the role decides whether there can be.
	for _, body := range []Args{named, patch, frame, later} {
		if len(body) > 0 {
			if _, err := t.via(http.MethodPatch, path, body); err != nil {
				return nil, err
			}
		}
	}
	if has(a, sets) {
		found, err := t.via(http.MethodGet, "/members", Args{"user_id": id, "limit": 1})
		if err != nil {
			return nil, err
		}
		rows := rowsOf(found, "members")
		if len(rows) == 0 {
			return nil, common.NotFound("Member")
		}
		for _, s := range []struct{ field, kind string }{
			{"segment_ids", "segments"}, {"device_ids", "devices"}, {"policy_ids", "policies"},
		} {
			if a.Has(s.field) {
				if err := t.setOf(idsOf(rows[0][s.field]), a[s.field], func(x string) string { return path + "/" + s.kind + "/" + seg(x) }); err != nil {
					return nil, err
				}
			}
		}
	}
	return map[string]any{"ok": true}, nil
}

// askHeld is a tool that is one ask of the held Device, with nothing to say
// but the method, held first to the agent's setting on its Policy.
func askHeld(setting, method string) func(*turn, Args, *common.Row) (any, error) {
	return func(t *turn, _ Args, m *common.Row) (any, error) {
		if err := t.agentMay(m, setting); err != nil {
			return nil, err
		}
		return t.ask(m, method, map[string]any{})
	}
}
