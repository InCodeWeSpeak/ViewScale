package routes_test

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestRoutedDevice(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	route, _ := w.joined(srv)
	add := func(name, address string) map[string]any {
		return map[string]any{"name": name, "route_id": route, "address": address, "protocol": "ssh"}
	}

	w.want(403, "Insufficient permissions.", m, "POST", w.path("/devices"), add("switch", "10.0.0.5"))

	var policy string
	for _, x := range w.want(200, "", o, "GET", w.path("/devices"), nil)["devices"].([]any) {
		if row := x.(map[string]any); row["id"] == route {
			policy = row["policy_id"].(string)
		}
	}
	w.want(400, "route must be one of off, prompt or allow.", o, "PATCH", w.path("/policies/"+policy), map[string]any{"route": "maybe"})
	// A Device carries nothing while its Policy's Route Appliances is Off.
	w.want(403, "Not allowed by Policy: route is off.", o, "POST", w.path("/devices"), add("switch", "10.0.0.5"))
	// A Device that cannot carry one is not offered as a Routing Device.
	if n := len(w.want(200, "", o, "GET", w.path("/devices?routes=true"), nil)["devices"].([]any)); n != 0 {
		t.Errorf("%d Routing Devices while Route Appliances is Off", n)
	}
	w.want(204, "", o, "PATCH", w.path("/policies/"+policy), map[string]any{"route": "prompt"})
	if rows := w.want(200, "", o, "GET", w.path("/devices?routes=true"), nil)["devices"].([]any); len(rows) != 1 || rows[0].(map[string]any)["id"] != route {
		t.Errorf("Routing Devices: %v", rows)
	}

	w.want(400, "protocol must be one of ssh or web.", o, "POST", w.path("/devices"),
		map[string]any{"name": "x", "route_id": route, "address": "10.0.0.5", "protocol": "gopher"})
	id := w.want(201, "", o, "POST", w.path("/devices"), add("switch", "10.0.0.5"))["id"].(string)
	w.want(409, "Device name already exists.", o, "POST", w.path("/devices"), add("switch", "10.0.0.6"))
	w.want(400, "port must be between 1 and 65535.", o, "POST", w.path("/devices"), map[string]any{"name": "p", "route_id": route, "address": "10.0.0.5", "protocol": "ssh", "port": 70000})
	w.want(201, "", o, "POST", w.path("/devices"), map[string]any{"name": "p", "route_id": route, "address": "10.0.0.5", "protocol": "ssh", "port": 2222})

	// An Appliance is a row like any other: on the list, on its route's
	// Policy, and not a session.
	var row map[string]any
	for _, x := range w.want(200, "", o, "GET", w.path("/devices"), nil)["devices"].([]any) {
		if r := x.(map[string]any); r["id"] == id {
			row = r
		}
	}
	if row == nil {
		t.Fatal("not on the list")
	}
	if row["route_id"] != route || row["address"] != "10.0.0.5" || row["port"] != float64(22) || row["os"] != "other" {
		t.Errorf("reads %v", row)
	}
	if row["policy_id"] != policy {
		t.Errorf("on Policy %v", row["policy_id"])
	}
	if row["session"] == true {
		t.Error("listed as a session")
	}

	w.want(204, "", o, "PATCH", w.path("/devices/"+id), map[string]any{"address": "printer.local", "port": 23})
	w.want(409, "Device is not an Appliance.", o, "PATCH", w.path("/devices/"+route), map[string]any{"address": "10.0.0.7"})

	// The Policy named is the one it is on.
	other := w.want(201, "", o, "POST", w.path("/policies"), map[string]any{"name": "appliances"})["id"].(string)
	named := w.want(201, "", o, "POST", w.path("/devices"), map[string]any{"name": "printer", "route_id": route, "address": "10.0.0.9", "protocol": "web", "policy_id": other})["id"].(string)
	for _, x := range w.want(200, "", o, "GET", w.path("/devices"), nil)["devices"].([]any) {
		if r := x.(map[string]any); r["id"] == named && r["policy_id"] != other {
			t.Errorf("on Policy %v, not %v", r["policy_id"], other)
		}
	}

	// One Appliance does not carry another.
	w.want(409, "route_id requires an installed Device.", o, "POST", w.path("/devices"),
		map[string]any{"name": "y", "route_id": id, "address": "10.0.0.5", "protocol": "ssh"})
}

