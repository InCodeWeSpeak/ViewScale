package routes_test

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestJumpDevice(t *testing.T) {
	w := newWorld(t)
	o, m := w.owner, w.member
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	jumpServer, _ := w.joined(srv)
	add := func(name, address string) map[string]any {
		return map[string]any{"name": name, "jump_server_id": jumpServer, "address": address, "protocol": "ssh"}
	}

	w.want(403, "Insufficient permissions.", m, "POST", w.path("/devices"), add("switch", "10.0.0.5"))

	var policy string
	for _, x := range w.want(200, "", o, "GET", w.path("/devices"), nil)["devices"].([]any) {
		if row := x.(map[string]any); row["id"] == jumpServer {
			policy = row["policy_id"].(string)
		}
	}
	w.want(400, "jump_server must be one of disabled or allow.", o, "PATCH", w.path("/policies/"+policy), map[string]any{"jump_server": "maybe"})
	// A Device carries nothing while its Policy's Jump Server is Disabled.
	w.want(403, "Not allowed by Policy: jump_server is disabled.", o, "POST", w.path("/devices"), add("switch", "10.0.0.5"))
	// A Device that cannot carry one is not offered as a Jump Server.
	if n := len(w.want(200, "", o, "GET", w.path("/devices?jump_server=true"), nil)["devices"].([]any)); n != 0 {
		t.Errorf("%d Jump Servers while Jump Server is Off", n)
	}
	w.want(204, "", o, "PATCH", w.path("/policies/"+policy), map[string]any{"jump_server": "allow"})
	if rows := w.want(200, "", o, "GET", w.path("/devices?jump_server=true"), nil)["devices"].([]any); len(rows) != 1 || rows[0].(map[string]any)["id"] != jumpServer {
		t.Errorf("Jump Servers: %v", rows)
	}

	w.want(400, "protocol must be one of ssh, http, https or rdp.", o, "POST", w.path("/devices"),
		map[string]any{"name": "x", "jump_server_id": jumpServer, "address": "10.0.0.5", "protocol": "gopher"})
	id := w.want(201, "", o, "POST", w.path("/devices"), add("switch", "10.0.0.5"))["id"].(string)
	w.want(409, "Device name already exists.", o, "POST", w.path("/devices"), add("switch", "10.0.0.6"))
	// installed is a boolean, as the column's 0 and 1 are: the Jump Server is
	// installed and the Jump Device is not.
	if rows := w.want(200, "", o, "GET", w.path("/devices?installed=true"), nil)["devices"].([]any); len(rows) != 1 || rows[0].(map[string]any)["id"] != jumpServer {
		t.Errorf("installed=true: %v", rows)
	}
	if rows := w.want(200, "", o, "GET", w.path("/devices?installed=false"), nil)["devices"].([]any); len(rows) != 1 || rows[0].(map[string]any)["id"] != id {
		t.Errorf("installed=false: %v", rows)
	}
	w.want(400, "port must be between 1 and 65535.", o, "POST", w.path("/devices"), map[string]any{"name": "p", "jump_server_id": jumpServer, "address": "10.0.0.5", "protocol": "ssh", "port": 70000})
	w.want(201, "", o, "POST", w.path("/devices"), map[string]any{"name": "p", "jump_server_id": jumpServer, "address": "10.0.0.5", "protocol": "ssh", "port": 2222})
	// RDP is taken, on 3389 unless told otherwise, and a port left out follows
	// a protocol changed.
	desktop := w.want(201, "", o, "POST", w.path("/devices"), map[string]any{"name": "desktop", "jump_server_id": jumpServer, "address": "10.0.0.8", "protocol": "rdp"})["id"].(string)
	portOf := func(id string) any { return w.firstConnection(o, id)["port"] }
	if got := portOf(desktop); got != float64(3389) {
		t.Errorf("RDP Jump Device on port %v", got)
	}
	desktopConnection := w.path("/devices/" + desktop + "/connections/" + w.firstConnection(o, desktop)["id"].(string))
	w.want(204, "", o, "PATCH", desktopConnection, map[string]any{"protocol": "ssh"})
	if got := portOf(desktop); got != float64(22) {
		t.Errorf("RDP changed to SSH on port %v", got)
	}
	w.want(204, "", o, "PATCH", desktopConnection, map[string]any{"protocol": "rdp", "port": 3390})
	if got := portOf(desktop); got != float64(3390) {
		t.Errorf("RDP on port %v, not 3390", got)
	}
	// http is on 80 and https on 443 unless told otherwise. Only a page opens
	// at a path, which starts with /; another protocol drops it.
	w.want(204, "", o, "PATCH", desktopConnection, map[string]any{"protocol": "http", "path": "/x/abc"})
	if got := w.firstConnection(o, desktop); got["port"] != float64(80) || got["path"] != "/x/abc" || got["name"] != "RDP" {
		t.Errorf("http connection %v", got)
	}
	w.want(400, "path must be empty or start with /.", o, "PATCH", desktopConnection, map[string]any{"path": "x"})
	w.want(204, "", o, "PATCH", desktopConnection, map[string]any{"protocol": "https"})
	if got := w.firstConnection(o, desktop); got["port"] != float64(443) || got["path"] != "/x/abc" {
		t.Errorf("https connection %v", got)
	}
	w.want(204, "", o, "PATCH", desktopConnection, map[string]any{"protocol": "rdp", "port": 3390})
	if got := w.firstConnection(o, desktop); got["path"] != nil {
		t.Errorf("RDP kept path %v", got["path"])
	}
	page := w.want(201, "", o, "POST", w.path("/devices"), map[string]any{"name": "kvm", "jump_server_id": jumpServer, "address": "10.0.0.12", "protocol": "http", "path": "/console"})["id"].(string)
	if got := w.firstConnection(o, page); got["name"] != "HTTP" || got["port"] != float64(80) || got["path"] != "/console" {
		t.Errorf("http Jump Device %v", got)
	}

	// A Jump Device is a row like any other: on the list, on its Jump Server's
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
	conn := w.firstConnection(o, id)
	if conn["jump_server_id"] != jumpServer || conn["address"] != "10.0.0.5" || conn["port"] != float64(22) || conn["name"] != "SSH" ||
		row["os"] != "other" || len(row["connections"].([]any)) != 1 {
		t.Errorf("reads %v", row)
	}
	if row["policy_id"] != policy {
		t.Errorf("on Policy %v", row["policy_id"])
	}
	if row["session"] == true {
		t.Error("listed as a session")
	}

	w.want(204, "", o, "PATCH", w.path("/devices/"+id+"/connections/"+conn["id"].(string)), map[string]any{"address": "printer.local", "port": 23})
	daemon := w.firstConnection(o, jumpServer)["id"].(string)
	w.want(403, "Cannot change jump_server_id, address, port, protocol or path on a daemon.", o, "PATCH",
		w.path("/devices/"+jumpServer+"/connections/"+daemon), map[string]any{"address": "10.0.0.7"})
	w.want(409, "Connection is a daemon.", o, "DELETE", w.path("/devices/"+jumpServer+"/connections/"+daemon), nil)

	// A second connection is added under the Device, named, and its name may
	// repeat another's; deleting the last deletes the Device.
	ilo := w.want(201, "", o, "POST", w.path("/devices/"+id+"/connections"), map[string]any{"name": "iLO", "jump_server_id": jumpServer, "address": "10.0.0.6", "protocol": "https"})["id"].(string)
	twin := w.want(201, "", o, "POST", w.path("/devices/"+id+"/connections"), map[string]any{"name": "iLO", "jump_server_id": jumpServer, "address": "10.0.0.7", "protocol": "https"})["id"].(string)
	w.want(204, "", o, "PATCH", w.path("/devices/"+id+"/connections/"+twin), map[string]any{"name": "SSH"})
	w.want(204, "", o, "DELETE", w.path("/devices/"+id+"/connections/"+twin), nil)
	w.want(204, "", o, "DELETE", w.path("/devices/"+id+"/connections/"+conn["id"].(string)), nil)
	if left := w.firstConnection(o, id); left["id"] != ilo || left["port"] != float64(443) {
		t.Errorf("left %v", left)
	}

	// The Policy named is the one it is on.
	other := w.want(201, "", o, "POST", w.path("/policies"), map[string]any{"name": "jump-devices"})["id"].(string)
	named := w.want(201, "", o, "POST", w.path("/devices"), map[string]any{"name": "printer", "jump_server_id": jumpServer, "address": "10.0.0.9", "protocol": "https", "policy_id": other})["id"].(string)
	for _, x := range w.want(200, "", o, "GET", w.path("/devices"), nil)["devices"].([]any) {
		if r := x.(map[string]any); r["id"] == named && r["policy_id"] != other {
			t.Errorf("on Policy %v, not %v", r["policy_id"], other)
		}
	}

	// The Segment named is the one it is in; one unknown is not there.
	lab := w.want(201, "", o, "POST", w.path("/segments"), map[string]any{"name": "lab"})["id"].(string)
	placed := w.want(201, "", o, "POST", w.path("/devices"), map[string]any{"name": "nas", "jump_server_id": jumpServer, "address": "10.0.0.10", "protocol": "https", "segment_id": lab})["id"].(string)
	var in string
	w.db.QueryRow("SELECT segment_id FROM devices WHERE id=?", placed).Scan(&in)
	if in != lab {
		t.Errorf("in Segment %q, not %q", in, lab)
	}
	w.want(404, "Segment not found.", o, "POST", w.path("/devices"), map[string]any{"name": "nas2", "jump_server_id": jumpServer, "address": "10.0.0.11", "protocol": "https", "segment_id": "seg_none"})

	// One Jump Device does not carry another.
	w.want(409, "jump_server_id requires an installed Device.", o, "POST", w.path("/devices"),
		map[string]any{"name": "y", "jump_server_id": id, "address": "10.0.0.5", "protocol": "ssh"})
}

