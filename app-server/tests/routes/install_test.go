package routes_test

import (
	"net/http/httptest"
	"testing"
)

// Install on a Linux session not running as root is refused, and nothing is
// made for it: no code to run as root, since the person runs the join script
// as root instead. The Personal checks still come first.
func TestInstallNeedsRoot(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	temp := w.want(201, "", w.owner, "POST", w.path("/join-codes"), map[string]any{"segment_id": w.segment(), "policy_id": w.policy()})["code"]
	pub, priv, _ := deviceKey()
	id := w.want(200, "", "", "POST", "/api/daemon", map[string]any{
		"code": temp, "installed": false, "hostname": "desk", "os": "linux", "arch": "amd64", "publicKey": b64.EncodeToString(pub),
	})["deviceId"].(string)
	d, _, err := connectDaemon(t, srv, id, priv)
	if err != nil {
		t.Fatal(err)
	}
	defer d.c.CloseNow()

	codes := func() (n int) {
		w.db.QueryRow("SELECT COUNT(*) FROM join_codes").Scan(&n)
		return n
	}
	before := codes()
	w.want(409, "Install requires root.", w.owner, "POST", w.path("/devices/"+id+"/install"), map[string]any{})
	w.want(409, "Install requires root.", w.owner, "POST", w.path("/devices/"+id+"/install"), map[string]any{"personal": true})
	if after := codes(); after != before {
		t.Fatalf("join codes went from %d to %d", before, after)
	}

	// Max Per Member counts what the installer owns, 0 being no limit; with
	// Personal Devices off, none is installed so.
	mine := w.joinWith(w.want(201, "", w.owner, "POST", w.path("/join-codes"), map[string]any{"kind": "permanent", "segment_id": w.segment(), "policy_id": w.policy()})["code"], true, "mine")
	w.exec("UPDATE devices SET owner_id=?, segment_id=NULL WHERE id=?", w.owner, mine)
	w.exec(`INSERT OR REPLACE INTO settings (key,value) VALUES ('personal_devices','{"enabled":true,"limit":1}')`)
	w.want(409, "personal_devices.limit reached (1 of 1).", w.owner, "POST", w.path("/devices/"+id+"/install"), map[string]any{"personal": true})
	w.exec(`INSERT OR REPLACE INTO settings (key,value) VALUES ('personal_devices','{"enabled":false,"limit":0}')`)
	w.want(403, "Not allowed by Policy: personal_devices.enabled is false.", w.owner, "POST", w.path("/devices/"+id+"/install"), map[string]any{"personal": true})
	w.exec(`INSERT OR REPLACE INTO settings (key,value) VALUES ('personal_devices','{"enabled":true,"limit":0}')`)
	w.want(409, "Install requires root.", w.owner, "POST", w.path("/devices/"+id+"/install"), map[string]any{"personal": true})
}

// Install with a name: once the computer's service connects installed, the
// Device takes the name given, as a rename would.
func TestInstallNames(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	temp := w.want(201, "", w.owner, "POST", w.path("/join-codes"), map[string]any{"segment_id": w.segment(), "policy_id": w.policy()})["code"]
	pub, priv, _ := deviceKey()
	id := w.want(200, "", "", "POST", "/api/daemon", map[string]any{
		"code": temp, "installed": false, "runAs": "system", "hostname": "desk", "os": "linux", "arch": "amd64", "publicKey": b64.EncodeToString(pub),
	})["deviceId"].(string)
	d, _, err := connectDaemon(t, srv, id, priv)
	if err != nil {
		t.Fatal(err)
	}
	defer d.c.CloseNow()

	done := make(chan struct{})
	go func() {
		defer close(done)
		w.want(204, "", w.owner, "POST", w.path("/devices/"+id+"/install"), map[string]any{"segment_id": w.segment(), "name": "Front Desk"})
	}()
	ask := d.next("device.install")
	d.say(map[string]any{"jsonrpc": "2.0", "id": *ask.ID, "result": map[string]any{}})
	service, _, err := connectDaemon(t, srv, id, priv)
	if err != nil {
		t.Fatal(err)
	}
	defer service.c.CloseNow()
	<-done

	var name string
	w.db.QueryRow("SELECT name FROM devices WHERE id=?", id).Scan(&name)
	if name != "Front Desk" {
		t.Fatalf("the Device is named %q, not the name Install gave", name)
	}
}
