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

// SettingsMailTo is the address of the account at userID, for a test message.
func SettingsMailTo(ctx context.Context, db *sql.DB, userID string) (string, error) {
	var email string
	err := db.QueryRowContext(ctx, "SELECT users.email FROM users WHERE users.id=?", userID).Scan(&email)
	return email, err
}

// SettingsEndSignedOut ends the Sessions a change of sign-in leaves out.
// Whatever way in is no longer among ways is signed out, and so is
// everything a way in among moved let in, a provider whose identity changed;
// both are space-separated. A guest came in by a link, which no sign-in
// names, and is left to its invite.
func SettingsEndSignedOut(ctx context.Context, db *sql.DB, ways, moved string) error {
	_, err := common.End(ctx, db, "kind<>'guest' AND ((' '||?||' ') NOT LIKE ('% '||via||' %') OR (' '||?||' ') LIKE ('% '||via||' %'))",
		ways, moved)
	return err
}

// SettingsExist is whether the app server has any account. With none, the next
// start makes the owner from OWNER_EMAIL.
func SettingsExist(ctx context.Context, db *sql.DB) (bool, error) {
	return common.Exists(ctx, db, "SELECT 1 FROM users")
}

// SettingsCreate adds the account at email, with passwordHash, as the owner
// and a member, into a users table with nobody in it. On a first start, with no Policy or Segment yet,
// it also writes a Policy named Default Policy and a Segment named Default
// Segment, so the first code has a Segment and a Policy to name, and every
// setting with a default. All or none of it. The Policy's hash is worked out
// before anything can join on it.
func SettingsCreate(ctx context.Context, db *sql.DB, email, passwordHash string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ownerID, policyID, segmentID := common.NewID("usr"), common.NewID("pol"), common.NewID("seg")
	t := common.Now()
	if _, err := tx.ExecContext(ctx, `INSERT INTO users (id,email,password_hash,created_at,role) VALUES (?,?,?,?,'owner')`,
		ownerID, email, passwordHash, t); err != nil {
		return err
	}
	started, err := common.Exists(ctx, tx, "SELECT 1 FROM policies UNION ALL SELECT 1 FROM segments")
	if err != nil {
		return err
	}
	// The owner added themselves.
	if _, err := tx.ExecContext(ctx, "UPDATE users SET added_by_id=id WHERE id=?", ownerID); err != nil {
		return err
	}
	// Started before, and every account deleted since: the owner is all that
	// is missing.
	if started {
		return finish(ctx, tx, ownerID)
	}
	for _, s := range []struct {
		q    string
		args []any
	}{
		// Everything is allowed, for people and agents alike, so a new
		// install works before anybody has written a Policy; tightening it is
		// the owner's. Jump Server is no audience's, and stays off. A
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
	if _, err := common.Rehash(ctx, tx, policyID); err != nil {
		return err
	}
	return finish(ctx, tx, ownerID)
}

// finish gives the owner what members are given, turns the password on and
// every other way in off, so the owner made from OWNER_PASSWORD can sign in
// with it, and commits. A provider is kept, off, for later.
func finish(ctx context.Context, tx *sql.Tx, ownerID string) error {
	if err := GiveMember(ctx, tx, ownerID); err != nil {
		return err
	}
	kept, err := common.SettingRead(ctx, tx, "sign_in")
	if err != nil {
		return err
	}
	in := common.SignInOf(kept.String)
	in.Password.Enabled, in.SSO.Enabled, in.IAP.Enabled = true, false, false
	if err := settingsSet(ctx, tx, "sign_in", in); err != nil {
		return err
	}
	return tx.Commit()
}
