package routes_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/routes"
)

// world is an app server, its owner and one more member, each signed in with a cookie
// of their own.
type world struct {
	t       *testing.T
	h       http.Handler
	db      *sql.DB
	owner   string
	member  string
	cookies map[string]string
	// release is the public half of the app server's server key, and seal
	// what it seals secrets with.
	release string
	seal    []byte
	// mail is every message sent, and what each was sent through.
	mail *postbox
}

// postbox keeps every message sent, refusing them all with fail when it is
// set.
type postbox struct {
	mu   sync.Mutex
	sent []letter
	fail error
}

// letter is one message, and the mail setting it went through.
type letter struct {
	through           common.MailSetting
	to, subject, body string
}

func (p *postbox) Send(_ context.Context, through common.MailSetting, to, subject, body string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail != nil {
		return p.fail
	}
	p.sent = append(p.sent, letter{through, to, subject, body})
	return nil
}

func newWorld(t *testing.T, args ...string) *world {
	t.Helper()
	db := testDB(t)
	files, _ := common.NewSite(fstest.MapFS{"index.html": {Data: []byte("x")}})
	cfg, err := common.LoadConfig(append([]string{"-owner-email", "owner@example.com"}, args...), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SealKey, _, err = common.ServerKeyIn(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	cfg.ServerKey = testServerKey
	mail := &postbox{}
	w := &world{t: t, db: db, h: routes.NewServer(cfg, db, files, mail, slog.New(slog.NewTextHandler(io.Discard, nil))), cookies: map[string]string{},
		release: common.ServerPublicKey(cfg.ServerKey), seal: cfg.SealKey, mail: mail}
	now := time.Now().Unix()
	// The first start makes the owner; the member is added by them.
	if _, err := routes.Bootstrap(t.Context(), db, cfg.OwnerEmail, "a long enough password"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("UPDATE users SET first_name='Owner' WHERE email=? RETURNING id", cfg.OwnerEmail).Scan(&w.owner); err != nil {
		t.Fatal(err)
	}
	w.member = "usr_member"
	w.exec("INSERT INTO users (id,email,first_name,created_at,role,added_by_id) VALUES (?,'member@example.com','Member',?,'operator',?)", w.member, now, w.owner)
	if err := data.GiveMember(t.Context(), db, w.member); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{w.owner, w.member} {
		token := "tok-" + u
		w.exec("INSERT INTO sessions (id,user_id,kind,via,token_hash,created_at,expires_at) VALUES (?,?,'person','password',?,?,?)",
			"ses_"+u, u, common.SessionHash(token), now, now+3600)
		w.cookies[u] = common.CookieName + "=" + token
	}
	return w
}

func (w *world) exec(q string, args ...any) {
	w.t.Helper()
	if _, err := w.db.Exec(q, args...); err != nil {
		w.t.Fatal(err)
	}
}

// as is a call as user, answering its status and body.
func (w *world) as(user, method, path string, body any) (int, map[string]any) {
	w.t.Helper()
	var b io.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		b = bytes.NewReader(j)
	}
	r := httptest.NewRequest(method, path, b)
	r.Host = host
	if user != "" {
		r.Header.Set("Cookie", w.cookies[user])
	}
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// want fails unless the call answers status, and, when said is given, says
// it.
// firstConnection is the first connection of the Device id, as user lists it:
// its daemon, or the first added.
func (w *world) firstConnection(user, id string) map[string]any {
	w.t.Helper()
	for _, x := range w.want(200, "", user, "GET", w.path("/devices?id="+id), nil)["devices"].([]any) {
		if list, _ := x.(map[string]any)["connections"].([]any); len(list) > 0 {
			return list[0].(map[string]any)
		}
	}
	w.t.Fatalf("%s has no connection", id)
	return nil
}

func (w *world) want(status int, said, user, method, path string, body any) map[string]any {
	w.t.Helper()
	got, out := w.as(user, method, path, body)
	if got != status || (said != "" && out["error"] != said) {
		w.t.Fatalf("%s %s as %s: %d %v, want %d %q", method, path, user, got, out, status, said)
	}
	return out
}

func (w *world) path(rest string) string { return "/api" + rest }

// segment is the Segment made at first start, the one a code names unless a
// test makes another.
func (w *world) segment() string {
	w.t.Helper()
	var id string
	if err := w.db.QueryRow("SELECT id FROM segments WHERE name='Default Segment'").Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// policy is the Policy made at the first start, the one every code in a test
// names unless it says otherwise.
func (w *world) policy() string {
	w.t.Helper()
	var id string
	if err := w.db.QueryRow("SELECT id FROM policies WHERE name='Default Policy'").Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func TestSegmentsGroupsPolicies(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member

	// A Policy, made by an admin and refused below; Control above View is
	// refused; its hash is made when it is.
	w.want(403, "Insufficient permissions.", m, "POST", w.path("/policies"), map[string]any{"name": "P"})
	w.want(400, "agent_screen_control cannot exceed agent_screen_view.", o, "POST", w.path("/policies"), map[string]any{"name": "P", "agent_screen_view": "off", "agent_screen_control": "prompt"})
	p := w.want(201, "", o, "POST", w.path("/policies"), map[string]any{"name": "P", "agent_commands": "allow"})
	pol := p["id"].(string)
	if p["hash"] == nil {
		t.Fatal("a new Policy has no hash")
	}
	w.want(409, "Policy name already exists.", o, "POST", w.path("/policies"), map[string]any{"name": "P"})
	w.want(400, "agent_commands must be one of off, prompt or allow.", o, "PATCH", w.path("/policies/"+pol), map[string]any{"agent_commands": "always"})

	// A rule change changes the Policy's hash; a name change does not.
	hash := func() string {
		var h string
		w.db.QueryRow("SELECT hash FROM policies WHERE id=?", pol).Scan(&h)
		return h
	}
	before := hash()
	w.want(204, "", o, "PATCH", w.path("/policies/"+pol), map[string]any{"name": "Renamed"})
	if hash() != before {
		t.Fatal("a rename changed the hash")
	}
	w.want(204, "", o, "PATCH", w.path("/policies/"+pol), map[string]any{"agent_commands": "prompt"})
	if hash() == before {
		t.Fatal("a rule change left the hash")
	}
	w.want(404, "Endpoint not found.", o, "GET", w.path("/scripts"), nil)

	// A Segment has no Policy: one sent is refused, and none is answered.
	w.want(400, "Unknown field: policy_id.", o, "POST", w.path("/segments"), map[string]any{"name": "Seg", "policy_id": pol})
	made := w.want(201, "", o, "POST", w.path("/segments"), map[string]any{"name": "Seg"})
	if _, has := made["policy_id"]; has {
		t.Fatalf("a Segment answers a Policy: %v", made)
	}
	seg := made["id"].(string)

	// An Operator names a Group, and may not write its instructions.
	g := w.want(201, "", m, "POST", w.path("/groups"), map[string]any{"name": "Shelf"})["id"].(string)
	w.want(403, "Insufficient permissions.", m, "PATCH", w.path("/instructions/"+g), map[string]any{"agent_instruction": "Be careful."})
	w.want(204, "", o, "PATCH", w.path("/instructions/"+g), map[string]any{"agent_instruction": "Be careful."})

	// Below admin, a member sees the Segments they were given, and was given
	// every one made since joining.
	lists := func(user string) int {
		_, out := w.as(user, "GET", w.path("/segments"), nil)
		return len(out["segments"].([]any))
	}
	if lists(o) != 2 || lists(m) != 2 {
		t.Fatalf("segments: owner %d, member %d", lists(o), lists(m))
	}
	w.want(204, "", o, "DELETE", w.path("/members/"+m)+"/segments/"+seg, nil)
	if lists(m) != 1 {
		t.Fatalf("a Segment taken away is still listed: %d", lists(m))
	}
	w.want(404, "Segment membership not found.", o, "DELETE", w.path("/members/"+m)+"/segments/"+seg, nil)
	w.want(204, "", o, "DELETE", w.path("/segments/"+seg), nil)
}

// Instructions are read and written at /api/instructions alone: the records
// they sit on answer nothing of them and take nothing of them.
func TestInstructions(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	pol := w.want(201, "", o, "POST", w.path("/policies"), map[string]any{"name": "Rules"})["id"].(string)
	seg := w.want(201, "", o, "POST", w.path("/segments"), map[string]any{"name": "Level 2"})["id"].(string)
	g := w.want(201, "", o, "POST", w.path("/groups"), map[string]any{"name": "Acme"})["id"].(string)

	for _, id := range []string{"settings", seg, pol, g} {
		w.want(204, "", o, "PATCH", w.path("/instructions/"+id), map[string]any{"person_instruction": "For people.", "agent_instruction": "For agents."})
	}
	// An Operator reads them and writes none.
	for _, id := range []string{"settings", seg, pol, g} {
		w.want(403, "Insufficient permissions.", m, "PATCH", w.path("/instructions/"+id), map[string]any{"agent_instruction": "No."})
	}
	w.want(404, "Record not found.", o, "PATCH", w.path("/instructions/nope"), map[string]any{"agent_instruction": "No."})
	w.want(404, "Group not found.", o, "PATCH", w.path("/instructions/grp_nope"), map[string]any{"agent_instruction": "No."})
	w.want(400, "Unknown parameter: id.", o, "GET", w.path("/instructions?id="+g), nil)

	_, all := w.as(o, "GET", w.path("/instructions"), nil)
	kinds := map[string]map[string]any{}
	for _, x := range all["instructions"].([]any) {
		row := x.(map[string]any)
		kinds[row["id"].(string)] = row
	}
	for id, kind := range map[string]string{"settings": "organization", seg: "segment", pol: "policy", g: "group"} {
		if row := kinds[id]; row == nil || row["kind"] != kind || row["person_instruction"] != "For people." || row["agent_instruction"] != "For agents." {
			t.Fatalf("%s: %v", id, row)
		}
	}

	// Cleared by an empty one, and the other stays.
	w.want(204, "", o, "PATCH", w.path("/instructions/"+g), map[string]any{"agent_instruction": ""})
	var person, agent sql.NullString
	w.db.QueryRow("SELECT person_instruction,agent_instruction FROM groups WHERE id=?", g).Scan(&person, &agent)
	if person.String != "For people." || agent.Valid {
		t.Fatalf("after clearing: %v %v", person, agent)
	}

	// The records answer none of it, and a write to one is not kept.
	for _, l := range []struct{ path, key string }{{"/segments", "segments"}, {"/groups", "groups"}, {"/policies", "policies"}} {
		_, list := w.as(o, "GET", w.path(l.path), nil)
		for _, x := range list[l.key].([]any) {
			for _, f := range []string{"person_instruction", "agent_instruction"} {
				if _, there := x.(map[string]any)[f]; there {
					t.Fatalf("%s answers %s", l.path, f)
				}
			}
		}
	}
	if _, there := w.setting(o, "agent_instruction"); there {
		t.Fatal("/settings answers agent_instruction")
	}
	w.want(400, "Unknown field: person_instruction.", o, "PATCH", w.path("/groups/"+g), map[string]any{"person_instruction": "Not here."})
	w.db.QueryRow("SELECT person_instruction FROM groups WHERE id=?", g).Scan(&person)
	if person.String != "For people." {
		t.Fatalf("/groups wrote an instruction: %v", person)
	}
}

func TestMembers(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	const secret = "a long enough password"
	w.want(403, "Insufficient permissions.", m, "POST", w.path("/members"), map[string]any{"email": "new@example.com", "password": secret})
	w.want(400, "password is required.", o, "POST", w.path("/members"), map[string]any{"email": "new@example.com"})
	made := w.want(201, "", o, "POST", w.path("/members"), map[string]any{"email": "New@Example.com", "role": "power", "password": secret, "first_name": "New", "last_name": "Person"})
	if _, said := made["delivered"]; said || made["role"] != "power" || made["added_by_id"] != o {
		t.Fatalf("added as %v", made)
	}
	newID := made["user_id"].(string)
	var first, last, stored string
	w.db.QueryRow("SELECT first_name,last_name,password_hash FROM users WHERE id=?", newID).Scan(&first, &last, &stored)
	if first != "New" || last != "Person" || !common.PasswordMatches(stored, secret) {
		t.Fatalf("%q %q, the password matching: %v", first, last, common.PasswordMatches(stored, secret))
	}
	w.want(409, "Member already exists.", o, "POST", w.path("/members"), map[string]any{"email": "new@example.com", "password": secret})
	// There is no seat limit, so a second one goes, with no name: the address
	// stands in where one is shown.
	second := w.want(201, "", o, "POST", w.path("/members"), map[string]any{"email": "another@example.com", "password": secret})
	if second["first_name"] != "" || second["last_name"] != "" {
		t.Fatalf("named %v", second)
	}
	// What was typed never reaches the trail.
	var payload string
	w.db.QueryRow("SELECT payload FROM audit WHERE path='/api/members' AND status=201 ORDER BY id LIMIT 1").Scan(&payload)
	if strings.Contains(payload, secret) || !strings.Contains(payload, "New@Example.com") {
		t.Fatalf("the trail keeps %q", payload)
	}

	w.want(403, "Cannot change the owner except by transfer.", o, "PATCH", w.path("/members/"+o), map[string]any{"role": "admin"})
	w.want(400, "Send exactly one of role, disabled, active_from and active_until or new_segments or new_policies.", o, "PATCH", w.path("/members/"+newID), map[string]any{"role": "admin", "disabled": true})
	w.want(204, "", o, "PATCH", w.path("/members/"+m), map[string]any{"role": "admin"})
	w.want(403, "Cannot change your own membership here.", m, "PATCH", w.path("/members/"+m), map[string]any{"disabled": true})
	w.want(403, "Cannot change your own membership here.", m, "PATCH", w.path("/members/me"), map[string]any{"role": "power"})
	w.want(204, "", o, "PATCH", w.path("/members/"+m), map[string]any{"first_name": "Someone"})
	w.want(400, "Send exactly one of first_name and last_name or password.", m, "PATCH", w.path("/members/me"), map[string]any{"first_name": "Me", "password": secret})
	w.want(403, "Cannot change the owner except by transfer.", m, "DELETE", w.path("/members/"+o), nil)
	w.want(204, "", o, "PATCH", w.path("/members/"+m), map[string]any{"role": "operator"})
	w.want(400, "active_until must be after active_from.", o, "PATCH", w.path("/members/"+m), map[string]any{"active_from": 2000, "active_until": 1000})

	// Disabling a member ends their Sessions.
	w.want(204, "", o, "PATCH", w.path("/members/"+m), map[string]any{"disabled": true})
	w.want(401, "Authentication required.", m, "GET", w.path("/members"), nil)
	w.want(204, "", o, "DELETE", w.path("/members/"+m), nil)
	w.want(404, "Member not found.", o, "DELETE", w.path("/members/"+m), nil)
}

// A name is one change, its two halves together; either left out is blank.
// It is an Admin's to change, on any member up to their rank and on
// themselves; below Admin nobody changes one, their own included.
func TestNames(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	name := func(id string) string {
		t.Helper()
		var first, last string
		w.db.QueryRow("SELECT first_name,last_name FROM users WHERE id=?", id).Scan(&first, &last)
		return first + "|" + last
	}
	w.want(403, "Insufficient permissions.", m, "PATCH", w.path("/members/me"), map[string]any{"first_name": "Ada", "last_name": "Lovelace"})
	w.want(204, "", o, "PATCH", w.path("/members/"+m), map[string]any{"first_name": "Ada", "last_name": "Lovelace"})
	if got := name(m); got != "Ada|Lovelace" {
		t.Fatalf("named %q", got)
	}
	row := w.want(200, "", m, "GET", w.path("/members?user_id=me"), nil)["members"].([]any)[0].(map[string]any)
	if row["first_name"] != "Ada" || row["last_name"] != "Lovelace" {
		t.Fatalf("the row reads %v", row)
	}
	if _, there := row["name"]; there {
		t.Fatalf("the row still has name: %v", row)
	}
	w.want(204, "", o, "PATCH", w.path("/members/"+m), map[string]any{"last_name": "King"})
	if got := name(m); got != "|King" {
		t.Fatalf("named %q", got)
	}
	w.want(400, "first_name exceeds 60 characters.", o, "PATCH", w.path("/members/"+m), map[string]any{"first_name": strings.Repeat("a", 61), "last_name": ""})
	w.want(204, "", o, "PATCH", w.path("/members/me"), map[string]any{"first_name": "Grace", "last_name": "Hopper"})
	if got := name(o); got != "Grace|Hopper" {
		t.Fatalf("own name %q", got)
	}
	// An Admin reaches no higher than their rank.
	w.want(204, "", o, "PATCH", w.path("/members/"+m), map[string]any{"role": "admin"})
	w.want(403, "Insufficient permissions.", m, "PATCH", w.path("/members/"+o), map[string]any{"first_name": "Someone", "last_name": "Else"})
	w.want(204, "", m, "PATCH", w.path("/members/me"), map[string]any{"first_name": "Ada", "last_name": ""})
}

// Through single sign-on the provider holds the password: a member is added
// without one, and one sent is refused.
func TestAddMemberBySSO(t *testing.T) {
	w := newWorld(t)
	o := w.owner
	w.exec(`INSERT OR REPLACE INTO settings (key,value) VALUES ('sign_in','{"password":{"enabled":false},"sso":{"enabled":true,"issuer":"https://sso.example","client_id":"client"}}')`)
	w.exec("UPDATE sessions SET via='sso'")
	w.want(409, "password requires sign_in.password.enabled.", o, "POST", w.path("/members"), map[string]any{"email": "new@example.com", "password": "a long enough password"})
	made := w.want(201, "", o, "POST", w.path("/members"), map[string]any{"email": "new@example.com", "first_name": "New"})
	var hash sql.NullString
	var first string
	w.db.QueryRow("SELECT password_hash,first_name FROM users WHERE id=?", made["user_id"]).Scan(&hash, &first)
	if hash.Valid || first != "New" {
		t.Fatalf("added with password_hash %v, first_name %q", hash, first)
	}
}

// An Admin sets another member's password, up to their own rank, and every
// person Session of that member's ends; only where people sign in with one.
func TestSetMemberPassword(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	const next = "another long password"
	w.exec("INSERT INTO users (id,email,created_at,role) VALUES ('usr_admin','admin@example.com',1,'admin')")
	w.exec("INSERT INTO sessions (id,user_id,kind,via,token_hash,created_at,expires_at) VALUES ('ses_admin','usr_admin','person','password',?,1,?)",
		common.SessionHash("tok-admin"), time.Now().Unix()+3600)
	w.cookies["usr_admin"] = common.CookieName + "=tok-admin"
	stored := func(id string) string {
		t.Helper()
		var hash sql.NullString
		w.db.QueryRow("SELECT password_hash FROM users WHERE id=?", id).Scan(&hash)
		return hash.String
	}

	w.want(403, "Insufficient permissions.", m, "PATCH", w.path("/members/usr_admin"), map[string]any{"password": next})
	w.want(400, "Send exactly one of password or the other fields.", o, "PATCH", w.path("/members/"+m), map[string]any{"password": next, "role": "power"})
	w.want(404, "Member not found.", o, "PATCH", w.path("/members/usr_none"), map[string]any{"password": next})
	w.want(403, "Insufficient permissions.", "usr_admin", "PATCH", w.path("/members/"+o), map[string]any{"password": next})
	w.want(204, "", "usr_admin", "PATCH", w.path("/members/"+m), map[string]any{"password": next})
	if !common.PasswordMatches(stored(m), next) {
		t.Fatal("the password was not set")
	}
	w.want(401, "Authentication required.", m, "GET", w.path("/members?user_id=me"), nil)
	w.want(200, "", "usr_admin", "GET", w.path("/members?user_id=me"), nil)
	var payload string
	w.db.QueryRow("SELECT COALESCE(payload,'') FROM audit WHERE method='PATCH' AND path=? AND status=204", "/api/members/"+m).Scan(&payload)
	if strings.Contains(payload, next) {
		t.Fatalf("the trail keeps %q", payload)
	}
	w.want(204, "", o, "PATCH", w.path("/members/usr_admin"), map[string]any{"password": next})
	w.want(401, "Authentication required.", "usr_admin", "GET", w.path("/members?user_id=me"), nil)

	// Through single sign-on there is no password to set.
	w.exec(`INSERT OR REPLACE INTO settings (key,value) VALUES ('sign_in','{"password":{"enabled":false},"sso":{"enabled":true,"issuer":"https://sso.example","client_id":"client"}}')`)
	w.exec("UPDATE sessions SET via='sso' WHERE user_id=?", o)
	w.want(409, "password requires sign_in.password.enabled.", o, "PATCH", w.path("/members/usr_admin"), map[string]any{"password": "a third long password"})
	if !common.PasswordMatches(stored("usr_admin"), next) {
		t.Fatal("the password changed through single sign-on")
	}
}

func TestTransfer(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	owner := map[string]any{"role": "owner"}
	w.want(403, "Insufficient permissions.", m, "PATCH", w.path("/members/"+m), owner)
	w.want(403, "Cannot change role to owner on yourself.", o, "PATCH", w.path("/members/"+o), owner)
	w.want(400, "Send exactly one of role or the other fields.", o, "PATCH", w.path("/members/"+m), map[string]any{"role": "owner", "disabled": true})
	w.want(404, "Member not found.", o, "PATCH", w.path("/members/usr_none"), owner)
	w.want(400, "role must be one of limited, operator, power or admin.", o, "POST", w.path("/members"), map[string]any{"email": "new@example.com", "role": "owner"})
	w.want(204, "", o, "PATCH", w.path("/members/"+m), map[string]any{"active_from": 2000000000})
	w.want(404, "Member not found.", o, "PATCH", w.path("/members/"+m), owner)
	w.want(204, "", o, "PATCH", w.path("/members/"+m), map[string]any{"active_from": nil})

	w.want(204, "", o, "PATCH", w.path("/members/"+m), owner)
	roles := func(id string) string {
		var role string
		w.db.QueryRow("SELECT role FROM users WHERE id=?", id).Scan(&role)
		return role
	}
	if roles(o) != "admin" || roles(m) != "owner" {
		t.Fatalf("%s %s", roles(o), roles(m))
	}
	w.want(403, "Insufficient permissions.", o, "PATCH", w.path("/settings/sign_in"), map[string]any{"value": signIn("password")})
	w.want(403, "Insufficient permissions.", o, "PATCH", w.path("/settings/two_factor"), map[string]any{"value": map[string]any{"method": "totp"}})
}

// signIn is a sign_in value with ways on, the provider the tests sign in
// through, and no proxy.
func signIn(ways ...string) map[string]any {
	on := func(way string) bool { return slices.Contains(ways, way) }
	return map[string]any{
		"password": map[string]any{"enabled": on("password")},
		"sso":      map[string]any{"enabled": on("sso"), "issuer": "https://sso.example", "client_id": "client"},
		"iap":      map[string]any{"enabled": on("iap"), "header": nil, "keys_url": nil, "issuer": nil, "audience": nil},
	}
}

// setting is one key's value as GET /api/settings lists it, and whether it
// is there.
func (w *world) setting(user, key string) (any, bool) {
	w.t.Helper()
	got := w.want(200, "", user, "GET", w.path("/settings"), nil)
	list, _ := got["settings"].([]any)
	for _, x := range list {
		if row := x.(map[string]any); row["key"] == key {
			return row["value"], true
		}
	}
	return nil, false
}

func TestSettings(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	path := func(key string) string { return w.path("/settings/" + key) }
	w.want(403, "Insufficient permissions.", m, "PATCH", path("retention_days"), map[string]any{"value": 30})
	w.want(204, "", o, "PATCH", path("retention_days"), map[string]any{"value": 30})
	w.want(400, "retention_days must be between 0 and 3650.", o, "PATCH", path("retention_days"), map[string]any{"value": 99999})
	w.want(400, "Unknown field: retention_days.", o, "PATCH", path("retention_days"), map[string]any{"retention_days": 30})
	w.want(400, "value is required.", o, "PATCH", path("retention_days"), map[string]any{})
	w.want(404, "Setting not found.", o, "PATCH", path("agent_instruction"), map[string]any{"value": "x"})
	w.want(404, "Setting not found.", o, "PATCH", path("nothing"), map[string]any{"value": 1})
	w.want(405, "", o, "PATCH", w.path("/settings"), map[string]any{"retention_days": 30})
	w.want(400, "personal_devices must be { enabled, limit }.", o, "PATCH", path("personal_devices"), map[string]any{"value": map[string]any{"enabled": false}})
	w.want(400, "enabled must be a boolean.", o, "PATCH", path("personal_devices"), map[string]any{"value": map[string]any{"enabled": "yes", "limit": 5}})
	w.want(400, "personal_devices.limit must be between 0 and 10000.", o, "PATCH", path("personal_devices"), map[string]any{"value": map[string]any{"enabled": true, "limit": 10001}})
	w.want(204, "", o, "PATCH", path("personal_devices"), map[string]any{"value": map[string]any{"enabled": false, "limit": 7}})
	if got, _ := w.setting(o, "personal_devices"); fmt.Sprint(got) != "map[enabled:false limit:7]" {
		t.Fatalf("personal_devices read %v", got)
	}
	if got := w.want(200, "", m, "GET", w.path("/settings?key=retention_days"), nil); got["total"] != float64(1) || got["retention_limit"] != float64(3650) {
		t.Fatalf("?key= read %v", got)
	}
	w.want(400, "Unknown parameter: name.", o, "GET", w.path("/settings?name=x"), nil)
	w.want(204, "", o, "PATCH", path("personal_devices"), map[string]any{"value": map[string]any{"enabled": true, "limit": 5}})
	w.want(204, "", o, "PATCH", path("retention_days"), map[string]any{"value": 3650})

	// Sign-in is one value, checked as a whole: any of the ways in, one of
	// them at least.
	const shape = "sign_in must be { password: { enabled }, sso: { enabled, issuer, client_id, client_secret }, iap: { enabled, header, keys_url, issuer, audience, email_claim } }."
	w.want(400, shape, o, "PATCH", path("sign_in"), map[string]any{"value": "password"})
	w.want(400, shape, o, "PATCH", path("sign_in"), map[string]any{"value": map[string]any{"method": "password",
		"sso": map[string]any{"issuer": nil, "client_id": nil}}})
	noIAP := signIn("password")
	delete(noIAP, "iap")
	w.want(400, shape, o, "PATCH", path("sign_in"), map[string]any{"value": noIAP})
	// A provider is kept while it is off, for later.
	w.exec(`INSERT OR REPLACE INTO settings (key,value) VALUES ('sign_in','{"password":{"enabled":true},"sso":{"enabled":false,"issuer":"https://sso.example","client_id":"client","client_secret":"sealed"}}')`)
	for _, on := range []any{"yes", nil, 1} {
		bad := signIn("password")
		bad["password"] = map[string]any{"enabled": on}
		w.want(400, "sign_in.password.enabled must be a boolean.", o, "PATCH", path("sign_in"), map[string]any{"value": bad})
	}
	w.want(409, "sign_in requires one method enabled.", o, "PATCH", path("sign_in"), map[string]any{"value": signIn()})
	noProvider := signIn("password", "sso")
	noProvider["sso"].(map[string]any)["client_id"] = nil
	w.want(409, "sign_in.sso.enabled requires sign_in.sso.issuer and sign_in.sso.client_id.", o, "PATCH", path("sign_in"), map[string]any{"value": noProvider})
	w.want(409, "sign_in.iap.enabled requires sign_in.iap.header, sign_in.iap.keys_url, sign_in.iap.issuer and sign_in.iap.audience.", o, "PATCH", path("sign_in"), map[string]any{"value": signIn("password", "iap")})
	// The way this Session came in is never turned off from it.
	w.want(403, "Cannot change sign_in.password.enabled from a Session it signed in.", o, "PATCH", path("sign_in"), map[string]any{"value": signIn("sso")})
	// Blank keeps the secret there; it is never answered.
	w.want(204, "", o, "PATCH", path("sign_in"), map[string]any{"value": signIn("password")})
	if got := common.SignInOf(w.kept("sign_in")); got.SSO.ClientSecret != "sealed" || got.Ways() != "password" || got.IAP.EmailClaim != "email" {
		t.Fatalf("sign_in is now %+v", got)
	}
	// Both on at once, and nobody is signed out.
	w.want(204, "", o, "PATCH", path("sign_in"), map[string]any{"value": signIn("password", "sso")})
	w.want(200, "", m, "GET", w.path("/members"), nil)
	w.want(200, "", o, "GET", w.path("/members"), nil)
	if got := common.SignInOf(w.kept("sign_in")); got.Ways() != "password sso" {
		t.Fatalf("sign_in is now %+v", got)
	}
	w.exec("INSERT INTO sessions (id,user_id,kind,via,token_hash,created_at,expires_at) VALUES ('ses_sso',?,'person','sso',?,?,?)",
		o, common.SessionHash("tok-sso"), time.Now().Unix(), time.Now().Unix()+3600)
	password := w.cookies[o]
	w.cookies[o] = common.CookieName + "=tok-sso"
	// A Session single sign-on opened neither moves the provider it came
	// through nor turns it off.
	moved := signIn("password", "sso")
	moved["sso"].(map[string]any)["client_id"] = "another"
	w.want(403, "Cannot change sign_in.sso from a Session it signed in.", o, "PATCH", path("sign_in"), map[string]any{"value": moved})
	w.want(403, "Cannot change sign_in.sso.enabled from a Session it signed in.", o, "PATCH", path("sign_in"), map[string]any{"value": signIn("password")})
	// Turning the password off signs out every password Session, the owner's
	// own among them.
	w.want(204, "", o, "PATCH", path("sign_in"), map[string]any{"value": signIn("sso")})
	w.want(401, "Authentication required.", m, "GET", w.path("/members"), nil)
	w.want(200, "", o, "GET", w.path("/members"), nil)
	w.cookies[o] = password
	w.want(401, "Authentication required.", o, "GET", w.path("/members"), nil)
	w.cookies[o] = common.CookieName + "=tok-sso"

	got := w.want(200, "", o, "GET", w.path("/settings?resolve=true"), nil)
	if got["retention_limit"] != float64(3650) || got["total"] != float64(6) {
		t.Fatalf("the settings read %v", got)
	}
	value, _ := w.setting(o, "sign_in")
	sso, _ := value.(map[string]any)["sso"].(map[string]any)
	if fmt.Sprint(value) != "map[iap:map[audience:<nil> email_claim:email enabled:false header:<nil> issuer:<nil> keys_url:<nil>] "+
		"password:map[enabled:false] sso:map[client_id:client enabled:true issuer:https://sso.example]]" {
		t.Fatalf("sign_in read %v", value)
	}
	if _, secret := sso["client_secret"]; secret {
		t.Fatal("the sealed secret was answered")
	}
	if two, _ := w.setting(o, "two_factor"); fmt.Sprint(two) != "map[method:off]" {
		t.Fatalf("two_factor read %v", two)
	}

	// A second start leaves the settings as they are, one row a key.
	var before, n int
	w.db.QueryRow("SELECT COUNT(*) FROM settings").Scan(&before)
	made, err := routes.Bootstrap(t.Context(), w.db, "else@example.com", "")
	if made || err != nil {
		t.Fatalf("%v %v", made, err)
	}
	w.db.QueryRow("SELECT COUNT(*) FROM settings").Scan(&n)
	if n != before || n == 0 {
		t.Fatalf("%d settings, from %d", n, before)
	}
	if _, err := w.db.Exec("INSERT INTO settings (key,value) VALUES ('sign_in','{}')"); err == nil {
		t.Fatal("a second sign_in went in")
	}
	// A start is the first only while there is no owner: with every setting
	// gone, the owner is still there, so nothing is made again, and each
	// setting reads as its default.
	w.exec("DELETE FROM settings")
	if made, err := routes.Bootstrap(t.Context(), w.db, "else@example.com", ""); made || err != nil {
		t.Fatalf("with no settings rows: %v %v", made, err)
	}
	if got, err := common.LoadSettings(t.Context(), w.db); err != nil || got.SignIn != "password" || got.RetentionDays != common.RetentionFirst || !got.PersonalDevices || got.PersonalLimit != 5 || got.SSOIssuer.Valid || got.TwoFactor != "off" {
		t.Fatalf("defaults read %+v: %v", got, err)
	}
}

// kept is the text a key is kept as.
func (w *world) kept(key string) string {
	w.t.Helper()
	var v string
	w.db.QueryRow("SELECT value FROM settings WHERE key=?", key).Scan(&v)
	return v
}

// Email needs a server to send codes with; off and TOTP do not.
func TestTwoFactorSetting(t *testing.T) {
	w := newWorld(t)
	path := w.path("/settings/two_factor")
	to := func(method any) map[string]any {
		return map[string]any{"value": map[string]any{"method": method}}
	}
	w.want(409, "two_factor.method email requires mail.host.", w.owner, "PATCH", path, to("email"))
	for _, v := range []any{"both", "either", "", nil} {
		w.want(400, "two_factor.method must be one of off, totp or email.", w.owner, "PATCH", path, to(v))
	}
	w.want(400, "two_factor must be { method }.", w.owner, "PATCH", path, map[string]any{"value": "totp"})
	w.want(400, "two_factor must be { method }.", w.owner, "PATCH", path, map[string]any{"value": map[string]any{"enabled": true, "method": "totp"}})
	w.want(204, "", w.owner, "PATCH", path, to("totp"))
	if got, _ := w.setting(w.member, "two_factor"); fmt.Sprint(got) != "map[method:totp]" {
		t.Fatalf("the settings read %v", got)
	}
	if got, err := common.LoadSettings(t.Context(), w.db); err != nil || got.TwoFactor != "totp" {
		t.Fatalf("required reads %+v: %v", got, err)
	}
	w.want(204, "", w.owner, "PATCH", path, to("off"))
	if got, err := common.LoadSettings(t.Context(), w.db); err != nil || got.TwoFactor != "off" || w.kept("two_factor") != `{"method":"off"}` {
		t.Fatalf("off reads %+v, kept %q: %v", got, w.kept("two_factor"), err)
	}
	w.want(403, "Insufficient permissions.", w.member, "PATCH", path, to("totp"))

	w.want(204, "", w.owner, "PATCH", w.path("/settings/mail"), mailValue("mail.example", nil))
	w.want(204, "", w.owner, "PATCH", path, to("email"))
	if got, _ := w.setting(w.member, "two_factor"); fmt.Sprint(got) != "map[method:email]" {
		t.Fatalf("the settings read %v", got)
	}
	// The server is not taken away while codes are sent through it.
	w.want(409, "two_factor.method email requires mail.host.", w.owner, "PATCH", w.path("/settings/mail"), mailValue("", nil))
	w.want(204, "", w.owner, "PATCH", path, to("off"))
	w.want(204, "", w.owner, "PATCH", w.path("/settings/mail"), mailValue("", nil))
}

// mailValue is a mail value at host, from an address there, with password
// when it is not nil.
func mailValue(host string, password any) map[string]any {
	v := map[string]any{"host": host, "port": 587, "user": "viewscale", "from": "viewscale@example.com"}
	if host == "" {
		v["from"] = nil
	}
	if password != nil {
		v["password"] = password
	}
	return map[string]any{"value": v}
}

// The mail server: checked as a whole, the owner's, its password sealed and
// never answered, kept when a write leaves it out.
func TestMailSetting(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	path := w.path("/settings/mail")
	if got, _ := w.setting(m, "mail"); fmt.Sprint(got) != "map[from:<nil> host:<nil> password_set:false port:587 user:<nil>]" {
		t.Fatalf("mail read %v", got)
	}
	w.want(403, "Insufficient permissions.", m, "PATCH", path, mailValue("mail.example", "secret"))
	w.exec("UPDATE users SET role='admin' WHERE id=?", m)
	w.want(403, "Insufficient permissions.", m, "PATCH", path, mailValue("mail.example", "secret"))
	w.want(400, "mail must be { host, port, user, password, from }.", o, "PATCH", path, map[string]any{"value": map[string]any{"host": "mail.example"}})
	bad := func(field string, v any) map[string]any {
		body := mailValue("mail.example", nil)
		body["value"].(map[string]any)[field] = v
		return body
	}
	w.want(400, "mail.port must be between 1 and 65535.", o, "PATCH", path, bad("port", 0))
	w.want(400, "mail.port must be between 1 and 65535.", o, "PATCH", path, bad("port", 65536))
	w.want(400, "mail.port must be between 1 and 65535.", o, "PATCH", path, bad("port", "smtp"))
	w.want(400, "mail.host must be a host name or an IP address.", o, "PATCH", path, bad("host", "mail example"))
	w.want(400, "mail.from must be an email address.", o, "PATCH", path, bad("from", "viewscale"))
	w.want(400, "mail.from must be an email address.", o, "PATCH", path, bad("from", "ViewScale <viewscale@example.com>"))
	w.want(409, "mail.host requires mail.from.", o, "PATCH", path, bad("from", nil))

	// Sealed as it is written, and never read back.
	w.want(204, "", o, "PATCH", path, mailValue("mail.example", "secret"))
	kept := common.MailOf(w.kept("mail"))
	if kept.Password == "" || strings.Contains(w.kept("mail"), "secret") {
		t.Fatalf("mail kept as %s", w.kept("mail"))
	}
	if plain, err := common.Unseal(w.seal, kept.Password); err != nil || plain != "secret" {
		t.Fatalf("the password opens as %q: %v", plain, err)
	}
	got, _ := w.setting(m, "mail")
	if fmt.Sprint(got) != "map[from:viewscale@example.com host:mail.example password_set:true port:587 user:viewscale]" {
		t.Fatalf("mail read %v", got)
	}
	if body := w.want(200, "", o, "GET", w.path("/settings?key=mail"), nil); strings.Contains(fmt.Sprint(body), kept.Password) {
		t.Fatalf("the sealed password was answered: %v", body)
	}

	// Left out, or blank, the password stays as it was.
	for _, password := range []any{nil, ""} {
		w.want(204, "", o, "PATCH", path, bad("port", 465))
		if password != nil {
			body := bad("port", 465)
			body["value"].(map[string]any)["password"] = password
			w.want(204, "", o, "PATCH", path, body)
		}
		if again := common.MailOf(w.kept("mail")); again.Password != kept.Password || again.Port != 465 {
			t.Fatalf("mail kept as %+v", again)
		}
	}
	// It goes with the user.
	w.want(204, "", o, "PATCH", path, bad("user", nil))
	if again := common.MailOf(w.kept("mail")); again.Password != "" || again.User != "" {
		t.Fatalf("mail kept as %+v with no user", again)
	}
	if got, _ := w.setting(m, "mail"); got.(map[string]any)["password_set"] != false {
		t.Fatalf("mail read %v", got)
	}
}

// A test message goes to the caller's own address through mail as it is
// saved, and a refusal is the mail server's.
func TestMailTest(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	path := w.path("/settings/mail/test")
	w.want(409, "mail test requires mail.host.", o, "POST", path, nil)
	w.want(204, "", o, "PATCH", w.path("/settings/mail"), mailValue("mail.example", "secret"))
	w.want(403, "Insufficient permissions.", m, "POST", path, nil)
	w.want(405, "", o, "GET", path, nil)
	w.exec("UPDATE users SET role='admin' WHERE id=?", m)
	w.want(204, "", m, "POST", path, nil)
	w.want(204, "", o, "POST", path, nil)
	if len(w.mail.sent) != 2 {
		t.Fatalf("sent %+v", w.mail.sent)
	}
	for i, to := range []string{"member@example.com", "owner@example.com"} {
		l := w.mail.sent[i]
		if l.to != to || l.subject == "" || l.through.Host != "mail.example" || l.through.Password != "secret" || l.through.From != "viewscale@example.com" {
			t.Fatalf("message %d: %+v", i, l)
		}
	}
	w.mail.fail = errors.New("535 5.7.8 Authentication failed.")
	w.want(502, "Mail failed: 535 5.7.8 Authentication failed.", o, "POST", path, nil)
}

// held is whether user has TOTP.
func (w *world) held(user string) bool {
	w.t.Helper()
	var n int
	if err := w.db.QueryRow("SELECT COUNT(*) FROM users WHERE id=? AND totp_secret IS NOT NULL", user).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n == 1
}

// holds gives user TOTP.
func (w *world) holds(user string) {
	w.t.Helper()
	w.exec("UPDATE users SET totp_secret='sealed',totp_used_step=7 WHERE id=?", user)
}

// What a member was given is on their row, ids and, resolved, the records;
// it is given and taken away member first, and the members list narrows to
// those given one.
func TestGrants(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	seg := w.segment()
	row := func(user, id, query string) map[string]any {
		t.Helper()
		got := w.want(200, "", user, "GET", w.path("/members?user_id="+id+query), nil)
		list, _ := got["members"].([]any)
		if len(list) != 1 {
			t.Fatalf("members?user_id=%s: %v", id, got)
		}
		return list[0].(map[string]any)
	}
	if ids := fmt.Sprint(row(o, m, "")["segment_ids"]); ids != "["+seg+"]" {
		t.Fatalf("segment_ids %s", ids)
	}
	resolved := row(o, m, "&resolve=true")
	if segs, _ := resolved["segments"].([]any); len(segs) != 1 || segs[0].(map[string]any)["name"] != "Default Segment" {
		t.Fatalf("segments %v", resolved["segments"])
	}
	if _, there := resolved["user"]; there {
		t.Fatal("a member row resolved its own user_id")
	}
	w.want(204, "", o, "DELETE", w.path("/members/"+m+"/segments/"+seg), nil)
	w.want(404, "Segment membership not found.", o, "DELETE", w.path("/members/"+m+"/segments/"+seg), nil)
	if ids := fmt.Sprint(row(o, m, "")["segment_ids"]); ids != "[]" {
		t.Fatalf("segment_ids %s once taken away", ids)
	}
	if got := w.want(200, "", o, "GET", w.path("/members?segment_id="+seg), nil); got["total"] != float64(1) {
		t.Fatalf("members given the Segment: %v", got)
	}
	w.want(201, "", o, "POST", w.path("/members/"+m+"/segments/"+seg), nil)
	w.want(201, "", o, "POST", w.path("/members/"+m+"/segments/"+seg), nil)
	w.want(404, "Segment not found.", o, "POST", w.path("/members/"+m+"/segments/seg_none"), nil)
	w.want(404, "Member not found.", o, "POST", w.path("/members/usr_none/segments/"+seg), nil)
	w.want(403, "Insufficient permissions.", m, "POST", w.path("/members/me/segments/"+seg), nil)
	w.want(201, "", o, "POST", w.path("/members/me/segments/"+seg), nil)
	if got := w.want(200, "", o, "GET", w.path("/members?segment_id="+seg), nil); got["total"] != float64(2) {
		t.Fatalf("members given the Segment: %v", got)
	}
	w.want(400, "Unknown parameter: include.", o, "GET", w.path("/segments?include=members"), nil)
}

// Your own account is /api/me, and under /api/members/me: your row for
// anybody signed in, your own Connections, and signing out everywhere, yours
// or, for an Admin, somebody else's below them.
func TestOwnAccount(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	w.exec("UPDATE users SET role='limited' WHERE id=?", m)
	got := w.want(200, "", m, "GET", w.path("/members?user_id=me"), nil)
	rows, _ := got["members"].([]any)
	if len(rows) != 1 {
		t.Fatalf("members?user_id=me: %v", got)
	}
	if row := rows[0].(map[string]any); row["user_id"] != m || row["email"] != "member@example.com" || row["role"] != "limited" {
		t.Fatalf("members?user_id=me: %v", row)
	}
	if me := w.want(200, "", m, "GET", w.path("/me"), nil); me["user_id"] != m || me["role"] != "limited" || me["totp"] != false || me["session_id"] != "ses_"+m {
		t.Fatalf("me: %v", me)
	}
	// Every list is every role's, scoped: below Operator, the members list is
	// your own row, and below Admin the Connections are your own.
	if all := w.want(200, "", m, "GET", w.path("/members"), nil); all["total"] != float64(1) {
		t.Fatalf("Limited reads %v", all)
	}
	if all := w.want(200, "", o, "GET", w.path("/members"), nil); all["total"] != float64(2) {
		t.Fatalf("the owner reads %v", all)
	}
	for _, path := range []string{"/sessions", "/sessions?user_id=me"} {
		sessions := w.want(200, "", m, "GET", w.path(path), nil)
		if list, _ := sessions["sessions"].([]any); len(list) != 1 || list[0].(map[string]any)["user_id"] != m {
			t.Fatalf("%s: %v", path, sessions)
		}
	}
	if all := w.want(200, "", o, "GET", w.path("/sessions"), nil); all["total"] != float64(2) {
		t.Fatalf("the owner reads %v", all)
	}
	// No row in the list carries an account, the caller's own included: that
	// is /api/me's.
	for _, x := range w.want(200, "", o, "GET", w.path("/members"), nil)["members"].([]any) {
		for _, f := range []string{"session_id", "via", "totp", "two_factor"} {
			if _, there := x.(map[string]any)[f]; there {
				t.Fatalf("%s on %v", f, x)
			}
		}
	}
	w.want(403, "Insufficient permissions.", m, "DELETE", w.path("/members/"+o+"/sessions"), nil)
	w.want(404, "Member not found.", o, "DELETE", w.path("/members/usr_none/sessions"), nil)
	w.want(204, "", o, "DELETE", w.path("/members/"+m+"/sessions"), nil)
	w.want(401, "Authentication required.", m, "GET", w.path("/members?user_id=me"), nil)
	w.want(401, "Authentication required.", m, "GET", w.path("/me"), nil)
	w.want(204, "", o, "DELETE", w.path("/members/me/sessions"), nil)
	w.want(401, "Authentication required.", o, "GET", w.path("/members?user_id=me"), nil)
	w.want(401, "Authentication required.", o, "GET", w.path("/me"), nil)
}

// /api/me is one object: the caller's member row, their Session and 2FA where
// a person signed in, and what the web app draws itself from.
func TestMe(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	w.exec("UPDATE users SET first_name='Ada',last_name='Lovelace' WHERE id=?", m)
	w.exec(`INSERT OR REPLACE INTO settings (key,value) VALUES ('two_factor','{"method":"totp"}'),('personal_devices','{"enabled":false,"limit":3}')`)
	me := w.want(200, "", m, "GET", w.path("/me"), nil)
	for _, f := range []string{"members", "total", "page", "size", "name", "email_codes"} {
		if _, there := me[f]; there {
			t.Fatalf("me answers %s: %v", f, me)
		}
	}
	want := map[string]any{"user_id": m, "email": "member@example.com", "first_name": "Ada", "last_name": "Lovelace", "role": "operator",
		"session_id": "ses_" + m, "via": "password", "totp": false, "two_factor": "totp", "personal_devices": false,
		"version": common.Version}
	for f, v := range want {
		if me[f] != v {
			t.Errorf("me %s is %v, want %v", f, me[f], v)
		}
	}
	if fmt.Sprint(me["sign_in"]) != "[password]" {
		t.Errorf("me sign_in is %v", me["sign_in"])
	}
	for _, f := range []string{"segment_ids", "device_ids"} {
		if _, list := me[f].([]any); !list {
			t.Errorf("me %s is %v", f, me[f])
		}
	}
	if ids := fmt.Sprint(me["segment_ids"]); ids != "["+w.segment()+"]" {
		t.Errorf("me segment_ids %s", ids)
	}
	if owner := w.want(200, "", o, "GET", w.path("/me"), nil); owner["user_id"] != o || owner["role"] != "owner" {
		t.Fatalf("the owner's me: %v", owner)
	}
	w.want(400, "Unknown parameter: resolve.", m, "GET", w.path("/me?resolve=true"), nil)
	w.want(400, "Unknown parameter: user_id.", m, "GET", w.path("/me?user_id="+o), nil)
	w.want(405, "", m, "PATCH", w.path("/me"), map[string]any{"first_name": "X"})
	w.want(401, "Authentication required.", "", "GET", w.path("/me"), nil)

	// An API key is no person: its member row, without a Session's account.
	key := w.want(201, "", o, "POST", w.path("/sessions"), map[string]any{"kind": "api_key", "name": "ticket system"})
	r := httptest.NewRequest("GET", "/api/me", nil)
	r.Host = host
	r.Header.Set("Authorization", "Bearer "+key["key"].(string))
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	var byKey map[string]any
	json.Unmarshal(rec.Body.Bytes(), &byKey)
	if rec.Code != 200 || byKey["user_id"] != o || byKey["role"] != "owner" || fmt.Sprint(byKey["sign_in"]) != "[password]" {
		t.Fatalf("by an API key: %d %v", rec.Code, byKey)
	}
	for _, f := range []string{"session_id", "via", "totp", "two_factor"} {
		if _, there := byKey[f]; there {
			t.Fatalf("an API key's me answers %s: %v", f, byKey)
		}
	}

	// Disabled, or outside their time frame, a member still reads their own
	// row, with no role; every other list refuses them.
	for name, set := range map[string]string{
		"disabled":         "UPDATE users SET disabled_at=1 WHERE id=?",
		"not yet":          "UPDATE users SET active_from=4000000000 WHERE id=?",
		"no longer active": "UPDATE users SET active_from=1,active_until=2 WHERE id=?",
	} {
		w.exec(set, m)
		got, out := w.as(m, "GET", w.path("/me"), nil)
		if got != 200 || out["user_id"] != m || out["email"] != "member@example.com" || out["session_id"] != "ses_"+m {
			t.Fatalf("%s: %d %v", name, got, out)
		}
		if role, there := out["role"]; !there || role != nil {
			t.Fatalf("%s: role %v", name, out["role"])
		}
		if got, out := w.as(m, "GET", w.path("/members?user_id=me"), nil); got != 403 || out["members"] != nil {
			t.Fatalf("%s, the members list: %d %v", name, got, out)
		}
		w.exec("UPDATE users SET disabled_at=NULL,active_from=NULL,active_until=NULL WHERE id=?", m)
	}
}

// Every list takes any= alternatives: each is column=value filters, comma
// separated, all of which hold; any one alternative does, beside the rest.
func TestAnyFilter(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	w.exec("INSERT INTO users (id,email,created_at,role,disabled_at) VALUES ('usr_power','power@example.com',1,'power',5)")
	ids := func(query string) []string {
		t.Helper()
		got := w.want(200, "", o, "GET", w.path("/members?sort=email&"+query), nil)
		var out []string
		for _, x := range got["members"].([]any) {
			out = append(out, x.(map[string]any)["user_id"].(string))
		}
		if got["total"] != float64(len(out)) {
			t.Fatalf("%s: total %v of %d rows", query, got["total"], len(out))
		}
		return out
	}
	for query, want := range map[string]string{
		// Alternatives are ORed.
		"any=role=operator&any=role=power":                "[usr_member usr_power]",
		"any=role=operator":                               "[usr_member]",
		"any=role=owner&any=role=operator&any=role=power": "[usr_member " + o + " usr_power]",
		// Within one, ANDed.
		"any=role=operator,email=member@example.com":                                       "[usr_member]",
		"any=role=operator,email=owner@example.com":                                        "[]",
		"any=role=operator,email=owner@example.com&any=role=power,email=power@example.com": "[usr_power]",
		// The group is ANDed with every other filter.
		"role=operator&any=email=member@example.com&any=email=owner@example.com": "[usr_member]",
		"role=power&any=email=member@example.com&any=email=owner@example.com":    "[]",
		"any=email=member@example.com&any=email=power@example.com&role=power":    "[usr_power]",
		// The forms filters take: empty is NULL, a range, and me.
		"any=disabled_at=":                           "[usr_member " + o + "]",
		"any=disabled_at_from=1":                     "[usr_power]",
		"any=disabled_at=,role=power&any=user_id=me": "[" + o + "]",
		"any=user_id=" + m + "&any=user_id=me":       "[usr_member " + o + "]",
	} {
		if got := fmt.Sprint(ids(query)); got != want {
			t.Errorf("%s: %s, want %s", query, got, want)
		}
	}
	for _, query := range []string{"any=role", "any=", "any=role=power,", "any=role=power,email"} {
		w.want(400, "any must be filters, column=value, comma separated.", o, "GET", w.path("/members?"+query), nil)
	}
	w.want(400, "Unknown parameter: nothing.", o, "GET", w.path("/members?any=nothing=1"), nil)
	w.want(400, "Unknown parameter: limit.", o, "GET", w.path("/members?any=limit=1"), nil)
	// Scoped as the list is: below Operator, nothing but your own row.
	w.exec("UPDATE users SET role='limited' WHERE id=?", m)
	if got := w.want(200, "", m, "GET", w.path("/members?any=role=owner&any=user_id=me"), nil); got["total"] != float64(1) {
		t.Fatalf("Limited reads %v", got)
	}
}

// Owner and Admins reset anyone else's, each other's and the Owner's included.
// It ends no Session and is on the trail. Your own is TestOwnTOTP's.
func TestResetTwoFactor(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	w.exec("INSERT INTO users (id,email,first_name,last_name,created_at,role) VALUES ('usr_admin','admin@example.com','Admin','',1,'admin'),('usr_admin2','admin2@example.com','Admin','Two',1,'admin')")
	w.exec("INSERT INTO sessions (id,user_id,kind,via,token_hash,created_at,expires_at) VALUES ('ses_admin','usr_admin','person','password',?,1,?)",
		common.SessionHash("tok-admin"), time.Now().Unix()+3600)
	w.cookies["usr_admin"] = common.CookieName + "=tok-admin"
	reset := func(by, who string) {
		t.Helper()
		w.holds(who)
		w.want(204, "", by, "DELETE", w.path("/members/"+who+"/totp"), nil)
		if w.held(who) {
			t.Fatalf("%s still holds 2FA", who)
		}
	}
	reset("usr_admin", m)
	reset("usr_admin", "usr_admin2")
	reset("usr_admin", o)
	reset(o, "usr_admin")
	reset(o, m)

	// Nothing else went with it.
	w.want(200, "", "usr_admin", "GET", w.path("/members?user_id=me"), nil)
	w.want(200, "", o, "GET", w.path("/members?user_id=me"), nil)
	var trail int
	w.db.QueryRow("SELECT COUNT(*) FROM audit WHERE method='DELETE' AND path LIKE '/api/members/%/totp' AND status=204").Scan(&trail)
	if trail != 5 {
		t.Fatalf("%d on the trail", trail)
	}

	for _, role := range []string{"operator", "limited", "power"} {
		w.exec("UPDATE users SET role=? WHERE id=?", role, m)
		w.holds(o)
		w.want(403, "Insufficient permissions.", m, "DELETE", w.path("/members/"+o+"/totp"), nil)
		if !w.held(o) {
			t.Fatalf("a %s reset the Owner's", role)
		}
	}
	w.want(404, "Member not found.", o, "DELETE", w.path("/members/usr_none/totp"), nil)
}

// Agents and API keys go round 2FA altogether: it asks at a password.
func TestAPIKeysPassTwoFactor(t *testing.T) {
	w := newWorld(t)
	key := w.want(201, "", w.owner, "POST", w.path("/sessions"), map[string]any{"kind": "api_key", "name": "ticket system"})
	w.exec(`INSERT OR REPLACE INTO settings (key,value) VALUES ('two_factor','{"method":"totp"}')`)
	r := httptest.NewRequest("GET", "/api/devices", nil)
	r.Host = host
	r.Header.Set("Authorization", "Bearer "+key["key"].(string))
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestFirstStart(t *testing.T) {
	db := testDB(t)
	made, err := routes.Bootstrap(t.Context(), db, "o@example.com", "a long enough password")
	if !made || err != nil {
		t.Fatalf("%v %v", made, err)
	}
	var role, segment, policy string
	var hashed, days int
	err = db.QueryRow(`SELECT users.role,segments.name,policies.name,policies.hash IS NOT NULL,
		(SELECT CAST(settings.value AS INTEGER) FROM settings WHERE settings.key='retention_days')
		FROM segments JOIN policies ON policies.name='Default Policy'
		JOIN users ON users.email='o@example.com' WHERE segments.name='Default Segment'`).Scan(&role, &segment, &policy, &hashed, &days)
	if err != nil || role != "owner" || segment != "Default Segment" || policy != "Default Policy" || hashed != 1 || days != 3 {
		t.Fatalf("%q %q %q %d %d: %v", role, segment, policy, hashed, days, err)
	}
	var given int
	db.QueryRow("SELECT COUNT(*) FROM segment_memberships").Scan(&given)
	if given != 1 {
		t.Fatalf("the owner was given %d", given)
	}
}

// storedPassword is the hash on the account at address, "" with none.
func storedPassword(t *testing.T, db *sql.DB, address string) string {
	t.Helper()
	var stored sql.NullString
	if err := db.QueryRow("SELECT password_hash FROM users WHERE email=?", address).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	return stored.String
}

func TestFirstPasswordGiven(t *testing.T) {
	db := testDB(t)
	made, err := routes.Bootstrap(t.Context(), db, "o@example.com", "a long enough password")
	if !made || err != nil {
		t.Fatalf("%v %v", made, err)
	}
	stored := storedPassword(t, db, "o@example.com")
	if !strings.HasPrefix(stored, "$argon2id$") || !common.PasswordMatches(stored, "a long enough password") {
		t.Fatalf("stored %q", stored)
	}
}

// What cannot make the first owner stops the first start, and leaves nothing
// behind for the next one to trip over.
func TestFirstStartRefused(t *testing.T) {
	for _, c := range []struct{ name, email, password, wantErr string }{
		{"no email", "", "a long enough password", "OWNER_EMAIL must be an email address."},
		{"a bad email", "Kevin <k@a.example>", "a long enough password", "OWNER_EMAIL must be an email address."},
		{"no password", "o@example.com", "", "OWNER_PASSWORD is required."},
		{"a long password", "o@example.com", strings.Repeat("x", common.PasswordLongest+1), "OWNER_PASSWORD must be at most"},
	} {
		t.Run(c.name, func(t *testing.T) {
			db := testDB(t)
			made, err := routes.Bootstrap(t.Context(), db, c.email, c.password)
			if made || err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("%v %v", made, err)
			}
			var n int
			db.QueryRow("SELECT (SELECT COUNT(*) FROM settings)+(SELECT COUNT(*) FROM users)").Scan(&n)
			if n != 0 {
				t.Fatalf("%d rows left", n)
			}
		})
	}
}

// A later start reads neither, so it needs neither, and a bad one stops
// nothing.
func TestLaterStartIgnoresThem(t *testing.T) {
	db := testDB(t)
	if _, err := routes.Bootstrap(t.Context(), db, "o@example.com", "a long enough password"); err != nil {
		t.Fatal(err)
	}
	stored := storedPassword(t, db, "o@example.com")
	for _, c := range [][2]string{{"", ""}, {"else@example.com", "another long password"}, {"not an address", "short"}} {
		made, err := routes.Bootstrap(t.Context(), db, c[0], c[1])
		if made || err != nil {
			t.Fatalf("%q: %v %v", c, made, err)
		}
	}
	var n int
	db.QueryRow("SELECT COUNT(*) FROM users").Scan(&n)
	if n != 1 || storedPassword(t, db, "o@example.com") != stored {
		t.Fatalf("%d users, the password changed: %v", n, storedPassword(t, db, "o@example.com") != stored)
	}
}

// Deleting every account is how somebody locked out gets back in: the next
// start makes OWNER_EMAIL the owner again, with OWNER_PASSWORD, and makes
// nothing else a second time.
func TestOwnerRemade(t *testing.T) {
	db := testDB(t)
	if _, err := routes.Bootstrap(t.Context(), db, "o@example.com", "a long enough password"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM users"); err != nil {
		t.Fatal(err)
	}
	made, err := routes.Bootstrap(t.Context(), db, "new@example.com", "another long password")
	if !made || err != nil {
		t.Fatalf("%v %v", made, err)
	}
	var role string
	var users, policies, segments, given int
	db.QueryRow("SELECT role FROM users WHERE email='new@example.com'").Scan(&role)
	db.QueryRow("SELECT (SELECT COUNT(*) FROM users),(SELECT COUNT(*) FROM policies),(SELECT COUNT(*) FROM segments),(SELECT COUNT(*) FROM segment_memberships)").Scan(&users, &policies, &segments, &given)
	if role != "owner" || users != 1 || policies != 1 || segments != 1 || given != 1 {
		t.Fatalf("%q, %d users %d policies %d segments %d given", role, users, policies, segments, given)
	}
	if !common.PasswordMatches(storedPassword(t, db, "new@example.com"), "another long password") {
		t.Fatal("OWNER_PASSWORD does not sign in")
	}
}

func TestJoinCodesAndKeys(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	// A temporary code is its issuer's alone; a permanent one is a Power
	// User's to issue.
	w.want(403, "Insufficient permissions.", m, "POST", w.path("/join-codes"), map[string]any{"kind": "permanent", "segment_id": w.segment(), "policy_id": w.policy()})
	temp := w.want(201, "", m, "POST", w.path("/join-codes"), map[string]any{"label": "desk", "segment_id": w.segment(), "policy_id": w.policy()})
	// A number: six digits for a temporary code, nine for a permanent one,
	// never a leading zero.
	text := func(v any) string { return strconv.FormatFloat(v.(float64), 'f', -1, 64) }
	if c, ok := temp["code"].(float64); !ok || c < 100000 || c > 999999 || temp["kind"] != "temporary" {
		t.Fatalf("code %v", temp)
	}
	perm := w.want(201, "", o, "POST", w.path("/join-codes"), map[string]any{"kind": "permanent", "segment_id": w.segment(), "policy_id": w.policy()})
	if c, ok := perm["code"].(float64); !ok || c < 100000000 || c > 999999999 {
		t.Fatalf("code %v", perm)
	}
	count := func(user string) int {
		_, out := w.as(user, "GET", w.path("/join-codes"), nil)
		return len(out["codes"].([]any))
	}
	if count(o) != 1 || count(m) != 2 {
		t.Fatalf("codes: owner sees %d, member %d", count(o), count(m))
	}
	// With or without its dashes.
	dashed := text(perm["code"])
	dashed = dashed[:3] + "-" + dashed[3:6] + "-" + dashed[6:]
	w.want(404, "Join code not found.", o, "DELETE", w.path("/join-codes/"+text(temp["code"])), nil)
	w.want(403, "Insufficient permissions.", m, "DELETE", w.path("/join-codes/"+text(perm["code"])), nil)
	w.want(204, "", o, "DELETE", w.path("/join-codes/"+dashed), nil)

	// An API key is a Session of its own kind: it acts as the member who made
	// it, and is refused once revoked.
	key := w.want(201, "", o, "POST", w.path("/sessions"), map[string]any{"kind": "api_key", "name": "ticket system"})
	w.want(400, "kind must be api_key.", o, "POST", w.path("/sessions"), map[string]any{"kind": "agent", "name": "x"})
	w.want(400, "name is required.", o, "POST", w.path("/sessions"), map[string]any{"kind": "api_key"})
	call := func() int {
		r := httptest.NewRequest("GET", w.path("/members"), nil)
		r.Header.Set("Authorization", "Bearer "+key["key"].(string))
		rec := httptest.NewRecorder()
		w.h.ServeHTTP(rec, r)
		return rec.Code
	}
	if call() != 200 {
		t.Fatal("the key does not reach the API")
	}
	// Listed with the Connections, by kind and name; each member revokes
	// their own, and an admin anybody's but the owner's.
	mine := w.want(201, "", m, "POST", w.path("/sessions"), map[string]any{"kind": "api_key", "name": "laptop"})
	got := w.want(200, "", m, "GET", w.path("/sessions?kind=api_key"), nil)
	if list, _ := got["sessions"].([]any); len(list) != 1 || list[0].(map[string]any)["name"] != "laptop" || list[0].(map[string]any)["id"] != mine["id"] {
		t.Fatalf("a member reads %v", got)
	}
	w.want(403, "Insufficient permissions.", m, "DELETE", w.path("/sessions/"+key["id"].(string)), nil)
	w.want(204, "", m, "DELETE", w.path("/sessions/"+mine["id"].(string)), nil)
	w.want(204, "", o, "DELETE", w.path("/sessions/"+key["id"].(string)), nil)
	if call() != 401 {
		t.Fatal("a revoked key still reaches the API")
	}
	w.want(404, "Endpoint not found.", o, "GET", w.path("/api-keys"), nil)

	// Whether a code is live is anybody's to ask.
	live := w.want(201, "", o, "POST", w.path("/join-codes"), map[string]any{"kind": "permanent", "segment_id": w.segment(), "policy_id": w.policy()})
	plain := text(live["code"])
	for _, asked := range []string{plain, plain[:3] + "-" + plain[3:6] + "-" + plain[6:]} {
		if got := w.want(200, "", "", "GET", "/api/daemon/join-codes?code="+asked, nil); got["live"] != true {
			t.Fatalf("a live code %s reads %v", asked, got)
		}
	}
	for _, asked := range []string{"000-000", "012345", "12345"} {
		if got := w.want(200, "", "", "GET", "/api/daemon/join-codes?code="+asked, nil); got["live"] != false {
			t.Fatalf("no code %s reads %v", asked, got)
		}
	}

	// The trail is an admin's whole; below, one Device's, which this member
	// reaches none of.
	_, trail := w.as(o, "GET", w.path("/audit"), nil)
	if len(trail["audit"].([]any)) == 0 {
		t.Fatal("the writes above left no trail")
	}
	w.want(403, "Insufficient permissions.", m, "GET", w.path("/audit"), nil)
	w.want(404, "Device not found.", m, "GET", w.path("/audit?device_id=mch_none"), nil)
}

// An installed Device offline past delete_inactive_days is deleted when the
// Devices are next listed, its activity kept. One online, a session and one
// offline for less are left.
func TestDeviceDeleteInactive(t *testing.T) {
	w := newWorld(t)
	o := w.owner
	path := func(key string) string { return w.path("/settings/" + key) }
	w.want(400, "delete_inactive_days must be between 0 and 3650.", o, "PATCH", path("delete_inactive_days"), map[string]any{"value": -1})
	w.want(204, "", o, "PATCH", path("delete_inactive_days"), map[string]any{"value": 7})
	if days, _ := w.setting(o, "delete_inactive_days"); days != float64(7) {
		t.Fatalf("delete_inactive_days reads %v", days)
	}
	day := int64(86400)
	now := time.Now().Unix()
	var seg string
	w.db.QueryRow("SELECT id FROM segments LIMIT 1").Scan(&seg)
	for _, d := range []struct {
		id              string
		installed       int
		online, offline int64
	}{
		{"gone", 1, now - 20*day, now - 10*day},
		{"on", 1, now - 1*day, now - 20*day},
		{"recent", 1, now - 20*day, now - 2*day},
		{"session", 0, now - 20*day, now - 10*day},
		{"mixed", 1, now - 20*day, now - 10*day},
	} {
		w.exec("INSERT INTO devices (id,name,segment_id,created_at) VALUES (?,?,?,?)",
			"mch_"+d.id, d.id, seg, now-40*day)
		w.exec(`INSERT INTO device_connections (id,device_id,name,protocol,hostname,arch,public_key,installed,os,created_at,online_since,offline_since)
			VALUES (?,?,'Daemon','daemon','h','x',?,?,'linux',?,?,?)`, "con_"+d.id, "mch_"+d.id, "k"+d.id, d.installed, now-40*day, d.online, d.offline)
	}
	// Its daemon long offline, but its SSH online: a Device is as its
	// connections are, so it stays.
	w.exec(`INSERT INTO device_connections (id,device_id,name,protocol,address,port,jump_server_id,created_at,online_since)
		VALUES ('con_mixed_ssh','mch_mixed','SSH','ssh','10.0.0.9',22,'mch_on',?,?)`, now-40*day, now-1*day)
	w.exec("INSERT INTO audit (ts,method,path,status,device_id) VALUES (?,'GET','/x',200,'mch_gone')", now)
	w.want(200, "", o, "GET", w.path("/devices"), nil)
	for id, want := range map[string]int{"mch_gone": 0, "mch_on": 1, "mch_recent": 1, "mch_session": 1, "mch_mixed": 1} {
		var n int
		w.db.QueryRow("SELECT COUNT(*) FROM devices WHERE id=?", id).Scan(&n)
		if n != want {
			t.Errorf("%s: %d rows, want %d", id, n, want)
		}
	}
	var kept int
	w.db.QueryRow("SELECT COUNT(*) FROM audit WHERE device_id='mch_gone'").Scan(&kept)
	if kept != 1 {
		t.Errorf("its activity: %d rows", kept)
	}
	w.want(204, "", o, "PATCH", path("delete_inactive_days"), map[string]any{"value": 0})
	if days, _ := w.setting(o, "delete_inactive_days"); days != float64(0) {
		t.Fatalf("delete_inactive_days reads %v", days)
	}
}
