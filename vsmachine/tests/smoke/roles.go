package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// subjectHeld is held by whatever changes the roles subject -- their role,
// whether they are disabled -- so two checks never change them at once.
var subjectHeld sync.Mutex

const notYours = "Insufficient permissions."

// The two permissions tables in docs/plan.md, "What each role sees" and "What
// each role does", for every role below the owner, both ways: what a role may
// do is done and read back, and what it may not is refused in its words and
// shown not to have happened. The subject is a second account of the owner's,
// already a member, given an API key and an agent's token written into the database at
// the start; the owner moves it through Operator, Power User and Admin, and
// puts back its role, Segments and Policies at the end, pass or fail.
//
// Everything aimed at is the run's own: two Segments, two Policies, a Group
// and two stand-in Devices with no computer behind them -- one the subject's
// own, moved to a Segment as each role is checked, and one archived in the
// Segment the subject is not let into.
func rolesSuite(s *session) {
	const suite = "roles"
	if s.subjectID == "" {
		check(suite, "the subject", func() error {
			return fmt.Errorf("%s is not an enabled member: nothing here can run", *subject)
		})
		return
	}
	r := &rolesRun{s: s, owner: s.caller, key: s.as("subject-key"), agent: s.as("subject-agent"), tag: s.seed.tag}
	r.key.who, r.agent.who = "the subject's key", "the subject's agent"
	// Held from the moment the subject is first changed until it is put back.
	defer func() {
		if r.holding {
			subjectHeld.Unlock()
		}
	}()
	ready := false
	check(suite, "set up: the subject as it was, and the run's Segments, Policies, Group and Devices", func() error {
		err := r.setup()
		ready = err == nil
		return err
	})
	defer check(suite, "put back: the subject's role, Segments and Policies, and every record the run made gone", r.teardown)
	if !ready {
		return
	}

	for i, role := range []string{"operator", "power", "admin"} {
		label := map[string]string{"operator": "Operator", "power": "Power User", "admin": "Admin"}[role]
		ready := false
		check(suite, label+": the subject is "+label, func() error {
			err := r.become(role, i > 0)
			ready = err == nil
			return err
		})
		if !ready {
			continue
		}
		// What the role sees comes first: the Device moves out of an admin's
		// reach below.
		check(suite, label+": Devices, Segments and Policies are what the role sees", r.sees)
		// None of these reads or writes what another of them does.
		together(
			func() {
				check(suite, label+": Groups and members are all; the Audit and Connections as the role allows", r.trail)
			},
			func() { check(suite, label+": join codes: who sees and cancels which, and naming a Policy", r.codes) },
			func() { check(suite, label+": MCP reads answer what the routes answer the role", r.mcpReads) },
			func() { check(suite, label+": Groups, Segments and Policies, by the route", r.records) },
			func() { check(suite, label+": Groups, Segments and Policies, over MCP", r.mcpRecords) },
			func() {
				check(suite, label+": the settings, the keys, the members and Connections", r.settingsAndPeople)
			},
		)
		// The Device after them: it moves off P1 and back, and deleting P1 is
		// refused above because the Device is on it.
		check(suite, label+": a Device of their own: its owner, then rename, Group, notes, instructions, Segment, Policy", r.device)
		check(suite, label+": the same over MCP, word for word", r.mcpDevice)
		check(suite, label+": resolve=true is null for what the role cannot read", r.resolved)
		if role == "operator" {
			check(suite, label+": given no Segment, no Device in one is reached", r.noSegments)
		}
		if role == "admin" {
			check(suite, label+": Segments and Policies assigned to themselves, and the owner's own refusals", r.adminOnly)
		}
		check(suite, label+": archive, and delete for an admin", r.archive)
	}
	check(suite, "demoted from Admin to Operator: the same key follows the new role at once", r.demote)
	check(suite, "the subject's MCP calls are on the trail by name alone", r.trailShape)
	check(suite, "Limited: the same rule as every role, an assigned Device whatever its Policy, and nothing changed", r.limited)
	check(suite, "Sharing: an invite reaches a Device and Remove ends it; a guest link's Connection reads its page and no console route", r.sharing)
	check(suite, "the time frame: Expired and Scheduled refused in their words, nothing revoked, none for an Admin", r.frame)
}

type rolesRun struct {
	s                  *session
	owner, key, agent  caller
	tag, role          string
	segA, segB         string
	p1, p2, g          string
	a, b, nameA, nameB string
	// The subject as it was found, to be put back.
	was struct {
		role                     string
		segments, policies       []string
		newSegments, newPolicies bool
	}
	codesMu   sync.Mutex
	madeCodes []string
	spare     int
	// Whether this run holds the subject.
	holding bool
}

// subjectFirst is closed once the security suite's check that disables the
// subject is over, or at once when that suite is not running: the roles suite
// waits for it before it changes the subject, so neither waits out the other.
var subjectFirst = make(chan struct{})

// rank is the app server's order of the roles the subject is walked through.
var rank = map[string]int{"limited": 0, "operator": 1, "power": 2, "admin": 3}

func (r *rolesRun) below(role string) bool {
	return rank[r.role] < rank[role]
}

func (r *rolesRun) setup() error {
	s := r.s
	r.was.role = s.subjectRole
	r.a, r.b = s.seed.device, "mch_smk"+lower(9)
	r.nameA, r.nameB = "smoke-a-"+r.tag, "smoke-b-"+r.tag
	p := &probe{}
	// What the run works on, made as the owner, each step at once where it
	// can be: the Policies and Group; the Segments; then the stand-in Devices and a permanent code for
	// Segment B and its Policy, which the subject below admin is not shown,
	// being in neither.
	made := func(into *string, path string, body map[string]any) func() {
		return func() { *into = fmt.Sprint(p.ok(r.owner, 201, "POST", "/api"+path, body)["id"]) }
	}
	together(
		made(&r.p1, "/policies", map[string]any{"name": "smoke-p1-" + r.tag}),
		made(&r.p2, "/policies", map[string]any{"name": "smoke-p2-" + r.tag}),
		made(&r.g, "/groups", map[string]any{"name": "smoke-g-" + r.tag}),
		r.sweepOld,
	)
	if err := p.err(); err != nil {
		return err
	}
	together(
		made(&r.segA, "/segments", map[string]any{"name": "smoke-a-" + r.tag}),
		made(&r.segB, "/segments", map[string]any{"name": "smoke-b-" + r.tag}),
	)
	if err := p.err(); err != nil {
		return err
	}
	var devicesErr error
	together(
		func() { devicesErr = r.resetDevices(true) },
		func() {
			code := p.ok(r.owner, 201, "POST", "/api/join-codes", map[string]any{"kind": "permanent", "segment_id": r.segB, "policy_id": r.p2, "label": "smoke"})
			r.keepCode(joinCodeOf(code["code"]))
		},
	)
	if devicesErr != nil {
		return devicesErr
	}
	if err := p.err(); err != nil {
		return err
	}
	// From here the subject changes: it is taken as it is now, once nothing
	// else is changing it, and is given the run's Segment A and Policy P1 and
	// nothing else, and no new ones: it reaches a Device in A under P1.
	// What the run made was given to it on the way, and is
	// not part of how it was found.
	<-subjectFirst
	subjectHeld.Lock()
	r.holding = true
	rows := firstList(p.ok(r.owner, 200, "GET", "/api/members?user_id="+s.subjectID, nil))
	if err := p.err(); err != nil {
		return err
	}
	var segs, pols []string
	if len(rows) == 1 {
		m := rows[0].(map[string]any)
		r.was.role = fmt.Sprint(m["role"])
		r.was.newSegments, r.was.newPolicies = toFloat(m["new_segments"]) == 1, toFloat(m["new_policies"]) == 1
		segs, pols = toStrings(m["segment_ids"]), toStrings(m["policy_ids"])
	}
	ours := []string{r.segA, r.segB, r.p1, r.p2}
	r.was.segments = slices.DeleteFunc(slices.Clone(segs), func(id string) bool { return slices.Contains(ours, id) })
	r.was.policies = slices.DeleteFunc(slices.Clone(pols), func(id string) bool { return slices.Contains(ours, id) })
	p.ok(r.owner, 204, "PATCH", "/api/members/"+s.subjectID, map[string]any{"new_segments": false, "new_policies": false})
	// One another suite deleted since is gone already: 404 is as good as 204.
	taken := func(path string) {
		if _, status, err := r.owner.call("DELETE", "/api/members/"+s.subjectID+path, nil); err != nil || (status != 204 && status != 404) {
			p.add(fmt.Errorf("taking %s off the subject answered %d: %v", path, status, err))
		}
	}
	var steps []func()
	for _, seg := range segs {
		if seg != r.segA {
			steps = append(steps, func() { taken("/segments/" + seg) })
		}
	}
	for _, pol := range pols {
		if pol != r.p1 {
			steps = append(steps, func() { taken("/policies/" + pol) })
		}
	}
	steps = append(steps, func() {
		p.ok(r.owner, 201, "POST", "/api/members/"+s.subjectID+"/segments/"+r.segA, nil)
	}, func() {
		p.ok(r.owner, 201, "POST", "/api/members/"+s.subjectID+"/policies/"+r.p1, nil)
	})
	together(steps...)
	return p.err()
}

