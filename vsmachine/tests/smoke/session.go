package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// session is the run's signed-in state: the owner's browser Session, and every
// other credential the run made for itself, for the length of the run.
type session struct {
	caller
	id, userID string
	// The roles subject, and the credentials made for both people.
	subjectID, subjectRole string
	seed                   *seeds
	// Sessions made on the way -- an OAuth sign-in's agent Session -- ended
	// with the rest.
	mu    sync.Mutex
	extra []string
	done  bool
	// How many channels this Session opened, each of which is one row in the
	// trail.
	channels int
	// Whether the devices table holds an online column, read at sign-in.
	onlineColumn bool
}

// sql runs statements through the app server's sql command and answers the rows of
// the last one.
func sql(statement string) ([]map[string]any, error) {
	all, err := sqlAll(statement)
	if err != nil {
		return nil, err
	}
	return all[len(all)-1], nil
}

// sqlAll runs statements, separated by semicolons, in one call and answers
// each one's rows.
func sqlAll(statement string) ([][]map[string]any, error) {
	var stderr bytes.Buffer
	cmd := exec.Command(*appServerBin, "sql", "-db", *sqlite, "-command", statement)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s sql: %v: %.300s", *appServerBin, err, bytes.TrimSpace(append(stderr.Bytes(), out...)))
	}
	var rows [][]map[string]any
	if err := json.Unmarshal(out, &rows); err != nil || len(rows) == 0 {
		return nil, fmt.Errorf("%s sql said: %.200s", *appServerBin, out)
	}
	return rows, nil
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func random() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// lower is n random lower-case letters and digits, for ids and names.
func lower(n int) string {
	const set = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	rand.Read(b)
	for i := range b {
		b[i] = set[int(b[i])%len(set)]
	}
	return string(b)
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// ---- callers ----

// caller is one credential at the app server: a person's cookie, or a bearer token
// (an API key or an agent's), sent from the app server's own origin.
type caller struct {
	who    string
	cookie string
	bearer string
	// The chat window an agent's calls come from: each has its own MCP
	// session. Empty is the first.
	window string
}

// answer is a response, read whole.
type answer struct {
	status int
	body   map[string]any
	raw    []byte
	header http.Header
}

func (a answer) said() string { s, _ := a.body["error"].(string); return s }

// do is one request as this caller. body is JSON when it is not nil and not
// already bytes.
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
	req, err := http.NewRequest(method, *appServer+path, reader)
	if err != nil {
		return answer{}, err
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	req.Header.Set("Origin", *appServer)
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
	res, err := web.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	json.Unmarshal(raw, &out)
	a := answer{status: res.StatusCode, body: out, raw: raw, header: res.Header}
	// Every 403 is kept, for the check that each is said in a sentence a 403
	// is said in.
	if a.status == http.StatusForbidden {
		refusals.Lock()
		refusals.seen = append(refusals.seen, struct{ method, path, words string }{method, path, a.said()})
		refusals.Unlock()
	}
	return a, nil
}

// call is a request answering the decoded body and the status.
func (c caller) call(method, path string, body any) (map[string]any, int, error) {
	a, err := c.do(method, path, body)
	return a.body, a.status, err
}

// want is a call that must answer with one status.
func (c caller) want(status int, method, path string, body any) (map[string]any, error) {
	a, err := c.do(method, path, body)
	if err != nil {
		return nil, err
	}
	if a.status != status {
		return a.body, fmt.Errorf("%s %s as %s answered %d, wanted %d: %v", method, path, c.who, a.status, status, a.body["error"])
	}
	return a.body, nil
}

// refused is a call that must be refused with this status and these words.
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

// ---- signing in ----

// seeds is every credential the run writes into the database at the start, each a token
// it alone holds, and the stand-in Device the roles suite works on.
type seeds struct {
	tag   string
	token map[string]string // name: the token
	id    map[string]string // name: the Session's id
	// The stand-in Device the roles suite makes: a row with no computer behind
	// it, which a check may rename, move, archive and delete.
	device, client string
}

// The Sessions made at the start, by name: whose, which kind, and what is
// different about it. Every one is ses_smoke…, so the end of the run finds them
// all, and so does the end of a run that never got there.
var made = []struct {
	name, whose, kind string
	scopes            string
	client            bool
	// Already ended or lapsed, for the checks that need a dead credential.
	revoked, lapsed bool
}{
	{"owner", "owner", "person", "", false, false, false},
	{"owner-spare", "owner", "person", "", false, false, false},
	{"owner-pass", "owner", "person", "", false, false, false},
	{"owner-ended", "owner", "person", "", false, true, false},
	{"owner-lapsed", "owner", "person", "", false, false, true},
	// Ended by the pushes suite while their channels are open.
	{"owner-watch", "owner", "person", "", false, false, false},
	{"owner-agent-held", "owner", "agent", "devices:read devices:run settings:manage", true, false, false},
	{"owner-agent", "owner", "agent", "devices:read devices:run settings:manage", true, false, false},
	{"owner-agent-trail", "owner", "agent", "devices:read devices:run settings:manage", true, false, false},
	{"owner-agent-fresh", "owner", "agent", "devices:read devices:run settings:manage", true, false, false},
	{"owner-agent-gate", "owner", "agent", "devices:read devices:run settings:manage", true, false, false},
	{"owner-agent-nomanage", "owner", "agent", "devices:read devices:run", true, false, false},
	{"owner-agent-norun", "owner", "agent", "devices:read settings:manage", true, false, false},
	{"owner-agent-noread", "owner", "agent", "devices:run settings:manage", true, false, false},
	{"owner-key", "owner", "agent", "devices:read devices:run settings:manage", false, false, false},
	{"owner-key-ended", "owner", "agent", "devices:read devices:run settings:manage", false, true, false},
	{"owner-key-lapsed", "owner", "agent", "devices:read devices:run settings:manage", false, false, true},
	{"subject-key", "subject", "agent", "devices:read devices:run settings:manage", false, false, false},
	{"subject-agent", "subject", "agent", "devices:read devices:run settings:manage", true, false, false},
	{"subject-spare-1", "subject", "agent", "devices:read devices:run settings:manage", false, false, false},
	{"subject-spare-2", "subject", "agent", "devices:read devices:run settings:manage", false, false, false},
	{"subject-spare-3", "subject", "agent", "devices:read devices:run settings:manage", false, false, false},
	{"subject-spare-4", "subject", "agent", "devices:read devices:run settings:manage", false, false, false},
	{"subject-spare-5", "subject", "agent", "devices:read devices:run settings:manage", false, false, false},
	{"subject-spare-6", "subject", "agent", "devices:read devices:run settings:manage", false, false, false},
}

func signIn() (*session, error) {
	now := time.Now().Unix()
	sd := &seeds{tag: fmt.Sprint(now) + lower(4), token: map[string]string{}, id: map[string]string{}}
	sd.client = "cli_smoke" + sd.tag
	sd.device = "mch_smk" + lower(9)
	var stmts []string
	// What a run that never reached its end left behind, an hour on.
	stmts = append(stmts,
		fmt.Sprintf(`DELETE FROM audit WHERE device_id IN (SELECT id FROM devices WHERE id LIKE 'mch_smk%%' AND created_at<%d)`, now-3600),
		fmt.Sprintf(`DELETE FROM devices WHERE id LIKE 'mch_smk%%' AND created_at<%d`, now-3600),
		fmt.Sprintf(`DELETE FROM oauth_clients WHERE id LIKE 'cli_smoke%%' AND created_at<%d`, now-3600),
		fmt.Sprintf(`INSERT INTO oauth_clients (id,name,redirect_uris,created_at) VALUES (%s,'smoke','["http://127.0.0.1:53999/callback"]',%d)`, quote(sd.client), now))
	// Each Session is written for a person who is a member, and only if they
	// are, in the first way in the settings take.
	for _, m := range made {
		sd.id[m.name] = "ses_smoke" + strings.ReplaceAll(m.name, "-", "") + sd.tag
		sd.token[m.name] = random()
		if m.kind == "agent" && !m.client {
			sd.token[m.name] = "vsk_" + sd.token[m.name]
		}
		who := *email
		if m.whose == "subject" {
			who = *subject
		}
		expires, tokenExpires, revoked := now+3600, "NULL", "NULL"
		if m.kind == "agent" {
			tokenExpires = fmt.Sprint(now + 3600)
		}
		if m.lapsed {
			if m.kind == "agent" {
				tokenExpires = fmt.Sprint(now - 60)
			} else {
				expires = now - 60
			}
		}
		if m.revoked {
			revoked = fmt.Sprint(now)
		}
		client, scopes := "NULL", "NULL"
		if m.client {
			client = quote(sd.client)
		}
		// An agent's kind with no app is an API key, a Session of its own kind.
		kind, name := m.kind, "NULL"
		if m.kind == "agent" && !m.client {
			kind, name = "api_key", quote("smoke "+m.name)
		}
		if m.scopes != "" {
			scopes = quote(m.scopes)
		}
		stmts = append(stmts, fmt.Sprintf(
			`INSERT INTO sessions (id,user_id,kind,name,via,token_hash,user_agent,created_at,last_used_at,expires_at,revoked_at,client_id,scopes,token_expires_at)
			 SELECT %s,users.id,%s,%s,COALESCE((SELECT json_extract(settings.value,'$.method') FROM settings WHERE settings.key='sign_in'),'password'),%s,'smoke',%d,%d,%d,%s,%s,%s,%s
			   FROM users
			  WHERE users.email=%s AND users.disabled_at IS NULL`,
			quote(sd.id[m.name]), quote(kind), name, quote(hash(sd.token[m.name])), now, now, expires, revoked, client, scopes, tokenExpires,
			quote(who)))
	}
	// Read back: who is who, and the shape of the devices table.
	stmts = append(stmts,
		fmt.Sprintf(`SELECT users.email,users.id,users.role,users.disabled_at FROM users
		  WHERE users.email IN (%s,%s)`, quote(*email), quote(*subject)),
		`SELECT name FROM pragma_table_info('devices')`)

	all, err := sqlAll(strings.Join(stmts, ";\n"))
	if err != nil {
		return nil, err
	}
	s := &session{seed: sd}
	for _, r := range all[len(all)-2] {
		switch fmt.Sprint(r["email"]) {
		case *email:
			if r["disabled_at"] != nil {
				return nil, fmt.Errorf("%s is disabled", *email)
			}
			s.userID = fmt.Sprint(r["id"])
		case *subject:
			if r["disabled_at"] == nil {
				s.subjectID, s.subjectRole = fmt.Sprint(r["id"]), fmt.Sprint(r["role"])
			}
		}
	}
	for _, r := range all[len(all)-1] {
		if strings.Contains(strings.ToLower(fmt.Sprint(r["name"])), "online") && fmt.Sprint(r["name"]) != "online_since" {
			s.onlineColumn = true
		}
	}
	if s.userID == "" {
		s.signOut()
		return nil, fmt.Errorf("%s is not a member", *email)
	}
	s.id = sd.id["owner"]
	s.caller = caller{who: "owner", cookie: "vs_session=" + sd.token["owner"]}
	return s, nil
}

// as is a caller holding one of the seeded tokens: a person's as a cookie,
// anything else as a bearer token.
func (s *session) as(name string) caller {
	for _, m := range made {
		if m.name == name && m.kind == "person" {
			return caller{who: name, cookie: "vs_session=" + s.seed.token[name]}
		}
	}
	return caller{who: name, bearer: s.seed.token[name]}
}

// signOut ends every Session the run made and takes away what it seeded:
// people's Sessions and keys revoked, which the sweep deletes when they
// expire, and the agents' Sessions, their OAuth client and the stand-in
// Device deleted. Another run's Sessions are left alone, but for one that
// never reached its end, an hour on.
func (s *session) signOut() {
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return
	}
	s.done = true
	ids := append([]string{}, s.extra...)
	s.mu.Unlock()
	sd := s.seed
	if sd != nil {
		for _, id := range sd.id {
			ids = append(ids, id)
		}
	}
	for i := range ids {
		ids[i] = quote(ids[i])
	}
	// Revoked in the database, nothing reaches the Devices: the run's own
	// Session is revoked last, through its route, which checks everybody on
	// every Device again and closes whatever channels these still hold.
	stmts := []string{
		"UPDATE sessions SET revoked_at=strftime('%s','now') WHERE revoked_at IS NULL AND id<>" + quote(s.id) + " AND (id IN (" +
			strings.Join(ids, ",") + ") OR ((user_agent='smoke' OR id LIKE 'ses_smoke%') AND created_at<strftime('%s','now')-3600))",
	}
	if sd != nil {
		stmts = append(stmts,
			fmt.Sprintf("UPDATE mcp_sessions SET held_device_id=NULL,held_channel_id=NULL WHERE held_device_id=%s", quote(sd.device)),
			fmt.Sprintf("DELETE FROM sessions WHERE client_id=%s", quote(sd.client)),
			fmt.Sprintf("DELETE FROM oauth_clients WHERE id=%s", quote(sd.client)),
			fmt.Sprintf("DELETE FROM audit WHERE device_id=%s", quote(sd.device)),
			fmt.Sprintf("DELETE FROM devices WHERE id=%s", quote(sd.device)))
	}
	if _, err := sqlAll(strings.Join(stmts, ";\n")); err != nil {
		fmt.Println("FAIL cleanup   ending the run's Sessions --", err)
	}
	if _, err := s.want(204, "DELETE", "/api/sessions/"+s.id, nil); err != nil {
		if _, err := sql("UPDATE sessions SET revoked_at=strftime('%s','now') WHERE revoked_at IS NULL AND id=" + quote(s.id)); err != nil {
			fmt.Println("FAIL cleanup   ending the run's own Session --", err)
		}
	}
}

// remember is a Session made on the way, ended with the rest.
func (s *session) remember(id string) {
	s.mu.Lock()
	s.extra = append(s.extra, id)
	s.mu.Unlock()
}

// public is a call with no Session, from the site's own origin, that must
// answer 200.
func public(method, path string, body any) (map[string]any, error) {
	out, status, err := caller{who: "nobody"}.call(method, path, body)
	if err != nil {
		return nil, err
	}
	if status != 200 {
		return out, fmt.Errorf("%s %s answered %d: %v", method, path, status, out["error"])
	}
	return out, nil
}
