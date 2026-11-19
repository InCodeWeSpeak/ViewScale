package routes_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"testing"
	"time"
)

// joinWith is a Device joining with code, installed or as a session.
func (w *world) joinWith(code any, installed bool, hostname string) string {
	w.t.Helper()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	return w.want(200, "", "", "POST", "/api/daemon", map[string]any{
		"code": code, "installed": installed, "hostname": hostname, "os": "linux", "arch": "amd64", "publicKey": b64.EncodeToString(pub),
	})["deviceId"].(string)
}

// ownerOf is the owner and the Segment of the Device id; a personal one is
// in none.
func (w *world) ownerOf(id string) (sql.NullString, string) {
	w.t.Helper()
	var owner, segment sql.NullString
	if err := w.db.QueryRow("SELECT owner_id,segment_id FROM devices WHERE id=?", id).Scan(&owner, &segment); err != nil {
		w.t.Fatal(err)
	}
	return owner, segment.String
}

// Every code names a Segment and a Policy: there is no default to fall back
// to for either.
func TestACodeNamesASegment(t *testing.T) {
	w := newWorld(t)
	for _, body := range []map[string]any{{}, {"kind": "permanent"}, {"segment_id": ""}, {"segment_id": nil, "policy_id": w.policy()}} {
		w.want(400, "segment_id is required.", w.owner, "POST", w.path("/join-codes"), body)
	}
	w.want(404, "Segment not found.", w.owner, "POST", w.path("/join-codes"), map[string]any{"segment_id": "seg_nothing", "policy_id": w.policy()})
	for _, body := range []map[string]any{{"segment_id": w.segment()}, {"kind": "permanent", "segment_id": w.segment(), "policy_id": ""}} {
		w.want(400, "policy_id is required.", w.owner, "POST", w.path("/join-codes"), body)
	}
	w.want(400, "policy_id is required.", w.member, "POST", w.path("/join-codes"), map[string]any{"segment_id": w.segment(), "policy_id": nil})
	w.want(404, "Policy not found.", w.owner, "POST", w.path("/join-codes"), map[string]any{"segment_id": w.segment(), "policy_id": "pol_nothing"})

	// A session is in the Segment its code named, and is its issuer's alone:
	// nobody else given that Segment reaches it, an owner included.
	temp := w.want(201, "", w.member, "POST", w.path("/join-codes"), map[string]any{"segment_id": w.segment(), "policy_id": w.policy()})
	if temp["owner_id"] != nil {
		t.Fatalf("a code not asked to be personal has owner %v", temp["owner_id"])
	}
	session := w.joinWith(temp["code"], false, "visitor")
	if owner, segment := w.ownerOf(session); owner.String != w.member || segment != w.segment() {
		t.Fatalf("the session is %v's, in %q", owner, segment)
	}
	sees := func(user string) bool {
		_, list := w.as(user, "GET", w.path("/devices?id="+session), nil)
		rows, _ := list["devices"].([]any)
		return len(rows) == 1
	}
	if !sees(w.member) || sees(w.owner) {
		t.Fatalf("the issuer sees the session %v, the owner %v", sees(w.member), sees(w.owner))
	}
}

// A code names where its Devices go, never whose they are: an install joins
// as nobody's, and a session as its issuer's. Lowering Max Per Member
// archives nothing.
func TestACodeMakesNobodysDevices(t *testing.T) {
	w := newWorld(t)
	code := w.want(201, "", w.owner, "POST", w.path("/join-codes"), map[string]any{"kind": "permanent", "segment_id": w.segment(), "policy_id": w.policy()})
	if _, has := code["owner_id"]; has {
		t.Fatalf("a code answers an owner: %v", code)
	}
	first := w.joinWith(code["code"], true, "laptop")
	if owner, segment := w.ownerOf(first); owner.Valid || segment != w.segment() {
		t.Fatalf("the Device is %v's, in %q", owner, segment)
	}
	w.want(204, "", w.owner, "PATCH", w.path("/devices/"+first), map[string]any{"owner_id": w.owner})
	w.exec(`INSERT OR REPLACE INTO settings (key,value) VALUES ('personal_devices','{"enabled":true,"limit":0}')`)
	var archived sql.NullInt64
	w.db.QueryRow("SELECT archived_at FROM devices WHERE id=?", first).Scan(&archived)
	if archived.Valid {
		t.Fatal("lowering Max Per Member archived a Device")
	}
}

// owner_id is a member's id or null: a Power User's to set, and the owner's
// to give up.
func TestNobodyChangesWhoseADeviceIs(t *testing.T) {
	w := newWorld(t)
	code := w.want(201, "", w.owner, "POST", w.path("/join-codes"), map[string]any{"kind": "permanent", "segment_id": w.segment(), "policy_id": w.policy()})
	id := w.joinWith(code["code"], true, "desk")
	// owner_id is not taken: whose a Device is, is said at Install alone.
	w.want(204, "", w.owner, "PATCH", w.path("/devices/"+id), map[string]any{"owner_id": w.member})
	if owner, segment := w.ownerOf(id); owner.Valid || segment != w.segment() {
		t.Fatalf("the Device is %v's, in %q", owner, segment)
	}
}