// resetDevices puts the subject's stand-in Device back, nobody's, in Segment
// A under P1, unarchived and with nothing written on it, making it again if it
// was deleted; and, the first time, the archived one in Segment B. Both are
// installed: a temporary session moves only by Install, and these are Devices
// the checks move.
func (r *rolesRun) resetDevices(first bool) error {
	now := time.Now().Unix()
	stmts := []string{
		fmt.Sprintf(`INSERT OR IGNORE INTO devices (id,name,hostname,os,arch,public_key,installed,owner_id,segment_id,policy_id,created_at,offline_since,vsmachine_version)
			VALUES (%s,%s,'smoke','linux','amd64','smoke',1,NULL,%s,%s,%d,%d,'smoke')`, quote(r.a), quote(r.nameA), quote(r.segA), quote(r.p1), now, now),
		fmt.Sprintf(`UPDATE devices SET installed=1,owner_id=NULL,segment_id=%s,policy_id=%s,group_id=NULL,archived_at=NULL,name=%s,person_notes=NULL,
			agent_notes=NULL,person_instruction=NULL,agent_instruction=NULL WHERE id=%s`, quote(r.segA), quote(r.p1), quote(r.nameA), quote(r.a)),
	}
	if first {
		stmts = append(stmts, fmt.Sprintf(`INSERT INTO devices (id,name,hostname,os,arch,public_key,installed,segment_id,policy_id,created_at,offline_since,archived_at,vsmachine_version)
			VALUES (%s,%s,'smoke','linux','amd64','smoke',1,%s,%s,%d,%d,%d,'smoke')`, quote(r.b), quote(r.nameB), quote(r.segB), quote(r.p2), now, now, now))
	}
	_, err := sqlAll(strings.Join(stmts, ";\n"))
	return err
}

// sweepOld deletes the run's kind of record that a run which never reached its
// end left behind, an hour on.
func (r *rolesRun) sweepOld() {
	old := float64(time.Now().Unix() - 3600)
	for _, list := range []string{"join-codes", "segments", "policies", "groups"} {
		got, err := r.owner.want(200, "GET", "/api/"+list+"?q=smoke&limit=200", nil)
		if err != nil {
			continue
		}
		for _, raw := range firstList(got) {
			row := raw.(map[string]any)
			name, _ := row["name"].(string)
			label, _ := row["label"].(string)
			at := toFloat(row["created_at"])
			if at == 0 {
				at = toFloat(row["updated_at"])
			}
			if at > old || !(strings.HasPrefix(name, "smoke-") || label == "smoke") {
				continue
			}
			id := fmt.Sprint(row["id"])
			if list == "join-codes" {
				id = joinCodeOf(row["code"])
			}
			r.owner.call("DELETE", "/api/"+list+"/"+id, nil)
		}
	}
}

func (r *rolesRun) keepCode(code string) {
	r.codesMu.Lock()
	r.madeCodes = append(r.madeCodes, code)
	r.codesMu.Unlock()
}

// become makes the subject one role, keeping what it was given: Segment A and
// Policy P1, which a Power User also sets. Every phase after the first starts
// with the subject's own Device put back.
func (r *rolesRun) become(role string, reset bool) error {
	var resetErr error
	var wg sync.WaitGroup
	if reset {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resetErr = r.resetDevices(false)
		}()
	}
	_, err := r.owner.want(204, "PATCH", "/api/members/"+r.s.subjectID, map[string]any{"role": role})
	wg.Wait()
	if err != nil {
		return err
	}
	if resetErr != nil {
		return resetErr
	}
	r.role = role
	// The key reads the role as it is now.
	_, err = r.key.want(200, "GET", "/api/groups?limit=1", nil)
	return err
}

// ---- what the role sees ----

func (r *rolesRun) sees() error {
	p := &probe{}
	k := r.key
	admin := !r.below("admin")
	// Each read asked at once, then judged.
	listed := func(path, key, field string) func() []string {
		var out []string
		done := make(chan struct{})
		go func() {
			defer close(done)
			out = idsOf(p.ok(k, 200, "GET", "/api"+path, nil)[key], field)
		}()
		return func() []string { <-done; return out }
	}
	devices := listed("/devices?limit=200", "devices", "id")
	byID := listed("/devices?id="+r.b, "devices", "id")
	segs := listed("/segments?limit=200", "segments", "id")
	pols := listed("/policies?limit=200", "policies", "id")
	// Devices: those whose Segment and Policy they were given, their own A
	// among them; never B, by list or by id, whatever the role: an admin is
	// narrowed too.
	ids := devices()
	p.must(slices.Contains(ids, r.a), "their own Device in Segment A is not listed")
	p.must(!slices.Contains(ids, r.b), "Device B listed, as %s", r.role)
	p.must(len(byID()) == 0, "devices?id=B answered %d rows as %s", len(byID()), r.role)
	// Segments: A alone; an admin, every one.
	if admin {
		p.must(slices.Contains(segs(), r.segA) && slices.Contains(segs(), r.segB), "an admin is listed %v", segs())
	} else {
		p.must(slices.Equal(segs(), []string{r.segA}), "Segments listed %v, wanted A alone", segs())
	}
	// Policies: what their Devices and Segments use; never what only B uses.
	p.must(slices.Contains(pols(), r.p1), "Policy P1 is not listed")
	p.must(slices.Contains(pols(), r.p2) == admin, "Policy P2 listed: %v, as %s", slices.Contains(pols(), r.p2), r.role)
	return p.err()
}

func (r *rolesRun) trail() error {
	p := &probe{}
	k := r.key
	admin := !r.below("admin")
	together(
		func() {
			groups := idsOf(p.ok(k, 200, "GET", "/api/groups?limit=200", nil)["groups"], "id")
			p.must(slices.Contains(groups, r.g), "the Group is not listed")
		},
		func() {
			got := p.ok(k, 200, "GET", "/api/members?limit=200", nil)
			members := idsOf(got["members"], "user_id")
			p.must(slices.Contains(members, r.s.userID) && slices.Contains(members, r.s.subjectID), "members listed %v", members)
			// A member is their account, and what they were given is on the row.
			for _, raw := range firstList(got) {
				for _, f := range []string{"email", "first_name", "last_name", "last_login_at", "segment_ids", "policy_ids", "device_ids"} {
					_, held := raw.(map[string]any)[f]
					p.must(held, "a members row has no %s", f)
				}
				for _, f := range []string{"name", "email_codes"} {
					_, held := raw.(map[string]any)[f]
					p.must(!held, "a members row still has %s", f)
				}
			}
		},
		func() {
			if admin {
				for _, raw := range firstList(p.ok(k, 200, "GET", "/api/audit?limit=5", nil)) {
					_, held := raw.(map[string]any)["ip"]
					p.must(held, "an admin's trail row has no ip")
				}
				return
			}
			p.no(k, 403, notYours, "GET", "/api/audit?limit=5", nil)
		},
		func() {
			if admin {
				return
			}
			for _, raw := range firstList(p.ok(k, 200, "GET", "/api/audit?limit=20&device_id="+r.a, nil)) {
				row := raw.(map[string]any)
				_, ip := row["ip"]
				p.must(!ip, "a row below admin carries ip")
				p.must(row["device_id"] == r.a, "a row of another Device: %v", row["device_id"])
			}
		},
		func() {
			if !admin {
				p.no(k, 404, "Device not found.", "GET", "/api/audit?device_id="+r.b, nil)
			}
		},
		func() {
			// Every role lists Connections; below Admin, its own alone.
			rows := firstList(p.ok(k, 200, "GET", "/api/sessions?limit=200", nil))
			if !admin {
				for _, raw := range rows {
					p.must(raw.(map[string]any)["user_id"] == r.s.subjectID, "a Connection of %v listed below Admin", raw.(map[string]any)["user_id"])
				}
			}
		},
	)
	return p.err()
}

func (r *rolesRun) codes() error {
	p := &probe{}
	k := r.key
	// A temporary code is its issuer's alone; a permanent one everybody's,
	// shown below admin only where it seats a Segment the member is let into,
	// and made and cancelled by a power user and above. Every code names a
	// Segment and a Policy, and never an owner.
	var mine, theirs, shared string
	code := func(into *string, c caller, body map[string]any) func() {
		return func() {
			*into = joinCodeOf(p.ok(c, 201, "POST", "/api/join-codes", body)["code"])
			r.keepCode(*into)
		}
	}
	together(
		code(&mine, k, map[string]any{"segment_id": r.segA, "policy_id": r.p1, "label": "smoke"}),
		code(&theirs, r.owner, map[string]any{"segment_id": r.segA, "policy_id": r.p1, "label": "smoke"}),
		code(&shared, r.owner, map[string]any{"kind": "permanent", "segment_id": r.segA, "policy_id": r.p1, "label": "smoke"}),
	)
	listed := func(c caller, code string, want bool, what string) func() {
		return func() {
			got := fmt.Sprint(p.ok(c, 200, "GET", "/api/join-codes?code="+code, nil)["total"]) == "1"
			p.must(got == want, "%s: listed %v to %s", what, got, c.who)
		}
	}
	steps := []func(){
		listed(k, mine, true, "the subject's temporary code"),
		listed(r.owner, mine, false, "the subject's temporary code"),
		listed(k, theirs, false, "the owner's temporary code"),
		listed(k, shared, true, "a permanent code"),
		listed(r.owner, shared, true, "a permanent code"),
		func() { p.no(k, 404, "Join code not found.", "DELETE", "/api/join-codes/"+theirs, nil) },
		func() { p.no(r.owner, 404, "Join code not found.", "DELETE", "/api/join-codes/"+mine, nil) },
		func() {
			p.toolNo(r.agent, "Join code not found.", "join_codes_delete", map[string]any{"code": theirs})
		},
		// Every code names a Segment and a Policy.
		func() {
			p.no(k, 400, "segment_id is required.", "POST", "/api/join-codes", map[string]any{"label": "smoke"})
		},
		func() {
			p.no(k, 400, "policy_id is required.", "POST", "/api/join-codes", map[string]any{"segment_id": r.segA, "label": "smoke"})
		},
		// MCP: a code made and cancelled through join_code, naming no owner.
		func() {
			made := p.tool(r.agent, "join_codes_create", map[string]any{"segment_id": r.segA, "policy_id": r.p1, "label": "smoke"})
			_, owned := made["owner_id"]
			p.must(!owned, "join_code made a code owned by %v", made["owner_id"])
			if code := joinCodeOf(made["code"]); code != "" {
				r.keepCode(code)
				p.tool(r.agent, "join_codes_delete", map[string]any{"code": code})
			}
		},
	}
	// Into Segment B the subject is not let.
	if r.below("admin") {
		steps = append(steps, func() {
			p.no(k, 404, "Segment not found.", "POST", "/api/join-codes", map[string]any{"segment_id": r.segB, "policy_id": r.p1})
		})
	}
	// Below admin, whatever the role, a code names only a Policy the member
	// was given: P2, on nothing they reach, is not there to them.
	var named, ownPermanent string
	switch r.role {
	case "operator":
		steps = append(steps, func() {
			p.no(k, 404, "Policy not found.", "POST", "/api/join-codes", map[string]any{"segment_id": r.segA, "policy_id": r.p2})
		}, func() {
			p.no(k, 403, notYours, "POST", "/api/join-codes", map[string]any{"kind": "permanent", "segment_id": r.segA, "policy_id": r.p1, "label": "smoke"})
		})
	case "power":
		steps = append(steps, func() {
			p.no(k, 404, "Policy not found.", "POST", "/api/join-codes", map[string]any{"segment_id": r.segA, "policy_id": r.p2})
		})
	case "admin":
		steps = append(steps, code(&named, k, map[string]any{"segment_id": r.segA, "policy_id": r.p2, "label": "smoke"}))
	}
	if !r.below("power") {
		steps = append(steps, code(&ownPermanent, k, map[string]any{"kind": "permanent", "segment_id": r.segA, "policy_id": r.p1, "label": "smoke"}))
	}
	together(steps...)
	// A power user and above cancels a permanent code; an operator is refused
	// and the owner cancels it. Each their own temporary one.
	cancel := func(c caller, code string) func() {
		return func() {
			if code != "" {
				p.ok(c, 204, "DELETE", "/api/join-codes/"+code, nil)
			}
		}
	}
	sharedBy := k
	if r.below("power") {
		p.no(k, 403, notYours, "DELETE", "/api/join-codes/"+shared, nil)
		sharedBy = r.owner
	}
	together(cancel(sharedBy, shared), cancel(k, mine), cancel(r.owner, theirs), cancel(k, named), cancel(k, ownPermanent))
	return p.err()
}