// What a Routing Device carries reaches it as it is written: added, its
// Policy edited, archived. Each is the whole list.
func TestRoutedPushed(t *testing.T) {
	w := newWorld(t)
	o := w.owner
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	route, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, route, key)
	if err != nil {
		t.Fatal(err)
	}
	carried := func() []any {
		t.Helper()
		return d.next("routed.set").Params["devices"].([]any)
	}
	if n := len(carried()); n != 0 {
		t.Fatalf("carries %d on connect", n)
	}
	d.next("policy.set")
	var policy string
	w.db.QueryRow("SELECT policy_id FROM devices WHERE id=?", route).Scan(&policy)
	w.want(204, "", o, "PATCH", w.path("/policies/"+policy), map[string]any{"route": "prompt"})
	if offered := d.next("policy.set"); offered.Params["policy"].(map[string]any)["route"] != "prompt" {
		t.Fatalf("offered %v", offered.Params)
	}
	other := w.want(201, "", o, "POST", w.path("/policies"), map[string]any{"name": "appliances"})["id"].(string)
	id := w.want(201, "", o, "POST", w.path("/devices"), map[string]any{"name": "switch", "route_id": route, "address": "10.0.0.5", "protocol": "ssh", "policy_id": other})["id"].(string)
	if list := carried(); len(list) != 1 || list[0].(map[string]any)["id"] != id {
		t.Fatalf("carries %v once added", list)
	}
	w.want(204, "", o, "PATCH", w.path("/policies/"+other), map[string]any{"person_commands": "off"})
	if list := carried(); len(list) != 1 || list[0].(map[string]any)["policy"].(map[string]any)["person_commands"] != "off" {
		t.Fatalf("carries %v once its Policy changed", list)
	}
	w.want(204, "", o, "PATCH", w.path("/devices/"+id), map[string]any{"archived": true})
	if n := len(carried()); n != 0 {
		t.Fatalf("carries %d once archived", n)
	}
}

// An Appliance's Policy is offered under its hash, and the Appliance reads as
// holding it only once its Routing Device says it does: a Device not taking
// updates keeps the one it holds, and the Appliance reads as stale. Get Policy
// has its Appliances sent again before its own Policy.
func TestApplianceHoldsWhatItsRouteSays(t *testing.T) {
	w := newWorld(t)
	o := w.owner
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	route, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, route, key)
	if err != nil {
		t.Fatal(err)
	}
	d.next("routed.set")
	d.next("policy.set")
	var policy string
	w.db.QueryRow("SELECT policy_id FROM devices WHERE id=?", route).Scan(&policy)
	w.want(204, "", o, "PATCH", w.path("/policies/"+policy), map[string]any{"route": "allow"})
	d.next("policy.set")
	other := w.want(201, "", o, "POST", w.path("/policies"), map[string]any{"name": "appliances"})["id"].(string)
	id := w.want(201, "", o, "POST", w.path("/devices"), map[string]any{"name": "switch", "route_id": route, "address": "10.0.0.5", "protocol": "ssh", "policy_id": other})["id"].(string)
	list := d.next("routed.set").Params["devices"].([]any)
	first, _ := list[0].(map[string]any)["hash"].(string)
	var want string
	w.db.QueryRow("SELECT hash FROM policies WHERE id=?", other).Scan(&want)
	if first == "" || first != want {
		t.Fatalf("offered under %q, its Policy is %q", first, want)
	}
	compliant := func() any {
		t.Helper()
		for _, x := range w.want(200, "", o, "GET", w.path("/devices"), nil)["devices"].([]any) {
			if r := x.(map[string]any); r["id"] == id {
				return r["compliant"]
			}
		}
		return nil
	}
	settled := func(want float64) {
		t.Helper()
		for i := 0; i < 100 && compliant() != want; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		if got := compliant(); got != want {
			t.Fatalf("compliant %v, wanted %v", got, want)
		}
	}
	// Nothing said yet: nothing held.
	settled(0)
	say := func(hash string) {
		d.say(map[string]any{"jsonrpc": "2.0", "method": "policy.state", "params": map[string]any{
			"hash": nil, "accepts_updates": false, "compliant": false, "appliances": map[string]any{id: hash}}})
	}
	say(first)
	settled(1)

	// Edited while its route takes no updates: offered, kept, stale.
	w.want(204, "", o, "PATCH", w.path("/policies/"+other), map[string]any{"person_commands": "off"})
	if hash := d.next("routed.set").Params["devices"].([]any)[0].(map[string]any)["hash"]; hash == first {
		t.Fatal("offered under the same hash once edited")
	}
	say(first)
	settled(0)

	// Get Policy: the Appliances again, then the Device's own.
	d.say(map[string]any{"jsonrpc": "2.0", "method": "policy.get", "params": map[string]any{}})
	again := d.next("routed.set").Params["devices"].([]any)[0].(map[string]any)["hash"].(string)
	d.next("policy.set")
	say(again)
	settled(1)
}