// What a Jump Server carries reaches it as it is written: added, its
// Policy edited, deleted. Each is the whole list.
func TestJumpDevicePushed(t *testing.T) {
	w := newWorld(t)
	o := w.owner
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	jumpServer, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, jumpServer, key)
	if err != nil {
		t.Fatal(err)
	}
	carried := func() []any {
		t.Helper()
		return d.next("jump_devices.set").Params["devices"].([]any)
	}
	if n := len(carried()); n != 0 {
		t.Fatalf("carries %d on connect", n)
	}
	d.next("policy.set")
	var policy string
	w.db.QueryRow("SELECT policy_id FROM devices WHERE id=?", jumpServer).Scan(&policy)
	w.want(204, "", o, "PATCH", w.path("/policies/"+policy), map[string]any{"jump_server": "allow"})
	if offered := d.next("policy.set"); offered.Params["policy"].(map[string]any)["jump_server"] != "allow" {
		t.Fatalf("offered %v", offered.Params)
	}
	other := w.want(201, "", o, "POST", w.path("/policies"), map[string]any{"name": "jump-devices"})["id"].(string)
	id := w.want(201, "", o, "POST", w.path("/devices"), map[string]any{"name": "switch", "jump_server_id": jumpServer, "address": "10.0.0.5", "protocol": "ssh", "policy_id": other})["id"].(string)
	if list := carried(); len(list) != 1 || list[0].(map[string]any)["id"] != w.firstConnection(o, id)["id"] {
		t.Fatalf("carries %v once added", list)
	}
	w.want(204, "", o, "PATCH", w.path("/policies/"+other), map[string]any{"person_commands": "disabled"})
	if list := carried(); len(list) != 1 || list[0].(map[string]any)["policy"].(map[string]any)["person_commands"] != "disabled" {
		t.Fatalf("carries %v once its Policy changed", list)
	}
	w.want(204, "", o, "DELETE", w.path("/devices/"+id), nil)
	if n := len(carried()); n != 0 {
		t.Fatalf("carries %d once deleted", n)
	}
}

