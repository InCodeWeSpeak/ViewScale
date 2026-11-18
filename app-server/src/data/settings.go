// Settings: the statements behind /api/settings: the settings, one row a key,
// made at first start, and changing them.

package data

import (
	"context"
	"database/sql"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// SettingsUpdate writes the instructions p puts, in one write: they are the
// organization's own record under /api/instructions rather than a panel.
func SettingsUpdate(ctx context.Context, db *sql.DB, p common.Patch) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, key := range p.Cols {
		if err := settingsSet(ctx, tx, key, p.Args[i]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SettingsSet writes one setting as its value, checked against what the key
// holds: none takes its row away, so it reads as its default.
func SettingsSet(ctx context.Context, db *sql.DB, key string, value any) error {
	return settingsSet(ctx, db, key, value)
}

func settingsSet(ctx context.Context, db common.Querier, key string, value any) error {
	v, err := common.SettingValue(key, value)
	if err != nil {
		return err
	}
	if v == nil {
		_, err = db.ExecContext(ctx, "DELETE FROM settings WHERE key=?", key)
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO settings (key,value,updated_at) VALUES (?,?,?)
		ON CONFLICT (key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, key, v, common.Now())
	return err
}

// SettingsEndSignedOut ends the Sessions a change of sign-in leaves out.
// Whatever is no longer taken is signed out, and a new provider signs out
// everything the old one let in. A guest came in by a link, which no sign-in
// names, and is left to its invite.
func SettingsEndSignedOut(ctx context.Context, db *sql.DB, ways string, moved bool) error {
	movedFlag := 0
	if moved {
		movedFlag = 1
	}
	_, err := common.End(ctx, db, "kind<>'guest' AND ((' '||?||' ') NOT LIKE ('% '||via||' %') OR (? AND via='sso'))",
		ways, movedFlag)
	return err
}

// SettingsExist is whether the app server has been started before: whether
// it has an owner, which first start makes and nothing takes away.
func SettingsExist(ctx context.Context, db *sql.DB) (bool, error) {
	return common.Exists(ctx, db, "SELECT 1 FROM users WHERE role='owner'")
}

// SettingsCreate writes the settings: the account at email
// and with passwordHash, as a member and the owner, a Policy named Default
// Policy and a Segment named Default Segment, so the first code has a Segment
// and a Policy to name, all or none of it. The two are not tied: a code names
// each. The Policy's hash is worked out before anything can join on it.
func SettingsCreate(ctx context.Context, db *sql.DB, email, passwordHash string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	policyID, segmentID := common.NewID("pol"), common.NewID("seg")
	t := common.Now()
	if _, err := tx.ExecContext(ctx, `INSERT INTO users (id,email,password_hash,created_at,role) VALUES (?,?,?,?,'owner')
		ON CONFLICT (email) DO UPDATE SET password_hash=excluded.password_hash,role='owner'`, common.NewID("usr"), email, passwordHash, t); err != nil {
		return err
	}
	var ownerID string
	if err := tx.QueryRowContext(ctx, "SELECT id FROM users WHERE email=?", email).Scan(&ownerID); err != nil {
		return err
	}
	for _, s := range []struct {
		q    string
		args []any
	}{
		// The first owner added themselves.
		{"UPDATE users SET added_by_id=id WHERE id=?", []any{ownerID}},
		// Everything is allowed, for people and agents alike, so a new
		// install works before anybody has written a Policy; tightening it is
		// the owner's. Route Appliances is no audience's, and stays off. A
		// Policy added later starts from the column defaults instead.
		{`INSERT INTO policies (id,name,description,
		    person_connect,person_commands,person_screen_view,person_screen_control,person_files,person_elevate,person_instruction,
		    agent_connect,agent_commands,agent_screen_view,agent_screen_control,agent_elevate,agent_instruction,updated_at)
		  VALUES (?,'Default Policy',NULL,'allow','allow','allow','allow','allow','allow',NULL,'allow','allow','allow','allow','allow',NULL,?)`,
			[]any{policyID, t}},
		{"INSERT INTO segments (id,name,created_at,updated_at) VALUES (?,'Default Segment',?,?)", []any{segmentID, t, t}},
	} {
		if _, err := tx.ExecContext(ctx, s.q, s.args...); err != nil {
			return err
		}
	}
	// Every setting with a default is written as it, so the table says what
	// the app server started with.
	for _, k := range common.SettingKeys {
		if k.Default == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO settings (key,value,updated_at) VALUES (?,?,?)", k.Key, k.Default, t); err != nil {
			return err
		}
	}
	if err := GiveMember(ctx, tx, ownerID); err != nil {
		return err
	}
	if _, err := common.Rehash(ctx, tx, policyID); err != nil {
		return err
	}
	return tx.Commit()
}