// A personal Device is in no Segment and reached by its owner alone: not by an
// Admin or the Owner for their role, and never moved into a Segment. Removing
// the member archives it, since nobody else reaches it.
func TestAPersonalDeviceIsReachedByItsOwnerAlone(t *testing.T) {
	w := newWorld(t)
	code := w.want(201, "", w.owner, "POST", w.path("/join-codes"), map[string]any{"kind": "permanent", "segment_id": w.segment(), "policy_id": w.policy()})
	id := w.joinWith(code["code"], true, "desk")
	w.exec("UPDATE devices SET owner_id=?,segment_id=NULL WHERE id=?", w.member, id)

	w.want(204, "", w.member, "PATCH", w.path("/devices/"+id), map[string]any{"name": "desk two"})
	w.want(404, "Device not found.", w.owner, "PATCH", w.path("/devices/"+id), map[string]any{"name": "desk three"})
	for _, x := range w.want(200, "", w.owner, "GET", w.path("/devices"), nil)["devices"].([]any) {
		if x.(map[string]any)["id"] == id {
			t.Fatal("the Owner lists another member's personal Device")
		}
	}
	w.want(403, "Cannot change segment_id on a personal Device.", w.member, "PATCH", w.path("/devices/"+id), map[string]any{"segment_id": w.segment()})

	w.want(204, "", w.owner, "DELETE", w.path("/members/"+w.member), nil)
	var archived sql.NullInt64
	w.db.QueryRow("SELECT archived_at FROM devices WHERE id=?", id).Scan(&archived)
	if !archived.Valid {
		t.Fatal("a removed member's personal Device is still live")
	}
}

// A code's Policy is any member's to name who may issue the code, an Operator
// included, so long as they were given it. A Device joins on the code's
// Policy, keeps it when it moves between Segments, and keeps a session's own
// when Install names none.
func TestACodeNamesAPolicy(t *testing.T) {
	w := newWorld(t)
	now := time.Now().Unix()
	// Written here, so only the owner is given it, where a Policy made in the
	// app is given to the member too.
	w.exec(`INSERT INTO policies (id,name,updated_at) VALUES ('pol_lab','Lab',?)`, now)
	w.exec("INSERT INTO policy_memberships (user_id,policy_id,created_at) VALUES (?,'pol_lab',?)", w.owner, now)
	w.exec("INSERT INTO segments (id,name,created_at,updated_at) VALUES ('seg_lab','Lab',?,?)", now, now)
	w.exec("INSERT INTO segment_memberships (user_id,segment_id,created_at) VALUES (?,'seg_lab',?),(?,'seg_lab',?)", w.owner, now, w.member, now)

	temp := w.want(201, "", w.member, "POST", w.path("/join-codes"), map[string]any{"segment_id": w.segment(), "policy_id": w.policy()})
	session := w.joinWith(temp["code"], false, "visitor")
	var policy string
	w.db.QueryRow("SELECT policy_id FROM devices WHERE id=?", session).Scan(&policy)
	if policy != w.policy() {
		t.Fatalf("the session is on %q", policy)
	}
	w.want(404, "Policy not found.", w.member, "POST", w.path("/join-codes"), map[string]any{"segment_id": w.segment(), "policy_id": "pol_lab"})

	// The owner names any. The Device takes it, whatever Segment it joins.
	code := w.want(201, "", w.owner, "POST", w.path("/join-codes"), map[string]any{"kind": "permanent", "segment_id": w.segment(), "policy_id": "pol_lab"})
	lab := w.joinWith(code["code"], true, "rack")
	w.db.QueryRow("SELECT policy_id FROM devices WHERE id=?", lab).Scan(&policy)
	if policy != "pol_lab" {
		t.Fatalf("the Device joined on %q", policy)
	}

	// Shown, through a Device assigned to them, but not given: told why.
	w.want(201, "", w.owner, "POST", w.path("/members/"+w.member)+"/devices/"+lab, nil)
	w.want(403, "Insufficient permissions.", w.member, "POST", w.path("/join-codes"), map[string]any{"segment_id": w.segment(), "policy_id": "pol_lab"})

	// Moved to another Segment, it keeps its Policy.
	w.want(204, "", w.owner, "PATCH", w.path("/devices/"+lab), map[string]any{"segment_id": "seg_lab"})
	w.db.QueryRow("SELECT policy_id FROM devices WHERE id=?", lab).Scan(&policy)
	if _, segment := w.ownerOf(lab); policy != "pol_lab" || segment != "seg_lab" {
		t.Fatalf("moved, the Device is on %q in %q", policy, segment)
	}
}