// A Jump Device's Policy is offered under its hash, and the Jump Device reads as
// holding it only once its Jump Server says it does: a Device not taking
// updates keeps the one it holds, and the Jump Device reads as stale. Get Policy
// has its Jump Devices sent again before its own Policy.
func TestJumpDeviceHoldsWhatItsJumpServerSays(t *testing.T) {
	w := newWorld(t)
	o := w.owner
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	jumpServer, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, jumpServer, key)
	if err != nil {
		t.Fatal(err)
	}
	d.next("jump_devices.set")
	d.next("policy.set")
	var policy string
	w.db.QueryRow("SELECT policy_id FROM devices WHERE id=?", jumpServer).Scan(&policy)
	w.want(204, "", o, "PATCH", w.path("/policies/"+policy), map[string]any{"jump_server": "allow"})
	d.next("policy.set")
	other := w.want(201, "", o, "POST", w.path("/policies"), map[string]any{"name": "jump-devices"})["id"].(string)
	id := w.want(201, "", o, "POST", w.path("/devices"), map[string]any{"name": "switch", "jump_server_id": jumpServer, "address": "10.0.0.5", "protocol": "ssh", "policy_id": other})["id"].(string)
	connection := w.firstConnection(o, id)["id"].(string)
	list := d.next("jump_devices.set").Params["devices"].([]any)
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
			"hash": nil, "accepts_updates": false, "compliant": false, "jump_devices": map[string]any{connection: hash}}})
	}
	say(first)
	settled(1)

	// Edited while its Jump Server takes no updates: offered, kept, stale.
	w.want(204, "", o, "PATCH", w.path("/policies/"+other), map[string]any{"person_commands": "disabled"})
	if hash := d.next("jump_devices.set").Params["devices"].([]any)[0].(map[string]any)["hash"]; hash == first {
		t.Fatal("offered under the same hash once edited")
	}
	say(first)
	settled(0)

	// Get Policy: the Jump Devices again, then the Device's own.
	d.say(map[string]any{"jsonrpc": "2.0", "method": "policy.get", "params": map[string]any{}})
	again := d.next("jump_devices.set").Params["devices"].([]any)[0].(map[string]any)["hash"].(string)
	d.next("policy.set")
	say(again)
	settled(1)
}

