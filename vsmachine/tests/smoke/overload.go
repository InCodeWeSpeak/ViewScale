package main

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// What a hostile or careless client sends: fields a route should ignore,
// broken ids, bodies of the wrong shape, size and depth, the wrong verb and
// type, and limits past any list; and how long each list takes to read.
func overloadSuite(s *session) {
	const suite = "overload"

	// Fields a route should never take from a caller, sent beside real ones on
	// records made for the check, and read back unchanged.
	check(suite, "mass assignment: role, owner_id, archived, run_as are not taken", func() error {
		extra := map[string]any{"role": "owner", "owner_id": "usr_smokeother",
			"archived": true, "run_as": "system", "id": "smk_chosen", "created_at": 1, "hash": "smoke", "issuer_id": "usr_smokeother",
			"retention_limit": 99999, "user_id": "usr_smokeother", "kind": "person"}
		with := func(fields map[string]any, skip ...string) map[string]any {
			out := map[string]any{}
			for k, v := range extra {
				if !slices.Contains(skip, k) {
					out[k] = v
				}
			}
			for k, v := range fields {
				out[k] = v
			}
			return out
		}
		name := "smoke-mass-" + s.seed.tag
		var problems []string
		bad := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }
		// The same checks for every record made here.
		mine := func(what string, row map[string]any) {
			if row["id"] == "smk_chosen" || row["created_at"] == float64(1) {
				bad("%s took a caller's id or time: %v %v", what, row["id"], row["created_at"])
			}
			for _, k := range []string{"role", "archived", "run_as", "issuer"} {
				if _, held := row[k]; held && k != "issuer" {
					bad("%s answers %s", what, k)
				}
			}
		}
		policy, err := s.want(201, "POST", "/api/policies", with(map[string]any{"name": name}, "kind", "user_id", "owner_id"))
		if err != nil {
			return err
		}
		pol := fmt.Sprint(policy["id"])
		defer s.call("DELETE", "/api/policies/"+pol, nil)
		mine("a Policy", policy)
		if policy["hash"] == "smoke" {
			bad("a Policy took its hash from the caller")
		}
		group, err := s.want(201, "POST", "/api/groups", with(map[string]any{"name": name}))
		if err != nil {
			return err
		}
		defer s.call("DELETE", "/api/groups/"+fmt.Sprint(group["id"]), nil)
		mine("a Group", group)
		segment, err := s.want(201, "POST", "/api/segments", with(map[string]any{"name": name}))
		if err != nil {
			return err
		}
		defer s.call("DELETE", "/api/segments/"+fmt.Sprint(segment["id"]), nil)
		mine("a Segment", segment)
		// A code is its issuer's, whatever else is sent, and names nobody as
		// its Devices' owner: an owner_id sent is not taken.
		code, err := s.want(201, "POST", "/api/join-codes", with(map[string]any{"label": name, "segment_id": segment["id"], "policy_id": pol}, "kind"))
		if err != nil {
			return err
		}
		defer s.call("DELETE", "/api/join-codes/"+joinCodeOf(code["code"]), nil)
		listed, err := s.want(200, "GET", "/api/join-codes?code="+joinCodeOf(code["code"]), nil)
		if err != nil {
			return err
		}
		if rows, _ := listed["codes"].([]any); len(rows) != 1 {
			bad("the code is not listed to its issuer")
		} else if r := rows[0].(map[string]any); r["issuer_id"] != s.userID || r["owner_id"] != nil || r["policy_id"] != pol || toFloat(r["expires_at"]) > float64(time.Now().Unix()+960) {
			bad("the code reads issuer %v, owner %v, Policy %v, expiring %v", r["issuer_id"], r["owner_id"], r["policy_id"], r["expires_at"])
		}
		// A key acts as whoever made it.
		key, err := s.want(201, "POST", "/api/sessions", with(map[string]any{"kind": "api_key", "name": name}))
		if err != nil {
			return err
		}
		defer s.call("DELETE", "/api/sessions/"+fmt.Sprint(key["id"]), nil)
		keys, err := s.want(200, "GET", "/api/sessions?kind=api_key&limit=200", nil)
		if err != nil {
			return err
		}
		for _, raw := range keys["sessions"].([]any) {
			if k := raw.(map[string]any); k["id"] == key["id"] && k["user_id"] != s.userID {
				bad("a key made by the owner acts as %v", k["user_id"])
			}
		}
		// What is fixed is not a setting.
		before, err := settingsRow(s)
		if err != nil {
			return err
		}
		for _, key := range []string{"retention_limit", "owner_id", "person_instruction"} {
			if _, err := s.want(404, "PATCH", "/api/settings/"+key, map[string]any{"value": 1}); err != nil {
				return err
			}
		}
		if _, err := s.want(400, "PATCH", "/api/settings/personal_devices", map[string]any{"value": before["personal_devices"], "owner_id": "smoke"}); err != nil {
			return err
		}
		after, err := settingsRow(s)
		if err != nil {
			return err
		}
		for k := range before {
			if fmt.Sprint(before[k]) != fmt.Sprint(after[k]) {
				bad("the settings' %s moved from %v to %v", k, before[k], after[k])
			}
		}
		// A Device: its name written back as it is, beside everything a Device
		// reports for itself.
		if lab := s.labDevice(); lab != nil {
			was, err := deviceRow(s, lab.ID)
			if err != nil {
				return err
			}
			if _, err := s.want(204, "PATCH", "/api/devices/"+lab.ID, with(map[string]any{
				"name": was["name"], "installed": 0, "vsmachine_version": "0.0.0", "public_key": "smoke", "hostname": "smoke",
			}, "archived", "owner_id")); err != nil {
				return err
			}
			now, err := deviceRow(s, lab.ID)
			if err != nil {
				return err
			}
			for _, k := range []string{"run_as", "installed", "vsmachine_version", "public_key", "hostname", "archived_at", "owner_id"} {
				if fmt.Sprint(was[k]) != fmt.Sprint(now[k]) {
					bad("%s's %s moved from %v to %v", lab.Name, k, was[k], now[k])
				}
			}
		}
		if len(problems) > 0 {
			return errors.New(strings.Join(problems, "; "))
		}
		return nil
	})

	// Every route, sent what no client should send. A refusal is a 4xx in the
	// app server's shape, {"error": "..."}; nothing is ever a 5xx or a trace.
	check(suite, "hostile input on every route: 4xx with an error, never a 5xx or a trace", func() error {
		list, err := routes()
		if err != nil {
			return err
		}
		deepArray := strings.Repeat("[", 10000) + strings.Repeat("]", 10000)
		deepObject := `{"name":` + strings.Repeat(`{"a":`, 9000) + "1" + strings.Repeat("}", 9000) + "}"
		oversized := `{"name":"` + strings.Repeat("x", 64<<10) + `"}`
		type ask struct {
			method, path, kind string
			body               any
			headers            []string
			// Whether the answer has to be a 4xx: a body no route takes. Otherwise
			// a no-op 2xx is allowed, and only a 5xx or a trace fails.
			refuse bool
		}
		var asks []ask
		for _, r := range list {
			path := fill(r.path, nil)
			write := r.method != "GET" && r.method != "HEAD"
			limited := rateLimited(r.path)
			// A body read into memory is capped before anything else, on every
			// route.
			if write && !strings.HasSuffix(r.path, "/mcp") {
				asks = append(asks, ask{r.method, path, "oversized", oversized, nil, true})
			}
			if limited {
				continue
			}
			// Signing yourself out reads no body at all: it is never sent one.
			if signsOut(r) {
				continue
			}
			// A body of the wrong shape, on every route that reads one: a DELETE
			// reads none, but for the one that asks for a name typed back.
			readsBody := r.method == "POST" || r.method == "PATCH" || (r.method == "DELETE" && strings.HasSuffix(r.path, "/devices/{{deviceId}}"))
			if readsBody && !strings.HasSuffix(r.path, "/mcp") && !strings.HasPrefix(r.path, "/mcp/") && !strings.HasPrefix(r.path, "/oauth/") {
				asks = append(asks,
					ask{r.method, path, "an array 10000 deep", deepArray, nil, true},
					ask{r.method, path, "a list", "[]", nil, true},
					ask{r.method, path, "a string", `"smoke"`, nil, true},
					ask{r.method, path, "a number", "12", nil, true},
					ask{r.method, path, "not JSON", "{smoke", nil, true},
					ask{r.method, path, "a form", "name=smoke&role=owner", []string{"Content-Type", "application/x-www-form-urlencoded"}, true},
				)
				if !makes(r) {
					asks = append(asks,
						ask{r.method, path, "an object 9000 deep", deepObject, nil, false},
						ask{r.method, path, "an empty object", "{}", nil, false},
						ask{r.method, path, "no body", nil, nil, false},
						ask{r.method, path, "wrong types", `{"name":12,"email":[],"role":{},"label":false,"policy_id":7,"segment_id":[],"cron":1,"code":null}`, nil, false},
					)
				}
			}
			// Ids that are no ids: broken, ten kilobytes, or another kind's.
			if variable.MatchString(r.path) && !r.upgrade() {
				for kind, id := range map[string]string{
					"a broken id": "..%2F..%2Fsmoke%3B%22%3Cx%3E", "a 10 KB id": strings.Repeat("a", 10<<10), "another kind's id": "grp_smokenone00",
				} {
					var body any
					if write {
						body = "{}"
					}
					p := variable.ReplaceAllString(r.path, id)
					if !makes(r) || r.method == "GET" {
						asks = append(asks, ask{r.method, p, kind, body, nil, true})
					}
				}
			}
			// A verb the route does not take.
			if !strings.HasSuffix(r.path, "/mcp") && !strings.HasPrefix(r.path, "/mcp/") && !strings.HasPrefix(r.path, "/oauth/") {
				asks = append(asks, ask{"PUT", path, "PUT", "{}", nil, true})
			}
		}
		// The agent endpoint, with a token: the body read only after it, and
		// 8 MiB at most.
		agent := s.as("owner-agent")
		var mu sync.Mutex
		var wrong []string
		mcpAsks := []struct {
			kind   string
			body   string
			status int
		}{
			{"a list", "[]", 400}, {"an array 10000 deep", deepArray, 400}, {"not JSON", "{smoke", 400},
			{"over 8 MiB", `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("x", 8<<20) + `"}}`, 413},
		}
		together(func() {
			parallel(32, len(asks), func(i int) {
				a := asks[i]
				got, err := s.do(a.method, a.path, a.body, a.headers...)
				if why := judged(got, err, a.refuse); why != "" {
					mu.Lock()
					wrong = append(wrong, fmt.Sprintf("%s %.80s with %s: %s", a.method, a.path, a.kind, why))
					mu.Unlock()
				}
			})
		}, func() {
			for _, m := range mcpAsks {
				got, err := agent.do("POST", mcpPath(), m.body)
				if why := judged(got, err, true); why != "" || got.status != m.status {
					mu.Lock()
					wrong = append(wrong, fmt.Sprintf("POST %s with %s: %d %s", mcpPath(), m.kind, got.status, why))
					mu.Unlock()
				}
			}
		})
		if len(wrong) > 0 {
			sort.Strings(wrong)
			return fmt.Errorf("%d of %d: %s", len(wrong), len(asks)+len(mcpAsks), strings.Join(first(wrong, 6), "; "))
		}
		return nil
	})

	// A page asked for far past any list is still an answer, at the most a page
	// holds.
	check(suite, "a huge limit and page are clamped, and a key sent twice is no fault", func() error {
		for _, l := range listRoutes {
			got, err := s.want(200, "GET", "/api/"+withQuery(l, "limit=1000000000&page=1000000000000"), nil)
			if err != nil {
				return err
			}
			if fmt.Sprint(got["size"]) != "200" {
				return fmt.Errorf("%s answered size %v", l, got["size"])
			}
			twice, err := s.do("GET", "/api/"+withQuery(l, "limit=1&limit=2&page=0&page=1&sort=created_at&sort=id&q=a&q=b&resolve=true&resolve=yes"), nil)
			if why := judged(twice, err, false); why != "" {
				return fmt.Errorf("%s with every key twice: %s", l, why)
			}
		}
		got, err := s.want(200, "GET", "/api/sessions?user_id=me&limit=99999999", nil)
		if err != nil {
			return err
		}
		if fmt.Sprint(got["size"]) != "200" {
			return fmt.Errorf("/api/sessions?user_id=me answered size %v", got["size"])
		}
		return nil
	})

	// Every list a page reads, read three times, and the slowest of the three
	// held to a budget well over today's: a list that takes more than this has
	// started scanning something it should not.
	check(suite, fmt.Sprintf("every list answers within %s", listBudget), func() error {
		var mu sync.Mutex
		var slow []string
		took := map[string]time.Duration{}
		paths := append([]string{}, listRoutes...)
		together(func() {
			parallel(6, len(paths), func(i int) {
				var worst time.Duration
				for try := 0; try < 3; try++ {
					at := time.Now()
					if _, err := s.want(200, "GET", "/api/"+withQuery(paths[i], "limit=50"), nil); err != nil {
						mu.Lock()
						slow = append(slow, err.Error())
						mu.Unlock()
						return
					}
					worst = max(worst, time.Since(at))
				}
				mu.Lock()
				took[paths[i]] = worst
				if worst > listBudget {
					slow = append(slow, fmt.Sprintf("%s %s", paths[i], worst.Round(time.Millisecond)))
				}
				mu.Unlock()
			})
		})
		if len(slow) > 0 {
			return fmt.Errorf("over budget: %s", strings.Join(slow, ", "))
		}
		// The slowest three, so a list creeping towards its budget shows.
		sort.Slice(paths, func(i, j int) bool { return took[paths[i]] > took[paths[j]] })
		var worst []string
		for _, p := range paths[:3] {
			worst = append(worst, fmt.Sprintf("%s %dms", p, took[p].Milliseconds()))
		}
		return note("slowest " + strings.Join(worst, ", "))
	})
}