// ---- what the role does to records ----

func (r *rolesRun) records() error {
	p := &probe{}
	k := r.key
	admin := !r.below("admin")
	power := !r.below("power")
	name := fmt.Sprintf("smoke-%s-%s", r.role, r.tag)
	// Groups: every role; their instructions a Power User's and up.
	group := func() {
		g := fmt.Sprint(p.ok(k, 201, "POST", "/api/groups", map[string]any{"name": name})["id"])
		p.ok(k, 204, "PATCH", "/api/groups/"+g, map[string]any{"name": name + "-2", "description": "smoke"})
		p.gate(k, power, 204, "PATCH", "/api/instructions/"+g, map[string]any{"person_instruction": "smoke", "agent_instruction": "smoke"})
		row := p.one(r.owner, "groups", g)
		p.must(row["name"] == name+"-2" && row["description"] == "smoke", "the Group reads %v", row)
		said := p.said(r.owner, g)
		p.must((said["person_instruction"] == "smoke") == power, "the Group's instruction reads %v as %s", said["person_instruction"], r.role)
		p.ok(k, 204, "DELETE", "/api/groups/"+g, nil)
	}
	// A Group worn by a Device in Segment B: below admin, not the subject's
	// to rename or delete, as either reaches a Device it does not.
	crossing := func() {
		g := fmt.Sprint(p.ok(r.owner, 201, "POST", "/api/groups", map[string]any{"name": name + "-b"})["id"])
		if _, err := sqlAll(fmt.Sprintf(`UPDATE devices SET group_id=%s WHERE id=%s`, quote(g), quote(r.b))); err != nil {
			p.add(err)
		}
		p.gate(k, admin, 204, "PATCH", "/api/groups/"+g, map[string]any{"name": name + "-b2"})
		p.gate(k, admin, 204, "DELETE", "/api/groups/"+g, nil)
		if !admin {
			p.ok(r.owner, 204, "DELETE", "/api/groups/"+g, nil)
		}
	}
	// Segments and Policies: an admin's alone.
	if !admin {
		refused := func(method, path string, body any) func() {
			return func() { p.no(k, 403, notYours, method, "/api"+path, body) }
		}
		together(group, crossing,
			refused("POST", "/segments", map[string]any{"name": name}),
			refused("PATCH", "/segments/"+r.segA, map[string]any{"name": name}),
			refused("DELETE", "/segments/"+r.segB, nil),
			refused("POST", "/policies", map[string]any{"name": name}),
			refused("PATCH", "/policies/"+r.p1, map[string]any{"description": "refused"}),
			refused("DELETE", "/policies/"+r.p2, nil),
		)
		// Nothing moved.
		together(
			func() {
				seg := p.one(r.owner, "segments", r.segA)
				p.must(seg["name"] == "smoke-a-"+r.tag, "Segment A reads %v", seg["name"])
			},
			func() { p.must(p.one(r.owner, "policies", r.p1)["description"] != "refused", "P1 changed") },
			func() {
				p.must(fmt.Sprint(p.ok(r.owner, 200, "GET", "/api/segments?name="+name, nil)["total"]) == "0", "a refused Segment was made")
			},
		)
		return p.err()
	}
	together(group, crossing,
		func() {
			seg := fmt.Sprint(p.ok(k, 201, "POST", "/api/segments", map[string]any{"name": name})["id"])
			p.ok(k, 204, "PATCH", "/api/segments/"+seg, map[string]any{"name": name + "-2", "description": "smoke"})
			p.ok(k, 204, "PATCH", "/api/instructions/"+seg, map[string]any{"person_instruction": "smoke", "agent_instruction": "smoke"})
			row := p.one(r.owner, "segments", seg)
			_, hasPolicy := row["policy_id"]
			p.must(row["name"] == name+"-2" && !hasPolicy && p.said(r.owner, seg)["agent_instruction"] == "smoke", "the Segment reads %v", row)
			// B holds the archived Device B, and a code names it.
			p.no(k, 409, "Segment is in use by Devices.", "DELETE", "/api/segments/"+r.segB, nil)
			p.ok(k, 204, "DELETE", "/api/segments/"+seg, nil)
		},
		func() {
			pol := fmt.Sprint(p.ok(k, 201, "POST", "/api/policies", map[string]any{"name": name})["id"])
			p.ok(k, 204, "PATCH", "/api/policies/"+pol, map[string]any{"description": "smoke", "person_screen_view": "allow", "person_screen_control": "off",
				"agent_screen_view": "off", "agent_screen_control": "off", "person_files": "off", "person_elevate": "prompt", "agent_elevate": "off", "person_commands": "allow"})
			row := p.one(r.owner, "policies", pol)
			p.must(row["person_screen_view"] == "allow" && row["person_commands"] == "allow", "the Policy reads %v", row)
			p.no(k, 400, "agent_screen_control cannot exceed agent_screen_view.", "PATCH", "/api/policies/"+pol, map[string]any{"agent_screen_control": "prompt"})
			p.no(k, 409, "Policy is in use by Devices.", "DELETE", "/api/policies/"+r.p1, nil)
			p.ok(k, 204, "DELETE", "/api/policies/"+pol, nil)
		},
	)
	return p.err()
}

func (r *rolesRun) mcpRecords() error {
	p := &probe{}
	a := r.agent
	admin := !r.below("admin")
	power := !r.below("power")
	name := fmt.Sprintf("smoke-mcp-%s-%s", r.role, r.tag)
	group := func() {
		g := fmt.Sprint(p.tool(a, "groups_create", map[string]any{"name": name})["id"])
		p.tool(a, "groups_update", map[string]any{"id": g, "description": "smoke"})
		p.toolGate(a, power, "instructions_update", map[string]any{"id": g, "agent_instruction": "smoke"})
		p.must((p.said(r.owner, g)["agent_instruction"] == "smoke") == power, "the Group's agent line as %s", r.role)
		p.tool(a, "groups_delete", map[string]any{"id": g})
	}
	// policies_list id answers a Policy a role is shown, and none it is not.
	policy := func(id string) map[string]any {
		rows := firstListOf(p.tool(a, "policies_list", map[string]any{"id": id})["policies"])
		if len(rows) != 1 {
			return nil
		}
		return rows[0].(map[string]any)
	}
	shown := func() {
		got := policy(r.p1)
		p.must(got != nil && got["name"] == "smoke-p1-"+r.tag, "policies_list id P1 answers %v", got)
	}
	if !admin {
		steps := []func(){group, shown,
			func() { p.must(policy(r.p2) == nil, "policies_list id P2 answers it below Admin") },
		}
		for _, c := range []struct {
			tool string
			args map[string]any
		}{
			{"segments_create", map[string]any{"name": name}},
			{"segments_update", map[string]any{"id": r.segA, "name": name}},
			{"segments_delete", map[string]any{"id": r.segB}},
			{"policies_create", map[string]any{"name": name}},
			{"policies_update", map[string]any{"id": r.p1, "description": "refused"}},
			{"policies_delete", map[string]any{"id": r.p2}},
		} {
			steps = append(steps, func() { p.toolNo(a, notYours, c.tool, c.args) })
		}
		together(steps...)
		together(
			func() {
				p.must(fmt.Sprint(p.ok(r.owner, 200, "GET", "/api/policies?name="+name, nil)["total"]) == "0", "a refused Policy was made")
			},
			func() { p.must(p.one(r.owner, "policies", r.p1)["description"] != "refused", "P1 changed") },
		)
		return p.err()
	}
	together(group, shown,
		func() {
			seg := fmt.Sprint(p.tool(a, "segments_create", map[string]any{"name": name})["id"])
			p.tool(a, "segments_update", map[string]any{"id": seg, "description": "smoke"})
			p.must(p.one(r.owner, "segments", seg)["description"] == "smoke", "the Segment's description did not change")
			p.toolNo(a, "Segment is in use by Devices.", "segments_delete", map[string]any{"id": r.segB})
			p.tool(a, "segments_delete", map[string]any{"id": seg})
		},
		func() {
			// Every level on both audiences, read back with get as it was sent.
			id := fmt.Sprint(p.tool(a, "policies_create", map[string]any{"name": name})["id"])
			sent := map[string]any{
				"id": id, "description": "smoke",
				"person_connect": "prompt", "agent_connect": "prompt", "person_commands": "allow", "agent_commands": "off",
				"person_screen_view": "allow", "person_screen_control": "allow", "agent_screen_view": "allow", "agent_screen_control": "prompt",
				"person_files": "allow", "person_elevate": "prompt", "agent_elevate": "allow",
			}
			p.tool(a, "policies_update", sent)
			read := policy(id)
			for k, v := range sent {
				p.must(read != nil && fmt.Sprint(read[k]) == fmt.Sprint(v), "policies_list %s is %v, sent %v", k, read[k], v)
			}
			p.toolNo(a, "Policy is in use by Devices.", "policies_delete", map[string]any{"id": r.p1})
			p.tool(a, "policies_delete", map[string]any{"id": id})
		},
	)
	return p.err()
}