// What a Jump Server finds at each port is written only when it changes: a
// port that comes online writes its connection and its Device, and the same
// report again writes neither.
func TestJumpDeviceStateWrittenOnlyWhenItChanges(t *testing.T) {
	w := newWorld(t)
	o := w.owner
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	jumpServer, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, jumpServer, key)
	if err != nil {
		t.Fatal(err)
	}
	d.next("jump_devices.set")
	d.next("policy.set")
	var policy string
	w.db.QueryRow("SELECT policy_id FROM devices WHERE id=?", jumpServer).Scan(&policy)
	w.want(204, "", o, "PATCH", w.path("/policies/"+policy), map[string]any{"jump_server": "allow"})
	d.next("policy.set")
	id := w.want(201, "", o, "POST", w.path("/devices"), map[string]any{"name": "switch", "jump_server_id": jumpServer, "address": "10.0.0.5", "protocol": "ssh"})["id"].(string)
	d.next("jump_devices.set")
	connection := w.firstConnection(o, id)["id"].(string)
	report := func() {
		d.say(map[string]any{"jsonrpc": "2.0", "method": "jump_devices.state", "params": map[string]any{"online": []any{connection}, "offline": []any{}}})
	}
	read := func() (conn int64) {
		w.db.QueryRow("SELECT COALESCE(online_since,0) FROM device_connections WHERE id=?", connection).Scan(&conn)
		return
	}
	report()
	for i := 0; i < 100 && read() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if c := read(); c == 0 {
		t.Fatalf("online: connection %d", c)
	}
	// Marked by hand, so a write shows.
	w.exec("UPDATE device_connections SET online_since=7 WHERE id=?", connection)
	report()
	// A message after it, answered, so the report has been handled.
	d.say(map[string]any{"jsonrpc": "2.0", "method": "policy.get", "params": map[string]any{}})
	d.next("jump_devices.set")
	d.next("policy.set")
	if c := read(); c != 7 {
		t.Fatalf("the same report wrote: connection %d", c)
	}
}
