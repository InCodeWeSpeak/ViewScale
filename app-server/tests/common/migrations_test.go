package common_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// A database made before every Device had a Segment is brought forward with
// nothing lost: what fell back to the default Segment is put in it, and the
// rows pointing at a rebuilt table still point at it.
func TestSegmentsOnlyMigration(t *testing.T) {
	ctx := context.Background()
	db, err := common.OpenStore(ctx, filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// The schema as it stood, applied as the runner applies it.
	exec(`CREATE TABLE migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE,
		applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)`)
	for _, name := range []string{"0001_schema.sql", "0002_devices.sql", "0003_routes.sql"} {
		body, err := os.ReadFile(filepath.Join("..", "..", "src", "common", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		exec(string(body))
		exec("INSERT INTO migrations (name) VALUES (?)", name)
	}
	exec(`INSERT INTO users (id,email,name,created_at) VALUES ('usr_a','a@example.com','A',1),('usr_gone','gone@example.com','Gone',1)`)
	exec(`INSERT INTO members (user_id,role,created_at) VALUES ('usr_a','admin',1)`)
	exec(`INSERT INTO identities (id,user_id,provider,provider_uid,created_at) VALUES ('idn_gone','usr_gone','sso','x|gone',1)`)
	exec(`INSERT INTO policies (id,name,updated_at) VALUES ('pol_d','Default Policy',1),('pol_p','Personal',1)`)
	exec(`INSERT INTO segments (id,name,policy_id,created_at,updated_at) VALUES ('seg_d','Default Segment','pol_d',1,1),('seg_x','Lab','pol_d',2,2)`)
	exec(`INSERT INTO settings (id,name,default_segment_id,personal_policy_id,personal_limit) VALUES (1,'ViewScale','seg_d','pol_p',7)`)
	exec(`INSERT INTO devices (id,name,hostname,arch,public_key,installed,policy_id,owner_id,segment_id,session_segment_id,created_at,os) VALUES
		('mch_seg','rack','rack','amd64','k',1,'pol_d',NULL,'seg_x',NULL,1,'linux'),
		('mch_own','laptop','laptop','amd64','k',1,'pol_p','usr_a',NULL,NULL,1,'windows'),
		('mch_ses','visitor','visitor','amd64','k',0,'pol_d','usr_a',NULL,'seg_x',1,'linux'),
		('mch_mine','desk','desk','amd64','k',0,'pol_p','usr_a',NULL,NULL,1,'linux')`)
	exec(`INSERT INTO device_memberships (user_id,device_id,created_at) VALUES ('usr_a','mch_seg',1)`)
	exec(`INSERT INTO audit (ts,method,path,status,device_id) VALUES (1,'GET','/x',200,'mch_own')`)
	exec(`INSERT INTO sessions (id,user_id,kind,user_agent,client_id,created_at,expires_at) VALUES
		('ses_key','usr_a','agent','ticket system',NULL,1,9999999999),('ses_agent','usr_a','agent','Claude','cli_x',1,9999999999),
		('ses_web','usr_a','person','Firefox',NULL,1,9999999999)`)
	exec(`INSERT INTO join_codes (code,segment_id,owner_id,issuer_id,kind,created_at,expires_at) VALUES
		('111-111',NULL,'usr_a','usr_a','temporary',1,2),('222-222-222','seg_x',NULL,'usr_a','permanent',1,2),
		('012-345',NULL,'usr_a','usr_a','temporary',1,2)`)

	done, err := common.Migrate(ctx, db)
	if err != nil || len(done) < 2 || done[0] != "0004_segments_only.sql" {
		t.Fatalf("applied %v: %v", done, err)
	}
	segments := map[string]string{}
	rows, err := db.QueryContext(ctx, "SELECT id,COALESCE(segment_id,''),COALESCE(owner_id,'') FROM devices")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, segment, owner string
		rows.Scan(&id, &segment, &owner)
		segments[id] = segment + " " + owner
	}
	rows.Close()
	// An installed Device with an owner ends personal, in no Segment; a
	// session stays in its Segment, its issuer's until installed.
	want := map[string]string{"mch_seg": "seg_x ", "mch_own": " usr_a", "mch_ses": "seg_x usr_a", "mch_mine": "seg_d usr_a"}
	for id, w := range want {
		if segments[id] != w {
			t.Errorf("%s is %q, want %q", id, segments[id], w)
		}
	}
	var code string
	if err := db.QueryRowContext(ctx, "SELECT segment_id FROM join_codes WHERE code=111111").Scan(&code); err != nil || code != "seg_d" {
		t.Errorf("the code names %q: %v", code, err)
	}
	// Codes are numbers; one with a leading zero cannot be its number, and
	// is dropped.
	var codes, numbers int
	db.QueryRowContext(ctx, "SELECT COUNT(*),SUM(typeof(code)='integer') FROM join_codes").Scan(&codes, &numbers)
	if codes != 2 || numbers != 2 {
		t.Errorf("%d codes left, %d of them numbers", codes, numbers)
	}
	var memberships, audit int
	db.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM device_memberships),(SELECT COUNT(*) FROM audit WHERE device_id='mch_own')").Scan(&memberships, &audit)
	if memberships != 1 || audit != 1 {
		t.Errorf("%d memberships and %d audit rows kept", memberships, audit)
	}
	// The one row of settings is a row a key, its values kept, and then a key
	// a panel, what depends on each other one value.
	var personal string
	if err := db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='personal_devices'").Scan(&personal); err != nil || personal != `{"enabled":true,"limit":7}` {
		t.Errorf("personal_devices %q: %v", personal, err)
	}
	// An API key is its own kind of Session, its name its own column.
	kinds := map[string]string{}
	rows, err = db.QueryContext(ctx, "SELECT id,kind||'|'||COALESCE(name,'')||'|'||COALESCE(user_agent,'') FROM sessions")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, kind string
		rows.Scan(&id, &kind)
		kinds[id] = kind
	}
	rows.Close()
	if kinds["ses_key"] != "api_key|ticket system|" || kinds["ses_agent"] != "agent||Claude" || kinds["ses_web"] != "person||Firefox" {
		t.Errorf("sessions %v", kinds)
	}
	var signIn, twoFactor string
	db.QueryRowContext(ctx, "SELECT (SELECT value FROM settings WHERE key='sign_in'),(SELECT value FROM settings WHERE key='two_factor')").Scan(&signIn, &twoFactor)
	if got := common.SignInOf(signIn); got.Ways() != "password" {
		t.Errorf("sign_in %q", signIn)
	}
	if twoFactor != `{"method":"off"}` {
		t.Errorf("two_factor %q", twoFactor)
	}
	var left int
	db.QueryRowContext(ctx, "SELECT COUNT(*) FROM settings WHERE key IN ('personal_limit','sso_issuer','sso_client_id','sso_client_secret')").Scan(&left)
	if left != 0 {
		t.Errorf("%d settings left from before", left)
	}
	// A Device deleted takes its memberships with it, as before.
	if _, err := db.ExecContext(ctx, "DELETE FROM devices WHERE id='mch_seg'"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM device_memberships").Scan(&memberships); err != nil || memberships != 0 {
		t.Errorf("%d memberships left: %v", memberships, err)
	}
	var fk int
	db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk)
	if fk != 1 {
		t.Error("foreign keys were left off")
	}
	// A member is their account, with the role on it; an account that was no
	// member is gone, with its identity.
	var role string
	var users, identities int
	db.QueryRowContext(ctx, "SELECT role FROM users WHERE id='usr_a'").Scan(&role)
	db.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM users),(SELECT COUNT(*) FROM identities)").Scan(&users, &identities)
	if role != "admin" || users != 1 || identities != 0 {
		t.Errorf("usr_a is %q, %d accounts and %d identities left", role, users, identities)
	}
}