// ---- the settings, the people and the keys ----

func (r *rolesRun) settingsAndPeople() error {
	p := &probe{}
	k, a := r.key, r.agent
	admin := !r.below("admin")
	owner := "/api/members/" + r.s.userID
	self := "/api/members/" + r.s.subjectID
	spareRoute, spareTool := r.nextSpare(), r.nextSpare()
	ownerWords := notYours
	if admin {
		ownerWords = "Insufficient permissions."
	}
	// Settings: an admin's, through the route and the tool, put back after.
	settings := func() {
		st, err := settingsRow(r.s)
		if err != nil {
			p.add(err)
			return
		}
		limit := personalLimit(st)
		own := func(limit int) map[string]any {
			on, _ := st["personal_devices"].(map[string]any)
			return map[string]any{"enabled": on["enabled"], "limit": limit}
		}
		p.gate(k, admin, 204, "PATCH", "/api/settings/personal_devices", map[string]any{"value": own(limit + 1)})
		p.toolGate(a, admin, "settings_update", map[string]any{"key": "personal_devices", "value": own(limit + 2)})
		after, _ := settingsRow(r.s)
		want := limit
		if admin {
			want = limit + 2
			p.ok(r.owner, 204, "PATCH", "/api/settings/personal_devices", map[string]any{"value": own(limit)})
		}
		p.must(personalLimit(after) == want, "personal_devices is %v as %s", after["personal_devices"], r.role)
		got := flatSettings(p.tool(a, "settings_list", map[string]any{}))
		p.must(fmt.Sprint(got["retention_days"]) == fmt.Sprint(st["retention_days"]), "settings get answers retention_days %v", got["retention_days"])
	}
	// API keys: every member's own, whatever the role, Connections of kind
	// api_key, listed and revoked as any is; and never made over MCP.
	keys := func() {
		made := p.ok(k, 201, "POST", "/api/sessions", map[string]any{"kind": "api_key", "name": "smoke-" + r.role + "-" + r.tag})
		if made != nil {
			id := fmt.Sprint(made["id"])
			for _, row := range firstList(p.ok(k, 200, "GET", "/api/sessions?kind=api_key&limit=200&user_id=me", nil)) {
				p.must(fmt.Sprint(row.(map[string]any)["user_id"]) == r.s.subjectID, "the subject's key list holds another's key")
			}
			listed := p.tool(a, "sessions_list", map[string]any{"user_id": "me", "kind": "api_key", "revoked_at": "", "limit": 200})
			p.must(slices.Contains(idsOf(listed["sessions"], "id"), id), "connection list kind api_key does not show the key made")
			p.tool(a, "sessions_delete", map[string]any{"id": id})
			p.no(caller{who: "the revoked key", bearer: fmt.Sprint(made["key"])}, 401, "Session expired or revoked.", "GET", "/api/devices?limit=1", nil)
		}
	}
	steps := []func(){settings, keys,
		// Every role reads every member, with who they are, and the Segments
		// the role is shown.
		func() {
			list := p.tool(a, "members_list", map[string]any{})
			for _, raw := range firstListOf(list["members"]) {
				m := raw.(map[string]any)
				p.must(m["email"] != nil && m["first_name"] != nil && m["last_name"] != nil, "member list row %v has no email, first_name or last_name", m["user_id"])
				if m["user_id"] == r.s.subjectID {
					p.must(slices.Equal(toStrings(m["segment_ids"]), []string{r.segA}), "the subject's segment_ids read %v", m["segment_ids"])
				}
			}
		},
		// Connections: their own every role revokes, by the route and the tool;
		// the owner's nobody but the owner.
		func() {
			p.ok(k, 204, "DELETE", "/api/sessions/"+r.s.seed.id[spareRoute], nil)
			p.no(caller{who: spareRoute, bearer: r.s.seed.token[spareRoute]}, 401, "Session expired or revoked.", "GET", "/api/groups?limit=1", nil)
		},
		func() {
			p.tool(a, "sessions_delete", map[string]any{"id": r.s.seed.id[spareTool]})
			p.no(caller{who: spareTool, bearer: r.s.seed.token[spareTool]}, 401, "Session expired or revoked.", "GET", "/api/groups?limit=1", nil)
		},
		func() { p.no(k, 403, ownerWords, "DELETE", "/api/sessions/"+r.s.seed.id["owner-spare"], nil) },
		func() {
			p.toolNo(a, ownerWords, "sessions_delete", map[string]any{"id": r.s.seed.id["owner-spare"]})
		},
		func() {
			mine := p.tool(a, "sessions_list", map[string]any{"user_id": "me"})
			p.must(slices.Contains(idsOf(mine["sessions"], "id"), r.s.seed.id["subject-key"]), "connection list mine does not hold the key's own Connection")
		},
		func() {
			// Every role's list; below Admin, its own alone.
			all := p.tool(a, "sessions_list", map[string]any{})
			if !admin {
				for _, raw := range firstListOf(all["sessions"]) {
					p.must(raw.(map[string]any)["user_id"] == r.s.subjectID, "connection list below Admin holds a Connection of %v", raw.(map[string]any)["user_id"])
				}
			}
		},
	}
	// Members: an admin's, and never the owner's membership.
	no := func(status int, words, method, path string, body any) func() {
		return func() { p.no(k, status, words, method, path, body) }
	}
	toolNo := func(words, tool string, args map[string]any) func() {
		return func() { p.toolNo(a, words, tool, args) }
	}
	if admin {
		const fixed = "Cannot change the owner except by transfer."
		steps = append(steps,
			no(403, fixed, "PATCH", owner, map[string]any{"role": "operator"}),
			no(403, fixed, "DELETE", owner, nil),
			no(403, ownMembership, "PATCH", self, map[string]any{"disabled": true}),
			no(403, ownMembership, "PATCH", self, map[string]any{"role": "admin", "disabled": false}),
			no(400, "role must be one of limited, operator, power or admin.", "POST", "/api/members", map[string]any{"email": *subject, "role": "owner"}),
			toolNo(fixed, "members_update", map[string]any{"id": r.s.userID, "role": "operator"}),
			toolNo(ownMembership, "members_update", map[string]any{"id": r.s.subjectID, "disabled": true}),
			toolNo(ownMembership, "members_update", map[string]any{"id": r.s.subjectID, "role": "admin", "disabled": false}),
		)
	} else {
		steps = append(steps,
			no(403, notYours, "POST", "/api/members", map[string]any{"email": *subject, "role": "operator"}),
			no(403, notYours, "DELETE", owner+"/totp", nil),
			no(403, notYours, "DELETE", owner+"/sessions", nil),
			no(403, notYours, "PATCH", self, map[string]any{"role": "admin"}),
			no(403, notYours, "PATCH", owner, map[string]any{"disabled": true}),
			no(403, notYours, "DELETE", owner, nil),
			no(403, notYours, "POST", "/api/members/"+r.s.subjectID+"/segments/"+r.segB, nil),
			no(403, notYours, "DELETE", "/api/members/"+r.s.subjectID+"/segments/"+r.segA, nil),
			no(403, notYours, "POST", "/api/members/"+r.s.subjectID+"/policies/"+r.p2, nil),
			toolNo(notYours, "members_create", map[string]any{"email": *subject, "role": "operator"}),
			toolNo(notYours, "members_update", map[string]any{"id": r.s.subjectID, "role": "admin"}),
			toolNo(notYours, "members_delete", map[string]any{"id": r.s.userID}),
		)
	}
	together(steps...)
	// Nothing reached the owner, and the subject's role is the one it was given.
	p.must(p.role(r.owner, r.s.subjectID) == r.role, "the subject's role reads otherwise")
	p.must(p.role(r.owner, r.s.userID) == "owner", "the owner is no longer the owner")
	p.ok(r.owner, 200, "GET", "/api/members?user_id=me", nil)
	return p.err()
}

// ownMembership is the refusal of a change over a membership made to your own.
const ownMembership = "Cannot change your own membership here."

