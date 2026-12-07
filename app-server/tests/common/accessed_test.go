package common_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// An opening stamps last_accessed_at on the connection it opened on and on no
// other; one that opened no channel stamps nothing. A Device has none of its
// own.
func TestAccessedIsAConnections(t *testing.T) {
	ctx := context.Background()
	db, err := common.OpenStore(ctx, filepath.Join(t.TempDir(), "accessed.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := common.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO devices (id,name,created_at) VALUES ('mch_a','a',1)`,
		`INSERT INTO device_connections (id,device_id,name,protocol,public_key,created_at) VALUES ('con_d','mch_a','Daemon','daemon','k',1)`,
		`INSERT INTO device_connections (id,device_id,name,protocol,address,port,jump_server_id,created_at) VALUES ('con_s','mch_a','SSH','ssh','10.0.0.5',22,'mch_a',1)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	at := func(id string) sql.NullInt64 {
		var v sql.NullInt64
		if err := db.QueryRowContext(ctx, "SELECT last_accessed_at FROM device_connections WHERE id=?", id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	row := common.TrailRow{DeviceID: "mch_a", Method: "GET", Path: "/api/devices/mch_a/connect", Status: 409}
	if err := data.ConnectOpened(ctx, db, &common.Call{}, row, ""); err != nil {
		t.Fatal(err)
	}
	if at("con_d").Valid || at("con_s").Valid {
		t.Fatal("a refused opening stamped a connection")
	}
	row.Status = 101
	if err := data.ConnectOpened(ctx, db, &common.Call{}, row, "con_s"); err != nil {
		t.Fatal(err)
	}
	if !at("con_s").Valid || at("con_d").Valid {
		t.Fatalf("ssh %v, daemon %v", at("con_s"), at("con_d"))
	}
	if _, err := db.ExecContext(ctx, "SELECT last_accessed_at FROM devices"); err == nil {
		t.Fatal("devices still has last_accessed_at")
	}
}