// A database made while a Segment had a default Policy is brought forward
// with every code naming a Policy: one that named none takes the one its
// Segment had, and Segments keep everything but their Policy.
func TestCodesNameAPolicyMigration(t *testing.T) {
	ctx := context.Background()
	db, err := common.OpenStore(ctx, filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`CREATE TABLE migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE,
		applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)`)
	for _, name := range []string{"0001_schema.sql", "0002_devices.sql", "0003_routes.sql", "0004_segments_only.sql"} {
		body, err := os.ReadFile(filepath.Join("..", "..", "src", "common", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		exec(string(body))
		exec("INSERT INTO migrations (name) VALUES (?)", name)
	}
	exec(`INSERT INTO users (id,email,name,created_at) VALUES ('usr_a','a@example.com','A',1)`)
	exec(`INSERT INTO members (user_id,role,created_at) VALUES ('usr_a','admin',1)`)
	exec(`INSERT INTO policies (id,name,updated_at) VALUES ('pol_d','Default Policy',1),('pol_x','Lab',2)`)
	exec(`INSERT INTO segments (id,name,description,policy_id,created_at,updated_at) VALUES ('seg_d','Default Segment','Desks','pol_d',1,1),('seg_x','Lab',NULL,'pol_x',2,2)`)
	exec(`INSERT INTO segment_memberships (user_id,segment_id,created_at) VALUES ('usr_a','seg_x',1),('usr_a','seg_d',1)`)
	exec(`INSERT INTO devices (id,name,hostname,arch,public_key,installed,policy_id,segment_id,created_at,os) VALUES
		('mch_a','rack','rack','amd64','k',1,'pol_d','seg_x',1,'linux')`)
	exec(`INSERT INTO join_codes (code,segment_id,policy_id,owner_id,issuer_id,kind,created_at,expires_at) VALUES
		('111-111','seg_x',NULL,'usr_a','usr_a','temporary',1,2),('222-222-222','seg_x','pol_d',NULL,'usr_a','permanent',1,2),
		('333-333-333','seg_d',NULL,NULL,'usr_a','permanent',1,2)`)

	done, err := common.Migrate(ctx, db)
	if err != nil || len(done) < 1 || done[0] != "0005_codes_name_segment_and_policy.sql" {
		t.Fatalf("applied %v: %v", done, err)
	}
	want := map[int64]string{111111: "pol_x", 222222222: "pol_d", 333333333: "pol_d"}
	for code, w := range want {
		var policy string
		if err := db.QueryRowContext(ctx, "SELECT policy_id FROM join_codes WHERE code=?", code).Scan(&policy); err != nil || policy != w {
			t.Errorf("%d names %q, want %q: %v", code, policy, w, err)
		}
	}
	var description string
	if err := db.QueryRowContext(ctx, "SELECT description FROM segments WHERE id='seg_d'").Scan(&description); err != nil || description != "Desks" {
		t.Errorf("the Segment reads %q: %v", description, err)
	}
	// Neither column is there any more, and a code with no Policy is refused.
	for _, q := range []string{"SELECT policy_id FROM segments", "SELECT owner_id FROM join_codes"} {
		if _, err := db.ExecContext(ctx, q); err == nil {
			t.Errorf("%s still reads", q)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO join_codes (code,segment_id,issuer_id,kind,created_at,expires_at) VALUES (444444,'seg_x','usr_a','temporary',1,2)`); err == nil {
		t.Error("a code was written with no Policy")
	}
	// What pointed at the rebuilt Segments still does: deleting one takes its
	// memberships with it, and one a Device is in is refused.
	if _, err := db.ExecContext(ctx, "DELETE FROM segments WHERE id='seg_x'"); err == nil {
		t.Error("a Segment holding a Device was deleted")
	}
	exec("DELETE FROM join_codes WHERE segment_id='seg_d'")
	exec("DELETE FROM segments WHERE id='seg_d'")
	var memberships int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM segment_memberships").Scan(&memberships); err != nil || memberships != 1 {
		t.Errorf("%d memberships left: %v", memberships, err)
	}
	var fk int
	db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk)
	if fk != 1 {
		t.Error("foreign keys were left off")
	}
}

// A database made while sign-in could take both ways in, 2FA had a switch and
// a choice, and a person had one name, is brought forward: both ways on stays
// a password, the choice is TOTP, and a name is split on its first space,
// except one that was only the address or the part before its @.
func TestOneWayInAndNamesMigration(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		signIn, twoFactor, wantSignIn, wantTwoFactor string
	}{
		{`{"password":true,"sso":{"enabled":true,"issuer":"https://id.example","client_id":"vs","client_secret":"sealed"}}`, `{"enabled":true,"method":"either"}`, "password", "totp"},
		{`{"password":false,"sso":{"enabled":true,"issuer":"https://id.example","client_id":"vs"}}`, `{"enabled":false,"method":"email"}`, "sso", "off"},
		{`{"password":true,"sso":{"enabled":false,"issuer":"","client_id":""}}`, `{"enabled":true,"method":"email"}`, "password", "email"},
		{`{"password":true,"sso":{"enabled":false,"issuer":"","client_id":""}}`, `{"enabled":true,"method":"totp"}`, "password", "totp"},
	} {
		db, err := common.OpenStore(ctx, filepath.Join(t.TempDir(), "old.db"))
		if err != nil {
			t.Fatal(err)
		}
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := db.ExecContext(ctx, q, args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		exec(`CREATE TABLE migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE,
			applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)`)
		names, err := filepath.Glob(filepath.Join("..", "..", "src", "common", "migrations", "*.sql"))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range names {
			name := filepath.Base(path)
			if name >= "0026" {
				break
			}
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			exec(string(body))
			exec("INSERT INTO migrations (name) VALUES (?)", name)
		}
		exec(`INSERT INTO users (id,email,name,created_at,role,email_codes) VALUES
			('usr_full','ada@example.com','Ada King Lovelace',1,'owner',1),('usr_one','one@example.com','Cher',1,'operator',0),
			('usr_local','grace@example.com','grace',1,'operator',0),('usr_addr','alan@example.com','alan@example.com',1,'operator',0),
			('usr_none','none@example.com','',1,'operator',0)`)
		exec(`INSERT OR REPLACE INTO settings (key,value,updated_at) VALUES ('sign_in',?,1),('two_factor',?,1)`, c.signIn, c.twoFactor)

		done, err := common.Migrate(ctx, db)
		if err != nil || len(done) < 1 || done[0] != "0026_one_way_in_and_names.sql" {
			t.Fatalf("applied %v: %v", done, err)
		}
		var signIn, twoFactor string
		db.QueryRowContext(ctx, "SELECT (SELECT value FROM settings WHERE key='sign_in'),(SELECT value FROM settings WHERE key='two_factor')").Scan(&signIn, &twoFactor)
		if got := common.SignInOf(signIn); got.Ways() != c.wantSignIn {
			t.Errorf("%s became %q, want %s on", c.signIn, signIn, c.wantSignIn)
		}
		if got := common.TwoFactorSettingOf(twoFactor); got.Method != c.wantTwoFactor || twoFactor != `{"method":"`+c.wantTwoFactor+`"}` {
			t.Errorf("%s became %q, want method %s", c.twoFactor, twoFactor, c.wantTwoFactor)
		}
		// The provider is kept through either way in.
		if got := common.SignInOf(signIn); strings.Contains(c.signIn, "id.example") && (got.SSO.Issuer != "https://id.example" || got.SSO.ClientID != "vs") {
			t.Errorf("the provider is lost: %q", signIn)
		}
		want := map[string]string{"usr_full": "Ada|King Lovelace", "usr_one": "Cher|", "usr_local": "|", "usr_addr": "|", "usr_none": "|"}
		rows, err := db.QueryContext(ctx, "SELECT users.id,users.first_name||'|'||users.last_name FROM users")
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id, name string
			rows.Scan(&id, &name)
			if name != want[id] {
				t.Errorf("%s is named %q, want %q", id, name, want[id])
			}
		}
		rows.Close()
		// Neither column is there any more.
		for _, q := range []string{"SELECT users.name FROM users", "SELECT users.email_codes FROM users"} {
			if _, err := db.ExecContext(ctx, q); err == nil {
				t.Errorf("%s still reads", q)
			}
		}
		db.Close()
	}
}

// A database made while sign-in took one way in is brought forward: the way
// that was on is the one on, the provider is kept either way, the proxy is
// off, and a Session can be opened by it, with every Session kept.
func TestWaysInAndIAPMigration(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		signIn, wantWays string
		provider         bool
	}{
		{`{"method":"password","sso":{"issuer":"https://id.example","client_id":"vs","client_secret":"sealed"}}`, "password", true},
		{`{"method":"sso","sso":{"issuer":"https://id.example","client_id":"vs","client_secret":"sealed"}}`, "sso", true},
		{`{"method":"password","sso":{"issuer":"","client_id":""}}`, "password", false},
	} {
		db, err := common.OpenStore(ctx, filepath.Join(t.TempDir(), "old.db"))
		if err != nil {
			t.Fatal(err)
		}
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := db.ExecContext(ctx, q, args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		exec(`CREATE TABLE migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE,
			applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)`)
		names, err := filepath.Glob(filepath.Join("..", "..", "src", "common", "migrations", "*.sql"))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range names {
			name := filepath.Base(path)
			if name >= "0030" {
				break
			}
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			exec(string(body))
			exec("INSERT INTO migrations (name) VALUES (?)", name)
		}
		schema := func() string {
			t.Helper()
			var all []string
			rows, err := db.QueryContext(ctx, "SELECT name||' '||COALESCE(sql,'') FROM sqlite_master WHERE tbl_name='sessions' ORDER BY name")
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var s string
				rows.Scan(&s)
				all = append(all, s)
			}
			return strings.Join(all, "\n")
		}
		before := schema()
		exec(`INSERT INTO users (id,email,created_at,role) VALUES ('usr_a','a@example.com',1,'owner')`)
		exec(`INSERT INTO sessions (id,user_id,kind,name,via,token_hash,created_at,expires_at) VALUES
			('ses_web','usr_a','person',NULL,'sso','h1',1,9999999999),('ses_key','usr_a','api_key','ticket system','password','h2',1,9999999999)`)
		exec(`INSERT OR REPLACE INTO settings (key,value,updated_at) VALUES ('sign_in',?,1)`, c.signIn)

		done, err := common.Migrate(ctx, db)
		if err != nil || len(done) < 1 || done[0] != "0030_ways_in_and_iap.sql" {
			t.Fatalf("applied %v: %v", done, err)
		}
		var signIn string
		db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='sign_in'").Scan(&signIn)
		got := common.SignInOf(signIn)
		if got.Ways() != c.wantWays || got.IAP.Enabled || got.IAP.EmailClaim != "email" {
			t.Errorf("%s became %q, want %s on", c.signIn, signIn, c.wantWays)
		}
		if c.provider && (got.SSO.Issuer != "https://id.example" || got.SSO.ClientID != "vs" || got.SSO.ClientSecret != "sealed") {
			t.Errorf("the provider is lost: %q", signIn)
		}
		// Every key of the shape is written, none read from the default.
		for _, path := range []string{"$.password.enabled", "$.sso.enabled", "$.iap.enabled", "$.iap.header", "$.iap.email_claim"} {
			var there int
			db.QueryRowContext(ctx, "SELECT json_type(value,?) IS NOT NULL FROM settings WHERE key='sign_in'", path).Scan(&there)
			if there != 1 {
				t.Errorf("%s is not in %q", path, signIn)
			}
		}
		// The table is as it was but for what via takes.
		if after := schema(); after != strings.Replace(before, "'sso','link'", "'sso','iap','link'", 1) {
			t.Errorf("sessions was\n%s\nand is\n%s", before, after)
		}
		var kept int
		db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions WHERE (id='ses_web' AND via='sso') OR (id='ses_key' AND name='ticket system')").Scan(&kept)
		if kept != 2 {
			t.Errorf("%d of 2 sessions kept", kept)
		}
		exec(`INSERT INTO sessions (id,user_id,kind,via,token_hash,created_at,expires_at) VALUES ('ses_iap','usr_a','person','iap','h3',1,9999999999)`)
		if _, err := db.ExecContext(ctx, `INSERT INTO sessions (id,user_id,kind,via,token_hash,created_at,expires_at) VALUES ('ses_x','usr_a','person','other','h4',1,2)`); err == nil {
			t.Error("a via nothing names went in")
		}
		// A member deleted still takes their Sessions.
		exec("DELETE FROM users WHERE id='usr_a'")
		var left int
		db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions").Scan(&left)
		if left != 0 {
			t.Errorf("%d sessions left", left)
		}
		db.Close()
	}
}

// A database made before 0031 is brought forward: 0031 deletes each Web Jump
// Device with its activity and what pointed at it, every other Device is kept
// as it was, 0032 lets protocol take web again, 0033 deletes each archived
// Device, with the Jump Devices it carries and what points at them, keeping
// their activity, and drops archived_at, and 0035 moves each Device's daemon
// or Jump Device columns to its first connection.
func TestWebJumpDevicesMigrations(t *testing.T) {
	ctx := context.Background()
	db, err := common.OpenStore(ctx, filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`CREATE TABLE migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE,
		applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)`)
	names, err := filepath.Glob(filepath.Join("..", "..", "src", "common", "migrations", "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range names {
		name := filepath.Base(path)
		if name >= "0031" {
			break
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(body))
		exec("INSERT INTO migrations (name) VALUES (?)", name)
	}
	// The devices table's columns, foreign keys and indexes.
	shape := func() string {
		t.Helper()
		var all []string
		for _, q := range []string{
			"SELECT name||' '||type||' '||\"notnull\"||' '||COALESCE(dflt_value,'')||' '||pk FROM pragma_table_info('devices') ORDER BY cid",
			"SELECT \"from\"||' '||\"table\"||' '||\"to\"||' '||on_delete FROM pragma_foreign_key_list('devices') ORDER BY \"from\"",
			"SELECT name||' '||COALESCE(sql,'') FROM sqlite_master WHERE type='index' AND tbl_name='devices' ORDER BY name",
		} {
			rows, err := db.QueryContext(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var s string
				rows.Scan(&s)
				all = append(all, s)
			}
			rows.Close()
		}
		return strings.Join(all, "\n")
	}
	exec(`INSERT INTO users (id,email,created_at,role) VALUES ('usr_a','a@example.com',1,'owner'),('usr_b','b@example.com',1,'limited')`)
	exec(`INSERT INTO devices (id,name,hostname,arch,public_key,installed,created_at,os,desktop) VALUES ('mch_jump','rack','rack','amd64','k',1,1,'linux',1)`)
	exec(`INSERT INTO devices (id,name,hostname,arch,public_key,created_at,os,jump_server_id,address,port,protocol) VALUES
		('mch_web','switch','switch','','',1,'other','mch_jump','10.0.0.2',443,'web'),
		('mch_ssh','router','router','','',1,'other','mch_jump','10.0.0.3',22,'ssh'),
		('mch_rdp','desktop','desktop','','',1,'other','mch_jump','10.0.0.4',3389,'rdp')`)
	exec(`INSERT INTO device_memberships (user_id,device_id,created_at) VALUES ('usr_b','mch_web',1),('usr_b','mch_ssh',1)`)
	exec(`INSERT INTO audit (ts,method,path,status,device_id) VALUES (1,'GET','/x',200,'mch_web'),(1,'GET','/x',200,'mch_ssh')`)
	// An archived Jump Server, and the Jump Device it carries.
	exec(`INSERT INTO devices (id,name,hostname,arch,public_key,installed,created_at,os,archived_at) VALUES ('mch_old','old','old','amd64','k',1,1,'linux',5)`)
	exec(`INSERT INTO devices (id,name,hostname,arch,public_key,created_at,os,jump_server_id,address,port,protocol) VALUES
		('mch_old_ssh','old-router','old-router','','',1,'other','mch_old','10.0.0.9',22,'ssh')`)
	exec(`INSERT INTO device_memberships (user_id,device_id,created_at) VALUES ('usr_b','mch_old_ssh',1)`)
	exec(`INSERT INTO audit (ts,method,path,status,device_id) VALUES (1,'GET','/x',200,'mch_old')`)
	exec(`INSERT INTO settings (key,value) VALUES ('archive_inactive_days','30')`)
	exec(`INSERT INTO sessions (id,user_id,kind,token_hash,created_at,expires_at) VALUES ('ses_host','usr_a','person','h1',1,9999999999)`)
	exec(`INSERT INTO device_invites (id,device_id,host_session_id,invited_by_id,name,token_hash,created_at) VALUES
		('inv_web','mch_web','ses_host','usr_a','Guest','t1',1),('inv_ssh','mch_ssh','ses_host','usr_a','Guest','t2',1)`)
	exec(`INSERT INTO sessions (id,kind,via,token_hash,created_at,expires_at,invite_id) VALUES
		('ses_guest_web','guest','link','h2',1,9999999999,'inv_web'),('ses_guest_ssh','guest','link','h3',1,9999999999,'inv_ssh')`)
	exec(`INSERT INTO mcp_sessions (id,session_id,held_device_id,held_channel_id,instructions_device_id,created_at,last_used_at) VALUES
		('mcs_held','ses_host','mch_web','chn_1','mch_web',1,1),('mcs_guest','ses_guest_web',NULL,NULL,NULL,1,1),
		('mcs_ssh','ses_host','mch_ssh','chn_2','mch_ssh',1,1)`)

	done, err := common.Migrate(ctx, db)
	if err != nil || len(done) < 3 || done[0] != "0031_no_web_jump_devices.sql" || done[1] != "0032_web_jump_devices_again.sql" || done[2] != "0033_no_archived_devices.sql" {
		t.Fatalf("applied %v: %v", done, err)
	}
	if after := shape(); strings.Contains(after, "archived_at") || strings.Contains(after, "protocol") {
		t.Errorf("devices is\n%s", after)
	}
	count := func(q string) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	for q, want := range map[string]int{
		"SELECT COUNT(*) FROM devices WHERE id IN ('mch_jump','mch_ssh','mch_rdp')": 3,
		"SELECT COUNT(*) FROM devices WHERE id='mch_web'":                           0,
		"SELECT COUNT(*) FROM device_connections WHERE protocol='web'":              0,
		"SELECT COUNT(*) FROM device_connections WHERE id='con_jump' AND device_id='mch_jump' AND name='Daemon' AND protocol='daemon' AND desktop=1 AND os='linux' AND public_key='k'": 1,
		"SELECT COUNT(*) FROM device_connections WHERE id='con_rdp' AND device_id='mch_rdp' AND name='RDP' AND jump_server_id='mch_jump' AND port=3389":                                1,
		"SELECT COUNT(*) FROM device_connections WHERE id='con_ssh' AND name='SSH' AND address='10.0.0.3'":                                                                             1,
		"SELECT COUNT(*) FROM pragma_foreign_key_list('device_connections') WHERE \"from\"='jump_server_id' AND \"table\"='devices' AND on_delete='CASCADE'":                           1,
		"SELECT COUNT(*) FROM device_memberships WHERE device_id='mch_web'":                                                                                                            0,
		"SELECT COUNT(*) FROM device_memberships WHERE device_id='mch_ssh'":                                                                                                            1,
		"SELECT COUNT(*) FROM audit WHERE device_id='mch_web'":                                                                                                                         0,
		"SELECT COUNT(*) FROM audit WHERE device_id='mch_ssh'":                                                                                                                         1,
		"SELECT COUNT(*) FROM device_invites WHERE id='inv_web'":                                                                                                                       0,
		"SELECT COUNT(*) FROM sessions WHERE id IN ('ses_host','ses_guest_ssh')":                                                                                                       2,
		"SELECT COUNT(*) FROM sessions WHERE id='ses_guest_web'":                                                                                                                       0,
		"SELECT COUNT(*) FROM mcp_sessions WHERE id='mcs_guest'":                                                                                                                       0,
		"SELECT COUNT(*) FROM mcp_sessions WHERE id='mcs_held' AND held_device_id IS NULL AND held_channel_id IS NULL AND instructions_device_id IS NULL":                              1,
		"SELECT COUNT(*) FROM mcp_sessions WHERE id='mcs_ssh' AND held_device_id='mch_ssh' AND instructions_device_id='mch_ssh'":                                                       1,
		"SELECT COUNT(*) FROM devices WHERE id IN ('mch_old','mch_old_ssh')":                                                                                                           0,
		"SELECT COUNT(*) FROM device_memberships WHERE device_id='mch_old_ssh'":                                                                                                        0,
		"SELECT COUNT(*) FROM audit WHERE device_id='mch_old'":                                                                                                                         1,
		"SELECT COUNT(*) FROM settings WHERE key='delete_inactive_days' AND value='30'":                                                                                                1,
	} {
		if got := count(q); got != want {
			t.Errorf("%s: %d, want %d", q, got, want)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO device_connections (id,device_id,name,protocol,jump_server_id,address,port,created_at) VALUES
		('con_web2','mch_rdp','HTTPS','https','mch_jump','10.0.0.5',443,1)`); err != nil {
		t.Errorf("an https connection was refused: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO device_connections (id,device_id,name,protocol,jump_server_id,address,port,created_at) VALUES
		('con_ftp','mch_rdp','FTP','ftp','mch_jump','10.0.0.6',21,1)`); err == nil {
		t.Error("an ftp connection went in")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO device_connections (id,device_id,name,protocol,public_key,created_at) VALUES
		('con_second','mch_jump','Second','daemon','k2',1)`); err == nil {
		t.Error("a second daemon went in")
	}
	// A Device deleted still takes what points at it, and a Jump Server the
	// Jump Devices it carries.
	exec("DELETE FROM devices WHERE id='mch_ssh'")
	if n := count("SELECT COUNT(*) FROM device_memberships WHERE device_id='mch_ssh'"); n != 0 {
		t.Errorf("%d memberships left", n)
	}
	exec("DELETE FROM devices WHERE id='mch_jump'")
	if n := count("SELECT COUNT(*) FROM device_connections WHERE jump_server_id='mch_jump' OR device_id='mch_jump'"); n != 0 {
		t.Errorf("%d connections left", n)
	}
}

// 0034 keeps each join code and has it go with its Segment or its Policy:
// deleting either deletes the codes naming it, and nothing else.
func TestJoinCodesGoWithTheirSegmentAndPolicy(t *testing.T) {
	ctx := context.Background()
	db, err := common.OpenStore(ctx, filepath.Join(t.TempDir(), "codes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`CREATE TABLE migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE,
		applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)`)
	names, err := filepath.Glob(filepath.Join("..", "..", "src", "common", "migrations", "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range names {
		name := filepath.Base(path)
		if name >= "0034" {
			break
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(body))
		exec("INSERT INTO migrations (name) VALUES (?)", name)
	}
	exec(`INSERT INTO policies (id,name,updated_at) VALUES ('pol_a','A',1),('pol_b','B',1)`)
	exec(`INSERT INTO segments (id,name,created_at,updated_at) VALUES ('seg_a','A',1,1),('seg_b','B',1,1)`)
	exec(`INSERT INTO join_codes (code,label,segment_id,policy_id,kind,created_at,expires_at) VALUES
		(100000001,'lab','seg_a','pol_a','permanent',1,1),(100000002,NULL,'seg_b','pol_b','permanent',1,1),
		(100003,NULL,'seg_b','pol_a','temporary',1,9)`)
	if done, err := common.Migrate(ctx, db); err != nil || len(done) == 0 || done[0] != "0034_join_codes_go_with_segment_and_policy.sql" {
		t.Fatalf("applied %v: %v", done, err)
	}
	codes := func() string {
		t.Helper()
		var s string
		if err := db.QueryRowContext(ctx, "SELECT COALESCE(GROUP_CONCAT(code||' '||COALESCE(label,'')||' '||segment_id||' '||policy_id||' '||kind||' '||expires_at, ','),'') FROM (SELECT * FROM join_codes ORDER BY code)").Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if got := codes(); got != "100003  seg_b pol_a temporary 9,100000001 lab seg_a pol_a permanent 1,100000002  seg_b pol_b permanent 1" {
		t.Fatalf("kept %q", got)
	}
	exec("DELETE FROM segments WHERE id='seg_a'")
	if got := codes(); got != "100003  seg_b pol_a temporary 9,100000002  seg_b pol_b permanent 1" {
		t.Fatalf("a Segment deleted left %q", got)
	}
	exec("DELETE FROM policies WHERE id='pol_a'")
	if got := codes(); got != "100000002  seg_b pol_b permanent 1" {
		t.Fatalf("a Policy deleted left %q", got)
	}
}

// 0039 has each Web connection say what it speaks: http on port 80 or 8080,
// https on any other. Nothing else about it changes, and web is refused after.
func TestWebIsHTTPOrHTTPS(t *testing.T) {
	ctx := context.Background()
	db, err := common.OpenStore(ctx, filepath.Join(t.TempDir(), "web.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`CREATE TABLE migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE,
		applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)`)
	names, err := filepath.Glob(filepath.Join("..", "..", "src", "common", "migrations", "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range names {
		name := filepath.Base(path)
		if name >= "0039" {
			break
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(body))
		exec("INSERT INTO migrations (name) VALUES (?)", name)
	}
	exec(`INSERT INTO devices (id,name,created_at) VALUES ('mch_jump','jump',1),('mch_kvm','kvm',1)`)
	exec(`INSERT INTO device_connections (id,device_id,name,protocol,public_key,created_at) VALUES ('con_jump','mch_jump','Daemon','daemon','k',1)`)
	exec(`INSERT INTO device_connections (id,device_id,name,protocol,address,port,jump_server_id,online_since,created_at) VALUES
		('con_plain','mch_kvm','Web','web','10.0.0.5',80,'mch_jump',5,1),
		('con_alt','mch_kvm','Web','web','10.0.0.5',8080,'mch_jump',NULL,1),
		('con_tls','mch_kvm','Console','web','10.0.0.5',443,'mch_jump',NULL,1),
		('con_ssh','mch_kvm','SSH','ssh','10.0.0.5',22,'mch_jump',NULL,1)`)
	if done, err := common.Migrate(ctx, db); err != nil || len(done) == 0 || done[0] != "0039_http_https_and_path.sql" {
		t.Fatalf("applied %v: %v", done, err)
	}
	var got string
	if err := db.QueryRowContext(ctx, `SELECT GROUP_CONCAT(id||' '||name||' '||protocol||' '||port||' '||COALESCE(online_since,'-')||' '||COALESCE(path,'-'), ',')
		FROM (SELECT * FROM device_connections WHERE jump_server_id='mch_jump' ORDER BY id)`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "con_alt Web http 8080 - -,con_plain Web http 80 5 -,con_ssh SSH ssh 22 - -,con_tls Console https 443 - -"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO device_connections (id,device_id,name,protocol,address,port,jump_server_id,created_at) VALUES
		('con_web','mch_kvm','Web','web','10.0.0.5',443,'mch_jump',1)`); err == nil {
		t.Error("a web connection went in")
	}
	exec(`INSERT INTO device_connections (id,device_id,name,protocol,address,port,path,jump_server_id,created_at) VALUES
		('con_path','mch_kvm','HTTPS','https','10.0.0.5',443,'/x','mch_jump',1)`)
	exec("DELETE FROM devices WHERE id='mch_jump'")
	var left int
	db.QueryRowContext(ctx, "SELECT COUNT(*) FROM device_connections").Scan(&left)
	if left != 0 {
		t.Errorf("%d connections left after their Jump Server went", left)
	}
}