// adminOnly is what an admin does to themselves and the refusals kept for the
// owner.
func (r *rolesRun) adminOnly() error {
	p := &probe{}
	k, a := r.key, r.agent
	// Assigning Segments: one more and back, through the route and the tool.
	p.ok(k, 201, "POST", "/api/members/"+r.s.subjectID+"/segments/"+r.segB, nil)
	p.ok(k, 204, "DELETE", "/api/members/"+r.s.subjectID+"/segments/"+r.segB, nil)
	p.no(k, 404, "Segment membership not found.", "DELETE", "/api/members/"+r.s.subjectID+"/segments/"+r.segB, nil)
	p.tool(a, "members_update", map[string]any{"id": r.s.subjectID, "segment_ids": []any{r.segA, r.segB}})
	segs := p.given(r.owner, r.s.subjectID, "segment_ids")
	p.must(len(segs) == 2, "segment_ids set to two reads %v", segs)
	p.tool(a, "members_update", map[string]any{"id": r.s.subjectID, "segment_ids": []any{r.segA}})
	// Policies the same way, for any role, and kept through a change of role.
	p.ok(k, 201, "POST", "/api/members/"+r.s.subjectID+"/policies/"+r.p2, nil)
	p.ok(k, 204, "DELETE", "/api/members/"+r.s.subjectID+"/policies/"+r.p2, nil)
	p.no(k, 404, "Policy membership not found.", "DELETE", "/api/members/"+r.s.subjectID+"/policies/"+r.p2, nil)
	left := p.given(r.owner, r.s.subjectID, "policy_ids")
	p.must(slices.Equal(left, []string{r.p1}), "the Policies given read %v, wanted P1 alone", left)
	// New Segments and Policies are set over a member, never on yourself.
	p.no(k, 403, ownMembership, "PATCH", "/api/members/"+r.s.subjectID, map[string]any{"new_segments": true, "new_policies": true})
	p.no(k, 403, ownMembership, "PATCH", "/api/members/me", map[string]any{"new_segments": false})
	// Nothing given to the owner is an admin's to change.
	p.no(k, 403, notYours, "POST", "/api/members/"+r.s.userID+"/segments/"+r.segB, nil)
	p.no(k, 403, notYours, "PATCH", "/api/members/"+r.s.userID, map[string]any{"new_segments": false})
	// Sign-in and transfer: the owner's.
	p.no(k, 403, notYours, "PATCH", "/api/settings/sign_in", map[string]any{"value": map[string]any{"method": "password", "sso": map[string]any{"issuer": "", "client_id": ""}}})
	p.no(k, 403, notYours, "PATCH", "/api/settings/two_factor", map[string]any{"value": map[string]any{"method": "totp"}})
	p.no(k, 403, notYours, "PATCH", "/api/members/"+r.s.subjectID, map[string]any{"role": "owner"})
	for _, f := range []string{"sign_in", "two_factor"} {
		p.toolNo(a, "Cannot change "+f+" over MCP.", "settings_update", map[string]any{"key": f, "value": map[string]any{}})
	}
	return p.err()
}

// ---- a Device ----

// device is the subject's stand-in Device, in Segment A, worked on through
// the console's route: owner_id first, which is never taken, then each field
// written and read back on its own, all at once.
func (r *rolesRun) device() error {
	p := &probe{}
	k := r.key
	power := !r.below("power")
	admin := !r.below("admin")
	m := "/api/devices/" + r.a
	// Whose a Device is, is said at Install alone: owner_id is not taken.
	p.ok(k, 204, "PATCH", m, map[string]any{"owner_id": r.s.userID})
	row := p.device(r.owner, r.a)
	p.must(row["owner_id"] == nil && row["segment_id"] == r.segA && row["policy_id"] == r.p1, "owner_id taken, it reads %v %v %v", row["owner_id"], row["segment_id"], row["policy_id"])
	together(
		// Rename and Group, every role; an id nothing has is no such record,
		// and empty clears it.
		func() {
			p.ok(k, 204, "PATCH", m, map[string]any{"name": r.nameA + "-" + r.role, "group_id": r.g})
			p.no(k, 404, "Group not found.", "PATCH", m, map[string]any{"group_id": "grp_smokenone00"})
			row := p.device(r.owner, r.a)
			p.must(row["name"] == r.nameA+"-"+r.role && row["group_id"] == r.g, "renamed and grouped it reads %v %v", row["name"], row["group_id"])
			p.ok(k, 204, "PATCH", m, map[string]any{"group_id": ""})
			p.must(p.device(r.owner, r.a)["group_id"] == nil, "an empty group_id did not clear it")
		},
		// Notes for people, every role; for agents and instructions, a Power
		// User's.
		func() {
			together(
				func() { p.ok(k, 204, "PATCH", m, map[string]any{"person_notes": "smoke " + r.role}) },
				func() { p.gate(k, power, 204, "PATCH", m, map[string]any{"agent_notes": "smoke " + r.role}) },
				func() {
					p.gate(k, power, 204, "PATCH", "/api/instructions/"+r.a, map[string]any{"person_instruction": "smoke", "agent_instruction": "smoke"})
				},
			)
			row := p.device(r.owner, r.a)
			p.must(row["person_notes"] == "smoke "+r.role, "person_notes reads %v", row["person_notes"])
			p.must((row["agent_notes"] == "smoke "+r.role) == power, "agent_notes reads %v as %s", row["agent_notes"], r.role)
			line := p.saidOn(r.owner, r.a)["agent_instruction"]
			p.must((line == "smoke") == power, "agent_instruction reads %v as %s", line, r.role)
		},
		// Segment: B only for an admin, below; one nothing has is no such
		// Segment.
		func() {
			p.no(k, 404, "Segment not found.", "PATCH", m, map[string]any{"segment_id": "seg_smokenone00"})
			if !admin {
				p.no(k, 404, "Segment not found.", "PATCH", m, map[string]any{"segment_id": r.segB})
			}
			p.must(p.device(r.owner, r.a)["segment_id"] == r.segA, "the Segment moved")
		},
		// Policy: none for an Operator, P1 alone for this Power User, any for an
		// admin, below; a made-up one is no such Policy, and empty clears it.
		func() {
			switch r.role {
			case "operator":
				p.no(k, 403, notYours, "PATCH", m, map[string]any{"policy_id": r.p1})
				p.no(k, 403, notYours, "PATCH", m, map[string]any{"policy_id": ""})
			case "power":
				p.no(k, 404, "Policy not found.", "PATCH", m, map[string]any{"policy_id": r.p2})
				p.ok(k, 204, "PATCH", m, map[string]any{"policy_id": r.p1})
			}
			if power {
				p.no(k, 404, "Policy not found.", "PATCH", m, map[string]any{"policy_id": "pol_smokenone00"})
				p.ok(k, 204, "PATCH", m, map[string]any{"policy_id": ""})
				p.must(p.device(r.owner, r.a)["policy_id"] == nil, "an empty policy_id did not clear it")
				p.ok(k, 204, "PATCH", m, map[string]any{"policy_id": r.p1})
			}
			p.must(p.device(r.owner, r.a)["policy_id"] == r.p1, "the Policy reads otherwise")
		},
		// Deleting is an admin's: refused below, and the Device is still there.
		func() {
			if !admin {
				p.no(k, 403, notYours, "DELETE", m, map[string]any{"confirm": r.nameA + "-" + r.role})
				p.device(r.owner, r.a)
			}
		},
	)
	// An admin puts it in any Segment and under any Policy, and then reaches it
	// as anybody does: in B, or under P2, neither given, it is out of reach
	// until the owner puts it back, though it is still their own Device.
	// Moved, it keeps its Policy: a Segment has none to give it.
	if admin {
		p.ok(k, 204, "PATCH", m, map[string]any{"segment_id": r.segB})
		p.must(p.device(r.owner, r.a)["policy_id"] == r.p1, "moved to B, the Policy changed")
		p.no(k, 404, "Device not found.", "PATCH", m, map[string]any{"segment_id": r.segA})
		p.ok(r.owner, 204, "PATCH", m, map[string]any{"segment_id": r.segA})
		p.ok(k, 204, "PATCH", m, map[string]any{"policy_id": r.p2})
		p.must(p.device(r.owner, r.a)["policy_id"] == r.p2, "an admin's Policy did not land")
		p.no(k, 404, "Device not found.", "PATCH", m, map[string]any{"policy_id": r.p1})
		p.ok(r.owner, 204, "PATCH", m, map[string]any{"policy_id": r.p1})
	}
	return p.err()
}

// mcpDevice is the same Device through devices_update, after connecting to
// it: every refusal the route's words, and a changed agent instruction ending
// the hold.
func (r *rolesRun) mcpDevice() error {
	p := &probe{}
	a := r.agent
	power := !r.below("power")
	admin := !r.below("admin")
	connect := func() {
		p.tool(a, "instructions_list", map[string]any{"device": r.a})
		p.tool(a, "connect", map[string]any{"device": r.a})
	}
	connect()
	um := func(args map[string]any) map[string]any {
		args["device"] = r.a
		return p.tool(a, "devices_update", args)
	}
	umNo := func(words string, args map[string]any) {
		args["device"] = r.a
		p.toolNo(a, words, "devices_update", args)
	}
	um(map[string]any{"name": r.nameA + "-mcp-" + r.role, "group_id": r.g, "person_notes": "mcp " + r.role})
	row := p.device(r.owner, r.a)
	p.must(row["name"] == r.nameA+"-mcp-"+r.role && row["group_id"] == r.g && row["person_notes"] == "mcp "+r.role, "devices_update left %v %v %v", row["name"], row["group_id"], row["person_notes"])
	if !admin {
		umNo("Segment not found.", map[string]any{"segment_id": r.segB})
	}
	if power {
		out := um(map[string]any{"agent_notes": "learned " + r.role})
		p.must(strings.Contains(fmt.Sprint(out["agent_notes"]), "learned "+r.role), "agent_notes answered %v", out["agent_notes"])
	} else {
		umNo(notYours, map[string]any{"agent_notes": "learned"})
		umNo(notYours, map[string]any{"policy_id": r.p1})
	}
	switch r.role {
	case "power":
		umNo("Policy not found.", map[string]any{"policy_id": r.p2})
		um(map[string]any{"policy_id": r.p1})
	case "admin":
		// Under P2, which they were not given, it is out of their reach.
		um(map[string]any{"policy_id": r.p2})
		umNo("Device not found.", map[string]any{"policy_id": r.p1})
		p.ok(r.owner, 204, "PATCH", "/api/devices/"+r.a, map[string]any{"policy_id": r.p1})
		connect()
	}
	if power {
		// A new agent line is new instructions: the next call that acts is
		// refused until the agent reads them and connects again.
		p.tool(a, "instructions_update", map[string]any{"id": r.a, "agent_instruction": "smoke agents " + r.role})
		args := map[string]any{"device": r.a, "person_notes": "after"}
		_, err := a.tool("devices_update", args)
		refusal, _ := err.(toolRefusal)
		p.must(strings.Contains(string(refusal), "its instructions changed") && strings.Contains(string(refusal), "Call instructions"), "after a new agent line, the next call answered %v", err)
		connect()
		um(map[string]any{"person_notes": "after"})
	}
	return p.err()
}

