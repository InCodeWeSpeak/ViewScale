package common_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// A new database is the initial schema, applied once: a second start applies
// nothing, and every reference in it holds.
func TestInitialSchema(t *testing.T) {
	ctx := context.Background()
	db, err := common.OpenStore(ctx, filepath.Join(t.TempDir(), "new.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	done, err := common.Migrate(ctx, db)
	if err != nil || !slices.Equal(done, []string{"0001_schema.sql", "0002_agent_files_disabled.sql"}) {
		t.Fatalf("applied %v: %v", done, err)
	}
	if done, err := common.Migrate(ctx, db); err != nil || len(done) != 0 {
		t.Fatalf("a second start applied %v: %v", done, err)
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("a broken reference in the initial schema")
	}
}

// Deleting a Segment or a Policy deletes the join codes naming it, and
// nothing else.
func TestJoinCodesGoWithTheirSegmentAndPolicy(t *testing.T) {
	ctx := context.Background()
	db, err := common.OpenStore(ctx, filepath.Join(t.TempDir(), "codes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := common.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO policies (id,name,updated_at) VALUES ('pol_a','A',1),('pol_b','B',1)`)
	exec(`INSERT INTO segments (id,name,created_at,updated_at) VALUES ('seg_a','A',1,1),('seg_b','B',1,1)`)
	exec(`INSERT INTO join_codes (code,label,segment_id,policy_id,kind,created_at,expires_at) VALUES
		(100000001,'lab','seg_a','pol_a','permanent',1,1),(100000002,NULL,'seg_b','pol_b','permanent',1,1),
		(100003,NULL,'seg_b','pol_a','temporary',1,9)`)
	codes := func() string {
		t.Helper()
		var s string
		if err := db.QueryRowContext(ctx, "SELECT COALESCE(GROUP_CONCAT(code, ','),'') FROM (SELECT code FROM join_codes ORDER BY code)").Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	exec("DELETE FROM segments WHERE id='seg_a'")
	if got := codes(); got != "100003,100000002" {
		t.Fatalf("a Segment deleted left %q", got)
	}
	exec("DELETE FROM policies WHERE id='pol_a'")
	if got := codes(); got != "100000002" {
		t.Fatalf("a Policy deleted left %q", got)
	}
}
