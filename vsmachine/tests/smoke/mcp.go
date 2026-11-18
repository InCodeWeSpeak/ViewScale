package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// The agent endpoint over HTTP, as the owner's agent: the tool list, that each
// read answers what its route answers, the scopes, argument checks, and what
// the trail keeps. Nothing here opens a channel to a Device.
func mcpSuite(s *session) {
	const suite = "mcp"
	agent := s.as("owner-agent")

	check(suite, "tools/list: every tool <resource>_<verb> with its hints, every list typed, nothing for sign-in or files", func() error {
		a, err := agent.rpc("tools/list", nil)
		if err != nil {
			return err
		}
		var listed struct {
			Result struct {
				Tools []struct {
					Name        string `json:"name"`
					InputSchema struct {
						Properties map[string]map[string]any `json:"properties"`
					} `json:"inputSchema"`
					Annotations struct {
						ReadOnly    *bool `json:"readOnlyHint"`
						Destructive *bool `json:"destructiveHint"`
					} `json:"annotations"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal(a.raw, &listed); err != nil {
			return fmt.Errorf("tools/list answered %d %.200s", a.status, a.raw)
		}
		// Every tool is <resource>_<verb> after its route, or connect.
		want := []string{"instructions_list", "connect", "terminal_type", "terminal_read",
			"screen_read", "screen_use", "screens_list", "screens_update", "clipboard_read", "clipboard_update",
			"chat_list", "chat_create", "people_list", "elevation_create", "elevation_delete",
			"devices_list", "devices_update", "devices_delete",
			"groups_list", "groups_create", "groups_update", "groups_delete",
			"segments_list", "segments_create", "segments_update", "segments_delete",
			"policies_list", "policies_create", "policies_update", "policies_delete",
			"members_list", "members_create", "members_update", "members_delete",
			"instructions_update", "settings_list", "settings_update", "sessions_list", "sessions_delete",
			"join_codes_list", "join_codes_create", "join_codes_delete", "audit_list"}
		var got []string
		readOnly, destructive := map[string]bool{}, map[string]bool{}
		for _, t := range listed.Result.Tools {
			got = append(got, t.Name)
			if _, there := t.InputSchema.Properties["action"]; there {
				return fmt.Errorf("%s takes action", t.Name)
			}
			for _, banned := range []string{"transfer", "sign_in", "file", "upload", "download"} {
				if strings.Contains(t.Name, banned) {
					return fmt.Errorf("a tool named %s", t.Name)
				}
			}
			for prop, schema := range t.InputSchema.Properties {
				if schema["type"] == "array" && schema["items"] == nil {
					return fmt.Errorf("%s.%s is an array with no items", t.Name, prop)
				}
				if t.Name == "settings_update" {
					for _, banned := range []string{"sign_in", "two_factor", "sso_issuer", "sso_client_id", "sso_client_secret"} {
						if prop == banned {
							return fmt.Errorf("the settings tool takes %s", prop)
						}
					}
				}
			}
			readOnly[t.Name] = t.Annotations.ReadOnly != nil && *t.Annotations.ReadOnly
			destructive[t.Name] = t.Annotations.Destructive != nil && *t.Annotations.Destructive
		}
		sort.Strings(got)
		sort.Strings(want)
		if !slices.Equal(got, want) {
			return fmt.Errorf("the tools are %v", got)
		}
		// A _list and a _read are read-only, a _delete destructive, and
		// nothing else either.
		for _, n := range got {
			verb := n[strings.LastIndex(n, "_")+1:]
			if readOnly[n] != (verb == "list" || verb == "read") {
				return fmt.Errorf("%s read-only is %v", n, readOnly[n])
			}
			if destructive[n] != (verb == "delete") {
				return fmt.Errorf("%s destructive is %v", n, destructive[n])
			}
		}
		return nil
	})

	// Every read an agent makes answers what the console's route answers the
	// same member.
	check(suite, "connect's description quotes a Device's refusals as the daemon words them now", func() error {
		a, err := agent.rpc("tools/list", nil)
		if err != nil {
			return err
		}
		var listed struct {
			Result struct {
				Tools []struct {
					Name        string `json:"name"`
					Description string `json:"description"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal(a.raw, &listed); err != nil {
			return fmt.Errorf("tools/list answered %d %.200s", a.status, a.raw)
		}
		for _, t := range listed.Result.Tools {
			if t.Name != "connect" {
				continue
			}
			for _, said := range []error{wire.ErrDeclined, wire.ErrNoAnswer, wire.NobodySignedIn("Approval"),
				wire.Forbidden(wire.AudienceAgent, wire.KindConnect, wire.LevelOff)} {
				if !strings.Contains(t.Description, `"`+said.Error()+`"`) {
					return fmt.Errorf("connect's description does not quote %q", said.Error())
				}
			}
			return nil
		}
		return errors.New("no connect tool")
	})

	check(suite, "reads answer what their routes answer", func() error {
		var problems []string
		note := func(err error) {
			if err != nil {
				problems = append(problems, err.Error())
			}
		}
		// The Devices: the same ids, and no notes for people.
		note(func() error {
			got, err := agent.toolDone("devices_list", map[string]any{"archived_at": "", "limit": 200})
			if err != nil {
				return err
			}
			for _, k := range []string{"devices", "total", "page", "size"} {
				if _, ok := got[k]; !ok {
					return fmt.Errorf("devices_list has no %s", k)
				}
			}
			viaAPI, err := s.want(200, "GET", "/api/devices?archived_at=&limit=200", nil)
			if err != nil {
				return err
			}
			for _, raw := range got["devices"].([]any) {
				if _, held := raw.(map[string]any)["person_notes"]; held {
					return errors.New("devices_list carries person_notes")
				}
			}
			if a, b := steadyIDs(got["devices"]), steadyIDs(viaAPI["devices"]); !slices.Equal(a, b) {
				return fmt.Errorf("devices_list %v, the route %v", a, b)
			}
			return nil
		}())
		// The Segments, Groups and Policies.
		note(func() error {
			for _, k := range []string{"segments", "groups", "policies"} {
				got, err := agent.toolDone(k+"_list", map[string]any{"limit": 200})
				if err != nil {
					return err
				}
				viaAPI, err := s.want(200, "GET", "/api/"+k+"?limit=200", nil)
				if err != nil {
					return err
				}
				if a, b := steadyIDs(got[k]), steadyIDs(viaAPI[k]); !slices.Equal(a, b) {
					return fmt.Errorf("%s_list %v, the route %v", k, a, b)
				}
			}
			return nil
		}())
		// The members, each with who they are.
		note(func() error {
			got, err := agent.toolDone("members_list", map[string]any{"limit": 200})
			if err != nil {
				return err
			}
			viaAPI, err := s.want(200, "GET", "/api/members?limit=200", nil)
			if err != nil {
				return err
			}
			if a, b := idsOf(got["members"], "user_id"), idsOf(viaAPI["members"], "user_id"); !slices.Equal(a, b) {
				return fmt.Errorf("member list %v, the route %v", a, b)
			}
			for _, raw := range got["members"].([]any) {
				m := raw.(map[string]any)
				if m["email"] == nil {
					return fmt.Errorf("member %v has no email", m["user_id"])
				}
			}
			return nil
		}())
		// The settings.
		note(func() error {
			got, err := agent.toolDone("settings_list", map[string]any{})
			if err != nil {
				return err
			}
			row, err := settingsRow(s)
			if err != nil {
				return err
			}
			got = flatSettings(got)
			for _, k := range []string{"retention_days", "personal_devices", "two_factor"} {
				if fmt.Sprint(got[k]) != fmt.Sprint(row[k]) {
					return fmt.Errorf("settings get %s is %v, the route %v", k, got[k], row[k])
				}
			}
			return nil
		}())
		// A Policy.
		note(func() error {
			viaAPI, err := s.want(200, "GET", "/api/policies?limit=1", nil)
			if err != nil {
				return err
			}
			list, _ := viaAPI["policies"].([]any)
			if len(list) == 0 {
				return nil
			}
			p := list[0].(map[string]any)
			found, err := agent.toolDone("policies_list", map[string]any{"id": p["id"]})
			if err != nil {
				return err
			}
			rows, _ := found["policies"].([]any)
			if len(rows) != 1 {
				return fmt.Errorf("policies_list id answered %v", found)
			}
			got := rows[0].(map[string]any)
			for _, k := range []string{"name", "person_commands", "agent_screen_view", "hash"} {
				if fmt.Sprint(got[k]) != fmt.Sprint(p[k]) {
					return fmt.Errorf("policies_list %s is %v, the route %v", k, got[k], p[k])
				}
			}
			return nil
		}())
		// The trail, up to a minute ago so nothing being written now moves it.
		note(func() error {
			to := time.Now().Unix() - 120
			got, err := agent.toolDone("audit_list", map[string]any{"ts_to": to, "limit": 20})
			if err != nil {
				return err
			}
			viaAPI, err := s.want(200, "GET", fmt.Sprintf("/api/audit?ts_to=%d&limit=20", to), nil)
			if err != nil {
				return err
			}
			if a, b := idsOf(got["audit"], "id"), idsOf(viaAPI["audit"], "id"); !slices.Equal(a, b) {
				return fmt.Errorf("audit_list %v, the route %v", a, b)
			}
			return nil
		}())
		// This agent's own Connection is among its own.
		note(func() error {
			got, err := agent.toolDone("sessions_list", map[string]any{"user_id": "me"})
			if err != nil {
				return err
			}
			if !slices.Contains(idsOf(got["sessions"], "id"), s.seed.id["owner-agent"]) {
				return errors.New("sessions_list user_id me does not hold this agent's own")
			}
			// The roles suite makes and ends Connections while this runs, so
			// two reads can differ by what it did between them: they have to
			// agree once in five.
			var all, viaAPI map[string]any
			for try := 0; try < 5; try++ {
				var err error
				if all, err = agent.toolDone("sessions_list", map[string]any{}); err != nil {
					return err
				}
				if viaAPI, err = s.want(200, "GET", "/api/sessions?limit=1", nil); err != nil {
					return err
				}
				if fmt.Sprint(all["total"]) == fmt.Sprint(viaAPI["total"]) {
					return nil
				}
			}
			return fmt.Errorf("sessions_list counts %v, the route %v", all["total"], viaAPI["total"])
		}())
		if len(problems) > 0 {
			return errors.New(strings.Join(problems, "; "))
		}
		return nil
	})

	// A token lent less than a tool needs is refused before anything is read or
	// changed, naming the scope; a required argument and a wrong type are refused
	// before the tool runs.
	check(suite, "scopes and arguments are refused in their words", func() error {
		noManage, noRun, noRead := s.as("owner-agent-nomanage"), s.as("owner-agent-norun"), s.as("owner-agent-noread")
		name := "smoke-scope-" + s.seed.tag
		cases := []struct {
			who   caller
			words string
			tool  string
			args  map[string]any
		}{
			{noManage, "Insufficient permissions.", "groups_create", map[string]any{"name": name}},
			{noManage, "Insufficient permissions.", "devices_update", map[string]any{"device": "smoke-nowhere", "name": name}},
			{noManage, "Insufficient permissions.", "audit_list", nil},
			{noManage, "Insufficient permissions.", "members_list", map[string]any{}},
			{noRun, "Insufficient permissions.", "terminal_type", map[string]any{"device": "smoke-nowhere", "text": "hostname"}},
			{noRun, "Insufficient permissions.", "policies_create", map[string]any{"name": name, "agent_screen_view": "allow"}},
			{noRun, "Insufficient permissions.", "screens_update", map[string]any{"device": "smoke-nowhere", "chosen": ""}},
			{noRun, "Insufficient permissions.", "clipboard_read", map[string]any{"device": "smoke-nowhere"}},
			{noRun, "Insufficient permissions.", "devices_update", map[string]any{"device": "smoke-nowhere", "agent_notes": "x"}},
			{noRead, "Insufficient permissions.", "screens_list", map[string]any{"device": "smoke-nowhere"}},
			{agent, "text is required.", "terminal_type", map[string]any{"device": "smoke-nowhere"}},
			{agent, "settle_ms must be a number.", "screen_use", map[string]any{"device": "smoke-nowhere", "actions": []map[string]any{{"type": "move"}}, "settle_ms": "soon"}},
			{agent, "q exceeds 50 bytes.", "devices_list", map[string]any{"q": strings.Repeat("q", 60)}},
		}
		var problems []string
		for _, c := range cases {
			if err := c.who.toolRefused(c.words, c.tool, c.args); err != nil {
				problems = append(problems, err.Error())
			}
		}
		// What devices:run does not stop: the console's own reads.
		if got, err := agent.toolDone("devices_list", map[string]any{"limit": "2"}); err != nil || fmt.Sprint(got["size"]) != "2" {
			problems = append(problems, fmt.Sprintf("devices_list limit \"2\" answered size %v: %v", got["size"], err))
		}
		// Nothing was made by the refusals.
		for _, list := range []string{"groups", "policies"} {
			found, err := s.want(200, "GET", "/api/"+list+"?name="+name, nil)
			if err != nil {
				problems = append(problems, err.Error())
			} else if fmt.Sprint(found["total"]) != "0" {
				problems = append(problems, "a refused call made a "+list+" row")
			}
		}
		if len(problems) > 0 {
			return errors.New(strings.Join(problems, "; "))
		}
		return nil
	})

	// A Policy written with only people's rules, a name or a description needs
	// no devices:run; one with an agent's rule does.
	// Two chat windows on one token are two MCP sessions, and each holds its
	// own Device: one connecting elsewhere does not knock the other off, and
	// neither acts on the other's Device on instructions only the other read. Both
	// Devices are offline, so a hold is answered "Device is offline." by the Device's
	// side, and its absence "Not connected" before it gets there.
	check(suite, "two MCP sessions on one token hold two Devices at once", func() error {
		now := time.Now().Unix()
		var ids, names []string
		for i := 0; i < 2; i++ {
			id, name := "mch_smk"+lower(9), fmt.Sprintf("smoke-window-%d-%s", i, lower(6))
			ids, names = append(ids, id), append(names, name)
			if _, err := sql(fmt.Sprintf(
				`INSERT INTO devices (id,name,hostname,os,arch,public_key,installed,segment_id,policy_id,created_at,offline_since,vsmachine_version)
				 SELECT %s,%s,'smoke','linux','amd64','',1,segments.id,`+firstPolicy+`,%d,%d,'0.0.0'
				   FROM segments ORDER BY segments.created_at LIMIT 1`,
				quote(id), quote(name), now, now-60)); err != nil {
				return err
			}
			defer sql(fmt.Sprintf("UPDATE mcp_sessions SET held_device_id=NULL,held_channel_id=NULL WHERE held_device_id=%s;\nDELETE FROM audit WHERE device_id=%s;\nDELETE FROM devices WHERE id=%s",
				quote(id), quote(id), quote(id)))
		}
		a, b := agent.inWindow("smoke-a-"+s.seed.tag), agent.inWindow("smoke-b-"+s.seed.tag)
		held := func(w caller, i int) error {
			return w.toolRefused("Device is offline.", "terminal_type", map[string]any{"device": ids[i], "text": "true"})
		}
		notHeld := func(w caller, i int) error {
			return w.toolRefused(fmt.Sprintf(`Not connected to %s: another Device is held. Call instructions_list with device %s, then connect.`, names[i], names[i]),
				"terminal_type", map[string]any{"device": ids[i], "text": "true"})
		}
		connect := func(w caller, i int) error {
			if _, err := w.toolDone("instructions_list", map[string]any{"device": ids[i]}); err != nil {
				return err
			}
			_, err := w.toolDone("connect", map[string]any{"device": ids[i]})
			return err
		}
		if err := connect(a, 0); err != nil {
			return err
		}
		if err := connect(b, 1); err != nil {
			return err
		}
		if err := held(a, 0); err != nil {
			return fmt.Errorf("window A, after B connected elsewhere: %w", err)
		}
		if err := held(b, 1); err != nil {
			return fmt.Errorf("window B: %w", err)
		}
		// A on B's Device is refused, and that lets A's own hold go; B's
		// stands.
		if err := notHeld(a, 1); err != nil {
			return fmt.Errorf("window A on B's Device: %w", err)
		}
		if err := held(b, 1); err != nil {
			return fmt.Errorf("window B, after A was refused on its Device: %w", err)
		}
		if err := connect(a, 1); err != nil {
			return err
		}
		if err := held(a, 1); err != nil {
			return fmt.Errorf("window A, once it read B's Device's instructions itself: %w", err)
		}
		return held(b, 1)
	})

	check(suite, "devices:run is needed for an agent's rules, not people's", func() error {
		name := "smoke-mcp-" + s.seed.tag
		made, err := s.want(201, "POST", "/api/policies", map[string]any{"name": name})
		if err != nil {
			return err
		}
		id := fmt.Sprint(made["id"])
		defer s.call("DELETE", "/api/policies/"+id, nil)
		noRun := s.as("owner-agent-norun")
		if _, err := noRun.toolDone("policies_update", map[string]any{"id": id, "description": "smoke", "person_screen_view": "allow"}); err != nil {
			return err
		}
		if err := noRun.toolRefused("Insufficient permissions.", "policies_update", map[string]any{"id": id, "agent_commands": "allow"}); err != nil {
			return err
		}
		found, err := agent.toolDone("policies_list", map[string]any{"id": id})
		if err != nil {
			return err
		}
		rows, _ := found["policies"].([]any)
		if len(rows) != 1 {
			return fmt.Errorf("policies_list id answered %v", found)
		}
		got := rows[0].(map[string]any)
		if got["description"] != "smoke" || got["person_screen_view"] != "allow" || got["agent_commands"] == "allow" {
			return fmt.Errorf("the Policy reads %v %v %v", got["description"], got["person_screen_view"], got["agent_commands"])
		}
		return nil
	})

	// The trail keeps changing a record, each as one row of the tool and its
	// argument names, and nothing for a read. Reading a Device's rules is a
	// read: a channel's row is the connect gate's, written only when one opens.
	check(suite, "the trail: one row for each record change, names only, none for reads or a Device's rules", func() error {
		// An agent Session of its own, so no other check's calls are counted.
		agent := s.as("owner-agent-trail")
		session := s.seed.id["owner-agent-trail"]
		// Reads first: none of them is a row.
		for _, r := range []struct {
			tool string
			args map[string]any
		}{
			{"devices_list", nil}, {"groups_list", nil}, {"segments_list", nil}, {"policies_list", nil}, {"members_list", map[string]any{}},
			{"settings_list", map[string]any{}},
			{"sessions_list", map[string]any{"user_id": "me"}}, {"audit_list", map[string]any{"limit": 1}},
			{"join_codes_list", map[string]any{}},
		} {
			if _, err := agent.toolDone(r.tool, r.args); err != nil {
				return err
			}
		}
		// Then a record made, changed and deleted, and a Device taken up.
		name := "smoke-trail-" + s.seed.tag
		made, err := agent.toolDone("groups_create", map[string]any{"name": name, "description": "a secret description"})
		if err != nil {
			return err
		}
		id := fmt.Sprint(made["id"])
		if _, err := agent.toolDone("groups_update", map[string]any{"id": id, "name": name + "-2"}); err != nil {
			return err
		}
		if _, err := agent.toolDone("groups_delete", map[string]any{"id": id}); err != nil {
			return err
		}
		rows := 3
		if lab := s.labDevice(); lab != nil {
			// The instructions alone, without connecting: nothing opens on the
			// Device, and nothing is written.
			if _, err := agent.toolDone("instructions_list", map[string]any{"device": lab.ID}); err != nil {
				return err
			}
		}
		// The rows are written as each request ends.
		time.Sleep(time.Second)
		trail, err := s.want(200, "GET", fmt.Sprintf("/api/audit?connection_id=%s&limit=50", session), nil)
		if err != nil {
			return err
		}
		list, _ := trail["audit"].([]any)
		if len(list) != rows {
			return fmt.Errorf("%d rows for %d recorded calls: %v", len(list), rows, list)
		}
		tools := map[string]int{}
		for _, raw := range list {
			r := raw.(map[string]any)
			if r["path"] != mcpPath() || r["method"] != "POST" {
				return fmt.Errorf("a row on %v %v", r["method"], r["path"])
			}
			var payload struct {
				Tool      string   `json:"tool"`
				Arguments []string `json:"arguments"`
			}
			text := fmt.Sprint(r["payload"])
			if err := json.Unmarshal([]byte(text), &payload); err != nil {
				return fmt.Errorf("a payload that is not names: %.100s", text)
			}
			var shape map[string]any
			json.Unmarshal([]byte(text), &shape)
			if len(shape) != 2 || strings.Contains(text, "secret") || strings.Contains(text, name) {
				return fmt.Errorf("a payload holding more than names: %.200s", text)
			}
			tools[payload.Tool]++
		}
		if tools["groups_create"] != 1 || tools["groups_update"] != 1 || tools["groups_delete"] != 1 || tools["connect"] != 0 {
			return fmt.Errorf("rows by tool: %v", tools)
		}
		return nil
	})
}

// idsOf is the sorted values of one field in a list of rows.
func idsOf(list any, field string) []string {
	rows, _ := list.([]any)
	out := make([]string, 0, len(rows))
	for _, raw := range rows {
		if r, ok := raw.(map[string]any); ok {
			out = append(out, fmt.Sprint(r[field]))
		}
	}
	sort.Strings(out)
	return out
}

// steadyIDs is the sorted ids of a list's rows, leaving out the records this
// or another suite is making and deleting while the list is read.
func steadyIDs(list any) []string {
	rows, _ := list.([]any)
	out := make([]string, 0, len(rows))
	for _, raw := range rows {
		r, _ := raw.(map[string]any)
		if name, _ := r["name"].(string); strings.HasPrefix(name, "smoke-") {
			continue
		}
		out = append(out, fmt.Sprint(r["id"]))
	}
	sort.Strings(out)
	return out
}