// archive archives the Device through the route and again over MCP, which
// changes nothing; and deletes for an admin -- this one by the route and the
// archived Device in Segment B by the tool.
func (r *rolesRun) archive() error {
	p := &probe{}
	k, a := r.key, r.agent
	m := "/api/devices/" + r.a
	p.ok(k, 204, "PATCH", m, map[string]any{"archived": true})
	p.must(p.device(r.owner, r.a)["archived_at"] != nil, "archiving did not archive")
	p.tool(a, "devices_update", map[string]any{"device": r.a, "archived": true})
	p.no(k, 409, "Device is archived.", "PATCH", m, map[string]any{"name": "smoke"})
	if r.below("admin") {
		p.no(k, 403, notYours, "DELETE", m, map[string]any{"confirm": r.deviceName()})
		p.toolNo(a, notYours, "devices_delete", map[string]any{"device": r.a})
		p.device(r.owner, r.a)
		return p.err()
	}
	p.no(k, 400, "confirm does not match the Device name.", "DELETE", m, map[string]any{"confirm": "smoke"})
	p.ok(k, 204, "DELETE", m, map[string]any{"confirm": r.deviceName()})
	// B is in Segment B under P2: out of the admin's reach until they give
	// themselves both, which an admin may.
	p.toolNo(a, "Device not found.", "devices_delete", map[string]any{"device": r.b})
	p.ok(k, 201, "POST", "/api/members/"+r.s.subjectID+"/segments/"+r.segB, nil)
	p.ok(k, 201, "POST", "/api/members/"+r.s.subjectID+"/policies/"+r.p2, nil)
	out := p.tool(a, "devices_delete", map[string]any{"device": r.b})
	p.must(out["ok"] == true, "devices_delete answered %v", out)
	p.ok(k, 204, "DELETE", "/api/members/"+r.s.subjectID+"/segments/"+r.segB, nil)
	p.ok(k, 204, "DELETE", "/api/members/"+r.s.subjectID+"/policies/"+r.p2, nil)
	for _, id := range []string{r.a, r.b} {
		got := p.ok(r.owner, 200, "GET", "/api/devices?id="+id, nil)
		p.must(fmt.Sprint(got["total"]) == "0", "%s is still listed after delete", id)
	}
	return p.err()
}

func (r *rolesRun) deviceName() string {
	row, err := deviceRow(r.s, r.a)
	if err != nil {
		return ""
	}
	return fmt.Sprint(row["name"])
}

// ---- reads over MCP ----

func (r *rolesRun) mcpReads() error {
	p := &probe{}
	a := r.agent
	admin := !r.below("admin")
	got := p.tool(a, "devices_list", map[string]any{"archived_at": "", "limit": 200})
	ids := idsOf(got["devices"], "id")
	viaAPI := idsOf(p.ok(r.key, 200, "GET", "/api/devices?archived_at=&limit=200", nil)["devices"], "id")
	p.must(slices.Equal(ids, viaAPI), "devices_list %v, the route %v", ids, viaAPI)
	p.must(slices.Contains(ids, r.a), "devices_list leaves out their own Device")
	for _, raw := range firstListOf(got["devices"]) {
		_, held := raw.(map[string]any)["person_notes"]
		p.must(!held, "devices_list carries person_notes")
	}
	segs := idsOf(p.tool(a, "segments_list", map[string]any{"limit": 200})["segments"], "id")
	p.must(slices.Contains(segs, r.segA) && slices.Contains(segs, r.segB) == admin, "segments_list %v as %s", segs, r.role)
	pols := idsOf(p.tool(a, "policies_list", map[string]any{"limit": 200})["policies"], "id")
	p.must(slices.Contains(pols, r.p1) && slices.Contains(pols, r.p2) == admin, "policies_list %v as %s", pols, r.role)
	if !admin {
		// Device B is unknown to them, whatever names it.
		for _, tool := range []string{"instructions_list", "connect", "screen_read", "chat_list", "people_list", "terminal_type"} {
			args := map[string]any{"device": r.b}
			if tool == "terminal_type" {
				args["text"] = "hostname"
			}
			p.toolNo(a, "Device not found.", tool, args)
		}
		p.toolNo(a, notYours, "audit_list", nil)
		rows := p.tool(a, "audit_list", map[string]any{"device_id": r.a})
		for _, raw := range firstListOf(rows["audit"]) {
			_, ip := raw.(map[string]any)["ip"]
			p.must(!ip, "audit_list below admin carries ip")
		}
	} else {
		mine := p.tool(a, "audit_list", map[string]any{"connection_id": r.s.seed.id["subject-key"], "limit": 50})
		for _, raw := range firstListOf(mine["audit"]) {
			p.must(raw.(map[string]any)["connection_id"] == r.s.seed.id["subject-key"], "audit_list connection_id let another Connection's row through")
		}
	}
	return p.err()
}

// ---- resolving ids ----

func (r *rolesRun) resolved() error {
	p := &probe{}
	k := r.key
	admin := !r.below("admin")
	// The owner writes on the Device, so its trail has a row of somebody else's.
	p.ok(r.owner, 204, "PATCH", "/api/devices/"+r.a, map[string]any{"person_notes": "owner"})
	for _, raw := range firstList(p.ok(k, 200, "GET", "/api/join-codes?resolve=true&limit=200", nil)) {
		c := raw.(map[string]any)
		if c["segment_id"] != r.segB {
			continue
		}
		// Below admin a permanent code for a Segment the member is not in is
		// not listed at all.
		p.must(admin, "a permanent code for B is listed to a member not in B")
		if admin {
			p.must(c["segment"] != nil && c["policy"] != nil, "an admin's code for B has segment %v, policy %v", c["segment"], c["policy"])
		}
	}
	rows := firstList(p.ok(k, 200, "GET", "/api/audit?resolve=true&limit=50&device_id="+r.a, nil))
	own, others := 0, 0
	for _, raw := range rows {
		row := raw.(map[string]any)
		mine := row["connection_id"] == r.s.seed.id["subject-key"] || row["connection_id"] == r.s.seed.id["subject-agent"]
		if mine {
			own++
			p.must(row["connection"] != nil, "the subject's own row has no connection")
		} else if row["connection_id"] != nil {
			others++
			p.must((row["connection"] != nil) == admin, "another's row resolved connection %v as %s", row["connection"], r.role)
		}
		p.must(row["device"] != nil, "a row has no device")
	}
	p.must(own > 0 && others > 0, "the trail has %d own and %d others' rows on the Device", own, others)
	ms := firstList(p.ok(k, 200, "GET", "/api/devices?resolve=true&id="+r.a, nil))
	if p.must(len(ms) == 1, "devices?id resolved %d", len(ms)) {
		m := ms[0].(map[string]any)
		p.must(m["policy"] != nil && m["segment"] != nil, "the Device resolved policy %v segment %v", m["policy"], m["segment"])
	}
	p.no(k, 400, "resolve must be true or omitted.", "GET", "/api/members?resolve=1", nil)
	me := ownRow(p.ok(caller{who: "owner", cookie: r.owner.cookie}, 200, "GET", "/api/members?user_id=me&resolve=true", nil))
	p.must(me["role"] == "owner", "/api/members?user_id=me&resolve=true reads role %v", me["role"])
	return p.err()
}

// noSegments takes Segment A away: given none, no Segment is listed and no
// Device in one is reached, A's own included. A is given back after.
func (r *rolesRun) noSegments() error {
	p := &probe{}
	p.ok(r.owner, 204, "DELETE", "/api/members/"+r.s.subjectID+"/segments/"+r.segA, nil)
	segs := idsOf(p.ok(r.key, 200, "GET", "/api/segments?limit=200", nil)["segments"], "id")
	p.must(len(segs) == 0, "given none, Segments listed %v", segs)
	got := p.ok(r.key, 200, "GET", "/api/devices?id="+r.a, nil)
	p.must(fmt.Sprint(got["total"]) == "0", "given none, Device A in Segment A is still reached")
	p.ok(r.owner, 201, "POST", "/api/members/"+r.s.subjectID+"/segments/"+r.segA, nil)
	got = p.ok(r.key, 200, "GET", "/api/devices?id="+r.a, nil)
	p.must(fmt.Sprint(got["total"]) == "1", "given A again, Device A is not reached")
	return p.err()
}

// demote makes the Admin an Operator while the key is in use: the next call
// it makes is held to the new role.
func (r *rolesRun) demote() error {
	p := &probe{}
	p.ok(r.key, 200, "GET", "/api/sessions?limit=1", nil)
	p.ok(r.owner, 204, "PATCH", "/api/members/"+r.s.subjectID, map[string]any{"role": "operator"})
	r.role = "operator"
	p.no(r.key, 403, notYours, "GET", "/api/audit?limit=1", nil)
	p.no(r.key, 403, notYours, "POST", "/api/segments", map[string]any{"name": "smoke-demoted", "policy_id": r.p1})
	for _, raw := range firstList(p.ok(r.key, 200, "GET", "/api/sessions?limit=200", nil)) {
		p.must(raw.(map[string]any)["user_id"] == r.s.subjectID, "a demoted key lists a Connection of %v", raw.(map[string]any)["user_id"])
	}
	return p.err()
}