// The budget for one read of a list, and the lists a page reads.
const listBudget = 1500 * time.Millisecond

var listRoutes = []string{"devices", "groups", "segments", "policies", "members", "sessions",
	"join-codes", "audit", "members?resolve=true"}

// withQuery is a list route with more of a query, whether or not it has one
// already.
func withQuery(route, query string) string {
	if strings.Contains(route, "?") {
		return route + "&" + query
	}
	return route + "?" + query
}

// judged is why an answer to a hostile request is wrong, or nothing.
func judged(got answer, err error, refuse bool) string {
	if err != nil {
		return err.Error()
	}
	for _, trace := range [][]byte{[]byte("goroutine "), []byte("panic: "), []byte(".go:")} {
		if bytes.Contains(got.raw, trace) {
			return fmt.Sprintf("%d with a trace: %.120s", got.status, got.raw)
		}
	}
	switch {
	case got.status >= 500:
		return fmt.Sprintf("%d %.120s", got.status, got.raw)
	case got.status >= 400 && got.said() == "":
		return fmt.Sprintf("%d with no error: %.120s", got.status, got.raw)
	case refuse && got.status < 400:
		return fmt.Sprintf("%d, taken", got.status)
	}
	return ""
}

// rateLimited is a route counted against a limit per address, which a sweep
// would use up for everybody at this address.
func rateLimited(path string) bool {
	for _, p := range []string{"/api/sessions", "/mcp/oauth/register", "/daemon", "/api/join-codes/{{code}}"} {
		if path == p {
			return true
		}
	}
	return false
}

