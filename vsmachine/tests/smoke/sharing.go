package main

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// sharing walks an invite through the reach it gives and the ways it ends, as
// far as the fast tier can. No channel opens here, so asking for an invite is
// refused, "Invites requires an open channel.", and the invites are written into the database as
// the Connect page's Invite leaves them, with the owner's own Connection as
// their host. The subject, an Operator, is not let into Segment B, where the
// stand-in Device is put.
//
//   - A member's open invite reaches the Device, by the route and over MCP,
//     marked shared_by with the host, and out of the list of what they reach
//     for good. It is onto the computer, not into the record: a rename is not
//     there to them. They invite nobody in turn, from a browser or a key.
//   - Remove is the host's, not the invitee's, and ends the reach at once.
//   - A guest link is joined at its invite for a guest Connection in its own
//     cookie, which reads its own Device and invite through the lists and is
//     refused by every other console route.
//     It opens once: the browser that opened it is let back, and any other
//     reads "Invite expired or used.". Removed, the link and the Connection both
//     read "Invite expired or used.".
func (r *rolesRun) sharing() error {
	p := &probe{}
	s := r.s
	k, a := r.key, r.agent
	if err := r.resetDevices(false); err != nil {
		return err
	}
	now := time.Now().Unix()
	member, guest := "inv_smk"+lower(9), "inv_smk"+lower(9)
	browserID, browserToken := "ses_smokesubjectbrowser"+r.tag, random()
	guestToken := random()
	// The Device into Segment B, the subject's own browser Session, and the
	// two invites' rows, all at once; taken away again at the end, pass or fail.
	_, err := sqlAll(strings.Join([]string{
		fmt.Sprintf("UPDATE devices SET owner_id=NULL,segment_id=%s WHERE id=%s", quote(r.segB), quote(r.a)),
		fmt.Sprintf(`INSERT INTO sessions (id,user_id,kind,via,token_hash,user_agent,created_at,last_used_at,expires_at)
			SELECT %s,id,'person',COALESCE((SELECT json_extract(settings.value,'$.method') FROM settings WHERE settings.key='sign_in'),'password'),%s,'smoke',%d,%d,%d
			  FROM users WHERE id=%s`,
			quote(browserID), quote(hash(browserToken)), now, now, now+3600, quote(s.subjectID)),
	}, ";\n"))
	if err != nil {
		return err
	}
	defer sqlAll(fmt.Sprintf("DELETE FROM device_invites WHERE id IN (%s,%s); DELETE FROM sessions WHERE id=%s",
		quote(member), quote(guest), quote(browserID)))
	browser := caller{who: "the subject's browser", cookie: "vs_session=" + browserToken}
	device := "/api/devices/" + r.a
	invites := device + "/invites"
	count := func(c caller, query string) string {
		return fmt.Sprint(p.ok(c, 200, "GET", "/api/devices?id="+r.a+query, nil)["total"])
	}

	// Before: not reached, and no invite without a channel open to it.
	p.must(count(k, "") == "0", "the Operator reaches A in Segment B before any invite")
	p.no(r.owner, 409, "Invites requires an open channel.", "POST", invites, map[string]any{"user_id": s.subjectID})
	// A member who reaches nothing here is who an invite is for.
	offered := idsOf(p.ok(r.owner, 200, "GET", "/api/members?invitable_to="+r.a+"&q="+url.QueryEscape(*subject), nil)["members"], "user_id")
	p.must(slices.Contains(offered, s.subjectID), "the picker does not offer a member who does not reach A: %v", offered)

	// A member's invite, as the Connect page leaves it.
	if _, err := sqlAll(fmt.Sprintf(`INSERT INTO device_invites (id,device_id,host_session_id,invited_by_id,user_id,created_at)
		VALUES (%s,%s,%s,%s,%s,%d)`, quote(member), quote(r.a), quote(s.id), quote(s.userID), quote(s.subjectID), now)); err != nil {
		p.add(err)
		return p.err()
	}
	if rows := firstList(p.ok(k, 200, "GET", "/api/devices?id="+r.a, nil)); p.must(len(rows) == 1, "an invited Operator does not reach A") {
		by := fmt.Sprint(rows[0].(map[string]any)["shared_by"])
		p.must(strings.Contains(by, *email), "A's shared_by reads %q, wanted the host, %s", by, *email)
	}
	p.must(count(k, "&shared_by=") == "0", "A is among what the invitee reaches for good")
	p.must(count(k, "&shared_by_from=") == "1", "A is not among what is shared with the invitee")
	p.must(count(r.owner, "&shared_by=") == "1", "A is shared with its own Owner")
	listed := false
	for _, raw := range firstListOf(p.tool(a, "devices_list", map[string]any{"limit": 200})["devices"]) {
		if m, ok := raw.(map[string]any); ok && m["id"] == r.a {
			listed = m["shared_by"] != nil
		}
	}
	p.must(listed, "devices_list as the invitee's agent does not answer A with shared_by")
	// Onto the computer, not into its record; and an invitee invites nobody.
	p.no(k, 404, "Device not found.", "PATCH", device, map[string]any{"name": "smoke"})
	p.no(browser, 403, "Insufficient permissions.", "POST", invites, map[string]any{"user_id": s.userID})
	p.no(k, 409, "Invites requires a browser Session.", "POST", invites, map[string]any{"user_id": s.userID})
	// The picker leaves out who reaches it already; the list says who is in.
	picked := idsOf(p.ok(r.owner, 200, "GET", "/api/members?invitable_to="+r.a+"&q="+url.QueryEscape(*subject), nil)["members"], "user_id")
	p.must(!slices.Contains(picked, s.subjectID), "the picker still offers the invitee: %v", picked)
	open := idsOf(p.ok(k, 200, "GET", invites+"?ended_at=", nil)["invites"], "id")
	p.must(slices.Contains(open, member), "the open invites %v leave out %s", open, member)
	// Remove is the host's: the invitee is refused, the host ends it, and the
	// reach goes with it. Asking twice changes nothing.
	p.no(k, 403, notYours, "DELETE", invites+"/"+member, nil)
	p.ok(r.owner, 204, "DELETE", invites+"/"+member, nil)
	p.must(count(k, "") == "0", "the Operator still reaches A once its invite was removed")
	p.ok(r.owner, 204, "DELETE", invites+"/"+member, nil)

	// A guest link, opened: its own cookie, its own page, and nothing else.
	if _, err := sqlAll(fmt.Sprintf(`INSERT INTO device_invites (id,device_id,host_session_id,invited_by_id,name,token_hash,created_at)
		VALUES (%s,%s,%s,%s,'smoke guest',%s,%d)`, quote(guest), quote(r.a), quote(s.id), quote(s.userID), quote(hash(guestToken)), now)); err != nil {
		p.add(err)
		return p.err()
	}
	stranger := caller{who: "a guest"}
	join := invites + "/" + guest + "/join"
	p.no(stranger, 404, "Invite not found.", "POST", join, map[string]any{"token": random()})
	p.no(stranger, 404, "Invite not found.", "POST", invites+"/inv_smokenone00/join", map[string]any{"token": guestToken})
	opened, err := stranger.do("POST", join, map[string]any{"token": guestToken})
	if err != nil || opened.status != 200 {
		p.add(fmt.Errorf("opening the guest link answered %d %q: %v", opened.status, opened.said(), err))
		return p.err()
	}
	drawnDevice := func(out map[string]any) map[string]any { m, _ := out["device"].(map[string]any); return m }
	p.must(fmt.Sprint(drawnDevice(opened.body)["id"]) == r.a, "the guest link goes to %v", opened.body["device"])
	if who, ok := opened.body["guest"].(map[string]any); p.must(ok, "the guest link names no guest") {
		p.must(who["name"] == "smoke guest" && who["invite_id"] == guest, "the guest reads as %v", who)
	}
	jar := strings.SplitN(opened.header.Get("Set-Cookie"), ";", 2)[0]
	p.must(strings.HasPrefix(jar, "vs_guest="), "the guest's cookie is %q", jar)
	g := caller{who: "the guest", cookie: jar}
	// Once: the browser that opened it is let back on the Connection it has,
	// and any other is refused.
	again := p.ok(g, 200, "POST", join, map[string]any{"token": guestToken})
	p.must(fmt.Sprint(drawnDevice(again)["id"]) == r.a, "the guest link opened again goes to %v", again["device"])
	p.no(stranger, 410, "Invite expired or used.", "POST", join, map[string]any{"token": guestToken})
	// Its own rows through the lists: the Device, with its person levels and
	// nothing written on it, and its own invite.
	if rows := firstList(p.ok(g, 200, "GET", "/api/devices?resolve=true&id="+r.a, nil)); p.must(len(rows) == 1, "the guest reads %d Devices", len(rows)) {
		m := rows[0].(map[string]any)
		_, notes := m["person_notes"]
		policy, _ := m["policy"].(map[string]any)
		p.must(m["id"] == r.a && !notes && policy["person_connect"] != nil, "the guest reads the Device as %v", m)
	}
	if rows := firstList(p.ok(g, 200, "GET", invites, nil)); p.must(len(rows) == 1, "the guest reads %d invites", len(rows)) {
		m := rows[0].(map[string]any)
		p.must(m["id"] == guest && m["name"] == "smoke guest", "the guest reads its invite as %v", m)
	}
	// Every other console route refuses a guest's Connection: it reads no
	// member's cookie, and a guest has none.
	for _, path := range []string{"/api/members?limit=1", "/api/members?user_id=me", "/api/me", "/api/segments", "/api/sessions"} {
		p.no(g, 401, "Authentication required.", "GET", path, nil)
	}
	// Removed: the link and the Connection both say so.
	p.ok(r.owner, 204, "DELETE", invites+"/"+guest, nil)
	p.no(g, 410, "Invite expired or used.", "GET", "/api/devices?id="+r.a, nil)
	p.no(stranger, 410, "Invite expired or used.", "POST", join, map[string]any{"token": guestToken})
	return p.err()
}