// trailShape reads every row the subject's agent left: the agent endpoint,
// and the tool and its argument names, nothing that was written in them.
func (r *rolesRun) trailShape() error {
	time.Sleep(time.Second)
	got, err := r.owner.want(200, "GET", fmt.Sprintf("/api/audit?connection_id=%s&limit=200", r.s.seed.id["subject-agent"]), nil)
	if err != nil {
		return err
	}
	rows := firstList(got)
	if len(rows) == 0 {
		return errors.New("the subject's agent left no row")
	}
	named := regexp.MustCompile(`^[a-z_]{1,40}$`)
	for _, raw := range rows {
		row := raw.(map[string]any)
		text := fmt.Sprint(row["payload"])
		var payload map[string]any
		if row["path"] != mcpPath() || json.Unmarshal([]byte(text), &payload) != nil || len(payload) != 2 {
			return fmt.Errorf("a row on %v: %.200s", row["path"], text)
		}
		if !named.MatchString(fmt.Sprint(payload["tool"])) {
			return fmt.Errorf("a row's tool is %v", payload["tool"])
		}
		for _, arg := range toStrings(payload["arguments"]) {
			if !named.MatchString(arg) {
				return fmt.Errorf("a row's argument is %q", arg)
			}
		}
		if strings.Contains(text, "smoke") || strings.Contains(text, "learned") {
			return fmt.Errorf("a row keeps what was written: %.200s", text)
		}
	}
	return nil
}

// limited makes the Operator Limited. They reach what every role reaches -- a
// Device whose Segment and Policy they were given, their own no different --
// and the Devices listed for them whatever their Policy; read the Device with
// its Policy and Segment beside it, and change nothing, by the route or over
// MCP.
// Made an Operator again, their listed Devices go with the role.
func (r *rolesRun) limited() error {
	p := &probe{}
	s := r.s
	k, a := r.key, r.agent
	member := "/api/members/" + s.subjectID
	given := "/api/members/" + s.subjectID + "/devices/" + r.a
	if err := r.resetDevices(false); err != nil {
		return err
	}
	if _, err := r.owner.want(204, "PATCH", member, map[string]any{"role": "limited"}); err != nil {
		return err
	}
	r.role = "limited"
	reached := func(id string) bool {
		return fmt.Sprint(p.ok(k, 200, "GET", "/api/devices?id="+id, nil)["total"]) == "1"
	}
	// Their own Device, in Segment A under P1, which they are still given:
	// reached by the same rule as every role. Segment A taken away: not, their
	// own or not.
	p.must(reached(r.a), "Limited does not reach their own Device in Segment A under P1")
	p.ok(r.owner, 204, "DELETE", "/api/members/"+s.subjectID+"/segments/"+r.segA, nil)
	p.must(!reached(r.a), "Limited reaches A with Segment A taken away")
	// Assigned: reached, alone, whatever its Policy, with its Policy and
	// Segment beside it, and its own Audit read.
	p.ok(r.owner, 201, "POST", given, nil)
	if _, err := sqlAll(fmt.Sprintf("UPDATE devices SET policy_id=%s WHERE id=%s", quote(r.p2), quote(r.a))); err != nil {
		return err
	}
	ids := idsOf(p.ok(k, 200, "GET", "/api/devices?limit=200", nil)["devices"], "id")
	p.must(slices.Equal(ids, []string{r.a}), "Limited lists %v, wanted A alone", ids)
	if one := firstList(p.ok(k, 200, "GET", "/api/devices?resolve=true&id="+r.a, nil)); p.must(len(one) == 1, "devices?id=A answered %d rows", len(one)) {
		m := one[0].(map[string]any)
		p.must(m["policy"] != nil && m["segment"] != nil, "A's Policy %v and Segment %v are not read beside it", m["policy"], m["segment"])
	}
	p.ok(k, 200, "GET", "/api/audit?limit=1&device_id="+r.a, nil)
	// Nothing is theirs to change, and no list but the Devices theirs to read.
	no := func(method, path string, body any) func() {
		return func() { p.no(k, 403, notYours, method, path, body) }
	}
	together(
		no("PATCH", "/api/devices/"+r.a, map[string]any{"name": "smoke"}),
		no("PATCH", "/api/devices/"+r.a, map[string]any{"archived": true}),
		no("POST", "/api/join-codes", map[string]any{"segment_id": r.segA, "policy_id": r.p1}),
		no("POST", "/api/groups", map[string]any{"name": "smoke-limited-" + r.tag}),
		no("GET", "/api/join-codes", nil),
		no("GET", "/api/segments", nil),
		no("GET", "/api/groups", nil),
		no("GET", "/api/policies", nil),
	)
	// Every list is open to every role, scoped by it: the members list is
	// their own row alone.
	own := idsOf(p.ok(k, 200, "GET", "/api/members?limit=200", nil)["members"], "user_id")
	p.must(slices.Equal(own, []string{s.subjectID}), "Limited lists the members %v", own)
	// Over MCP, the same answers: connected to A, nothing written on it.
	got := idsOf(p.tool(a, "devices_list", map[string]any{"limit": 200})["devices"], "id")
	p.must(slices.Equal(got, []string{r.a}), "devices_list as Limited %v, wanted A alone", got)
	p.toolNo(a, notYours, "segments_list", nil)
	p.toolNo(a, notYours, "policies_list", nil)
	p.tool(a, "instructions_list", map[string]any{"device": r.a})
	p.tool(a, "connect", map[string]any{"device": r.a})
	p.toolNo(a, notYours, "devices_update", map[string]any{"device": r.a, "name": "smoke"})
	// Taken away: not reached.
	p.ok(r.owner, 204, "DELETE", given, nil)
	p.must(!reached(r.a), "Limited still reaches A once it was taken away")
	// Assigned again, then made an Operator: what was given stays with the
	// member, whatever the role. Then A, Segment A and P1 as before.
	p.ok(r.owner, 201, "POST", given, nil)
	if _, err := r.owner.want(204, "PATCH", member, map[string]any{"role": "operator"}); err != nil {
		p.add(err)
		return p.err()
	}
	r.role = "operator"
	left := p.given(r.owner, s.subjectID, "device_ids")
	p.must(len(left) == 1, "an Operator keeps %v assigned Devices, wanted 1", left)
	p.ok(r.owner, 204, "DELETE", given, nil)
	p.ok(r.owner, 201, "POST", "/api/members/"+s.subjectID+"/segments/"+r.segA, nil)
	if _, err := sqlAll(fmt.Sprintf("UPDATE devices SET policy_id=%s WHERE id=%s", quote(r.p1), quote(r.a))); err != nil {
		p.add(err)
	}
	return p.err()
}

// frame gives the Operator a time frame and walks them out of it either way.
// Outside it they are refused in its own words, by the route and at the MCP
// endpoint, and nothing is revoked: cleared, the same key and token work at
// once. An Admin has none, and a promotion takes one away.
func (r *rolesRun) frame() error {
	p := &probe{}
	s := r.s
	k, a := r.key, r.agent
	member := "/api/members/" + s.subjectID
	now := time.Now().Unix()
	membership := func() map[string]any {
		rows := firstList(p.ok(r.owner, 200, "GET", "/api/members?user_id="+s.subjectID, nil))
		if len(rows) != 1 {
			p.add(fmt.Errorf("the subject's membership is %d rows", len(rows)))
			return map[string]any{}
		}
		return rows[0].(map[string]any)
	}
	listDevices := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "devices_list", "arguments": map[string]any{"limit": 1}}}
	// Ended a minute ago.
	p.ok(r.owner, 204, "PATCH", member, map[string]any{"active_until": now - 60})
	p.must(toFloat(membership()["active_until"]) == float64(now-60), "active_until reads %v", membership()["active_until"])
	p.no(k, 403, "Account access expired.", "GET", "/api/devices?limit=1", nil)
	p.no(a, 403, "Account access expired.", "POST", mcpPath(), listDevices)
	// Starting in an hour: refused with the start, to the minute, in UTC.
	start := now + 3600
	p.ok(r.owner, 204, "PATCH", member, map[string]any{"active_from": start, "active_until": nil})
	starts := "Account access starts " + time.Unix(start, 0).UTC().Format("2006-01-02 15:04") + " UTC."
	p.no(k, 403, starts, "GET", "/api/devices?limit=1", nil)
	p.no(a, 403, starts, "POST", mcpPath(), listDevices)
	p.no(r.owner, 400, "active_until must be after active_from.", "PATCH", member, map[string]any{"active_until": start - 60})
	p.no(r.owner, 400, "active_from must be a Unix timestamp in seconds or null.", "PATCH", member, map[string]any{"active_from": "tomorrow"})
	// Cleared: the same key and token work again, since nothing was revoked.
	p.ok(r.owner, 204, "PATCH", member, map[string]any{"active_from": nil})
	p.ok(k, 200, "GET", "/api/devices?limit=1", nil)
	p.tool(a, "devices_list", map[string]any{"limit": 1})
	// One decision a request; an Admin has no frame, and a promotion takes one
	// away.
	p.no(r.owner, 400, "Send exactly one of role, disabled, active_from and active_until or new_segments and new_policies.", "PATCH", member, map[string]any{"role": "power", "active_until": now + 86400})
	p.ok(r.owner, 204, "PATCH", member, map[string]any{"active_until": now + 86400})
	p.ok(r.owner, 204, "PATCH", member, map[string]any{"role": "admin"})
	r.role = "admin"
	promoted := membership()
	p.must(promoted["active_from"] == nil && promoted["active_until"] == nil, "promoted to Admin, the frame is %v to %v", promoted["active_from"], promoted["active_until"])
	p.no(r.owner, 409, "active_from and active_until requires a role below admin.", "PATCH", member, map[string]any{"active_until": now + 86400})
	p.ok(r.owner, 204, "PATCH", member, map[string]any{"role": "operator"})
	r.role = "operator"
	return p.err()
}