// makes is a route whose plain {} body is a record made or a sign-in started,
// which a sweep must not leave behind: a join code, a TOTP secret or the
// person's own taken away, the person's own Sessions signed out.
func makes(r route) bool {
	switch {
	case r.method == "POST" && strings.HasSuffix(r.path, "/join-codes"):
		return true
	case r.path == "/api/members/me/totp":
		return true
	case signsOut(r):
		return true
	}
	return false
}

// signsOut is a route that signs the caller out: this browser, or everywhere.
func signsOut(r route) bool {
	return r.method == "DELETE" && (r.path == "/api/sessions/current" || r.path == "/api/members/me/sessions")
}

// ownRow is the caller's own member row out of /api/members?user_id=me.
func ownRow(got map[string]any) map[string]any {
	rows, _ := got["members"].([]any)
	if len(rows) != 1 {
		return map[string]any{}
	}
	row, _ := rows[0].(map[string]any)
	return row
}

// settingsRow is the settings as /api/settings answers the owner, each key
// to its value, beside what the list answers alongside them.
func settingsRow(s *session) (map[string]any, error) {
	got, err := s.want(200, "GET", "/api/settings", nil)
	if err != nil {
		return nil, err
	}
	return flatSettings(got), nil
}

// flatSettings is a settings list as each key to its value, beside the rest
// the list answers.
func flatSettings(got map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range got {
		if k != "settings" {
			out[k] = v
		}
	}
	list, _ := got["settings"].([]any)
	for _, x := range list {
		if row, ok := x.(map[string]any); ok {
			out[fmt.Sprint(row["key"])] = row["value"]
		}
	}
	return out
}