func (r *rolesRun) nextSpare() string {
	r.spare++
	return fmt.Sprintf("subject-spare-%d", r.spare)
}

// teardown puts the subject back as it was and deletes every record the run
// made, whatever failed before it. The subject is touched only if the run got
// as far as changing it.
func (r *rolesRun) teardown() error {
	p := &probe{}
	s := r.s
	subjectBack := func() {
		if !r.holding {
			return
		}
		member := "/api/members/" + s.subjectID
		// A time frame or listed Devices a failed check left behind go first:
		// the subject had neither when it was found.
		_, err := sqlAll(fmt.Sprintf(`UPDATE users SET active_from=NULL,active_until=NULL WHERE id=%[1]s;
			DELETE FROM device_memberships WHERE user_id=%[1]s`, quote(s.subjectID)))
		p.add(err)
		p.ok(r.owner, 204, "PATCH", member, map[string]any{"role": r.was.role})
		have := p.given(r.owner, s.subjectID, "segment_ids")
		var steps []func()
		for _, seg := range have {
			if !slices.Contains(r.was.segments, seg) {
				// Gone already when the run deleted its Segment at the same moment.
				steps = append(steps, func() {
					if _, status, err := r.owner.call("DELETE", "/api/members/"+s.subjectID+"/segments/"+seg, nil); err != nil || (status != 204 && status != 404) {
						p.add(fmt.Errorf("taking Segment %s off the subject answered %d: %v", seg, status, err))
					}
				})
			}
		}
		// One the subject was given that another suite deleted since is gone,
		// and is not put back or looked for.
		var goneMu sync.Mutex
		var gone []string
		back := func(path, id string) func() {
			return func() {
				_, status, err := r.owner.call("POST", "/api/members/"+s.subjectID+path, nil)
				switch {
				case err == nil && status == 404:
					goneMu.Lock()
					gone = append(gone, id)
					goneMu.Unlock()
				case err != nil || status != 201:
					p.add(fmt.Errorf("giving %s back to the subject answered %d: %v", id, status, err))
				}
			}
		}
		for _, seg := range r.was.segments {
			if !slices.Contains(have, seg) {
				steps = append(steps, back("/segments/"+seg, seg))
			}
		}
		held := p.given(r.owner, s.subjectID, "policy_ids")
		for _, pol := range held {
			if !slices.Contains(r.was.policies, pol) {
				// Gone already when the run deleted its Policy at the same moment.
				steps = append(steps, func() {
					if _, status, err := r.owner.call("DELETE", "/api/members/"+s.subjectID+"/policies/"+pol, nil); err != nil || (status != 204 && status != 404) {
						p.add(fmt.Errorf("taking Policy %s off the subject answered %d: %v", pol, status, err))
					}
				})
			}
		}
		for _, pol := range r.was.policies {
			if !slices.Contains(held, pol) {
				steps = append(steps, back("/policies/"+pol, pol))
			}
		}
		steps = append(steps, func() {
			p.ok(r.owner, 204, "PATCH", member, map[string]any{"new_segments": r.was.newSegments, "new_policies": r.was.newPolicies})
		})
		together(steps...)
		// Read back: the subject is as it was found.
		if role := p.role(r.owner, s.subjectID); role != r.was.role {
			p.must(false, "the subject's role is %s, was %s", role, r.was.role)
		}
		left := func(ids []string) []string {
			return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return slices.Contains(gone, id) })
		}
		segs := p.given(r.owner, s.subjectID, "segment_ids")
		p.must(slices.Equal(segs, left(r.was.segments)), "the subject's Segments are %v, were %v", segs, left(r.was.segments))
		pols := p.given(r.owner, s.subjectID, "policy_ids")
		p.must(slices.Equal(pols, left(r.was.policies)), "the subject's Policies are %v, were %v", pols, left(r.was.policies))
	}
	records := func() {
		// Codes and Devices first: they hold their Segments and Policies. A
		// temporary code is its issuer's to cancel, the owner's or the subject's.
		r.codesMu.Lock()
		codes := append([]string(nil), r.madeCodes...)
		r.codesMu.Unlock()
		var steps []func()
		for _, code := range codes {
			steps = append(steps, func() {
				if _, status, _ := r.owner.call("DELETE", "/api/join-codes/"+code, nil); status == 404 {
					r.key.call("DELETE", "/api/join-codes/"+code, nil)
				}
			})
		}
		for _, id := range []string{r.a, r.b} {
			steps = append(steps, func() {
				if row, err := deviceRow(s, id); err == nil {
					p.ok(r.owner, 204, "DELETE", "/api/devices/"+id, map[string]any{"confirm": row["name"]})
				}
			})
		}
		together(steps...)
		gone := func(list, id string) func() {
			return func() {
				if id != "" {
					p.ok(r.owner, 204, "DELETE", "/api/"+list+"/"+id, nil)
				}
			}
		}
		together(gone("segments", r.segA), gone("segments", r.segB), gone("groups", r.g))
		together(gone("policies", r.p1), gone("policies", r.p2))
	}
	together(subjectBack, records)
	return p.err()
}

// ---- probe: many expectations, one verdict ----

// probe collects what went wrong over many requests, so one check reports
// every row it covers rather than stopping at the first.
type probe struct {
	mu       sync.Mutex
	problems []string
}

func (p *probe) add(err error) {
	if err != nil {
		p.mu.Lock()
		p.problems = append(p.problems, err.Error())
		p.mu.Unlock()
	}
}

// must notes a problem when ok is false, and answers ok.
func (p *probe) must(ok bool, format string, a ...any) bool {
	if !ok {
		p.add(fmt.Errorf(format, a...))
	}
	return ok
}

func (p *probe) err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.problems) == 0 {
		return nil
	}
	return fmt.Errorf("%d wrong: %s", len(p.problems), strings.Join(first(p.problems, 6), "; "))
}

// ok is a request that must answer status; it answers the body, or nil.
func (p *probe) ok(c caller, status int, method, path string, body any) map[string]any {
	out, err := c.want(status, method, path, body)
	p.add(err)
	if err != nil {
		return nil
	}
	return out
}

// no is a request that must be refused with this status and these words.
func (p *probe) no(c caller, status int, words, method, path string, body any) {
	p.add(c.refused(status, words, method, path, body))
}

// gate is a request the role may make or not: allowed, it must answer status;
// not, it is refused 403 "Insufficient permissions.".
func (p *probe) gate(c caller, allowed bool, status int, method, path string, body any) map[string]any {
	if allowed {
		return p.ok(c, status, method, path, body)
	}
	p.no(c, 403, notYours, method, path, body)
	return nil
}

func (p *probe) tool(c caller, name string, args map[string]any) map[string]any {
	out, err := c.toolDone(name, args)
	p.add(err)
	if out == nil {
		return map[string]any{}
	}
	return out
}

func (p *probe) toolNo(c caller, words, name string, args map[string]any) {
	p.add(c.toolRefused(words, name, args))
}

// toolGate is a tool call the role may make or not: refused "Insufficient
// permissions." when not.
func (p *probe) toolGate(c caller, allowed bool, name string, args map[string]any) map[string]any {
	if allowed {
		return p.tool(c, name, args)
	}
	p.toolNo(c, notYours, name, args)
	return nil
}

// one is a record read by id through its list, as this caller sees it.
func (p *probe) one(c caller, list, id string) map[string]any {
	rows := firstList(p.ok(c, 200, "GET", "/api/"+list+"?id="+id, nil))
	if len(rows) != 1 {
		p.add(fmt.Errorf("%s %s is not listed", list, id))
		return map[string]any{}
	}
	return rows[0].(map[string]any)
}

func (p *probe) device(c caller, id string) map[string]any { return p.one(c, "devices", id) }

// said is the instructions on the record id, as c reads them in the list.
func (p *probe) said(c caller, id string) map[string]any {
	return p.saidIn(c, "/api/instructions", id)
}

// saidOn is the Device id's own instructions, as c reads them.
func (p *probe) saidOn(c caller, id string) map[string]any {
	return p.saidIn(c, "/api/instructions?device_id="+id, id)
}

func (p *probe) saidIn(c caller, path, id string) map[string]any {
	for _, x := range firstList(p.ok(c, 200, "GET", path, nil)) {
		if row := x.(map[string]any); row["id"] == id {
			return row
		}
	}
	p.add(fmt.Errorf("%s answers nothing on %s", path, id))
	return map[string]any{}
}

// role is a member's role as the members list reads it.
func (p *probe) role(c caller, userID string) string {
	rows := firstList(p.ok(c, 200, "GET", "/api/members?user_id="+userID, nil))
	if len(rows) != 1 {
		return ""
	}
	return fmt.Sprint(rows[0].(map[string]any)["role"])
}

// firstList is the one list in a list answer.
// given is the ids of field, segment_ids, policy_ids or device_ids, on the
// member's own row as c reads it.
func (p *probe) given(c caller, userID, field string) []string {
	rows := firstList(p.ok(c, 200, "GET", "/api/members?user_id="+userID, nil))
	if len(rows) != 1 {
		p.add(fmt.Errorf("members?user_id=%s answered %d rows", userID, len(rows)))
		return nil
	}
	got := toStrings(rows[0].(map[string]any)[field])
	slices.Sort(got)
	return got
}

func firstList(out map[string]any) []any {
	for k, v := range out {
		if l, ok := v.([]any); ok && k != "total" {
			return l
		}
	}
	return nil
}

func firstListOf(v any) []any {
	l, _ := v.([]any)
	return l
}

func toStrings(v any) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			out = append(out, fmt.Sprint(e))
		}
	case []string:
		out = x
	}
	return out
}