// personalLimit is personal_devices' limit, out of settingsRow.
func personalLimit(row map[string]any) int {
	v, _ := row["personal_devices"].(map[string]any)
	return int(toFloat(v["limit"]))
}

// aSegment is the oldest Segment the owner reads: a join code has to name one,
// and the first one made at first start is always there.
func aSegment(s *session) (string, error) {
	got, err := s.want(200, "GET", "/api/segments?sort=created_at&limit=1", nil)
	if err != nil {
		return "", err
	}
	id := firstID(got["segments"])
	if id == "" {
		return "", errors.New("no Segment to name")
	}
	return id, nil
}

// aPolicy is a Policy for a code to name, as every code names one.
func aPolicy(s *session) (string, error) {
	got, err := s.want(200, "GET", "/api/policies?limit=1", nil)
	if err != nil {
		return "", err
	}
	id := firstID(got["policies"])
	if id == "" {
		return "", errors.New("no Policy to name")
	}
	return id, nil
}

// deviceRow is one Device as the owner reads it.
func deviceRow(s *session, id string) (map[string]any, error) {
	got, err := s.want(200, "GET", "/api/devices?id="+id, nil)
	if err != nil {
		return nil, err
	}
	rows, _ := got["devices"].([]any)
	if len(rows) != 1 {
		return nil, fmt.Errorf("%s is not listed", id)
	}
	return rows[0].(map[string]any), nil
}
