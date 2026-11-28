// Members: the statements behind /api/members: who is in, and with which role,
// and each member's own account: their Sessions and their 2FA.

package data

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// membersCols are a member as the list answers one: their account, the id
// under the name user_id, and the ids of what they were given.
const membersCols = "users.id AS user_id,users.email,users.first_name,users.last_name,users.role,users.added_by_id,users.created_at,users.last_login_at," +
	"users.disabled_at,users.active_from,users.active_until,users.new_segments,users.new_policies," +
	"(SELECT json_group_array(segment_memberships.segment_id) FROM segment_memberships WHERE segment_memberships.user_id=users.id) AS segment_ids," +
	"(SELECT json_group_array(policy_memberships.policy_id) FROM policy_memberships WHERE policy_memberships.user_id=users.id) AS policy_ids," +
	"(SELECT json_group_array(device_memberships.device_id) FROM device_memberships WHERE device_memberships.user_id=users.id) AS device_ids"

// MembersGrants are a member row's lists of ids.
var MembersGrants = []string{"segment_ids", "policy_ids", "device_ids"}

// MembersList is the members, for who, narrowed by scope.
func MembersList(who common.Viewer, scope []common.Expr) common.ListOf {
	return common.ListOf{Name: "members", From: "users", Cols: membersCols, Scope: scope, Sort: "email", Viewer: who,
		Arrays: MembersGrants, Unresolved: []string{"user_id"}}
}

// MembersInvitable is the members an invite to the Device could name: enabled,
// inside their time frame, and not reaching it already. Each is who they are
// and nothing of their membership, for whoever may invite.
func MembersInvitable(deviceID string, who common.Viewer) common.ListOf {
	return common.ListOf{Name: "members", From: "users", Cols: "users.id AS user_id,users.email,users.first_name,users.last_name",
		Scope: []common.Expr{common.TableOf("users.id IN (SELECT users.id ", deviceInvitable(deviceID), ")")},
		Sort:  "email", Viewer: who, Unresolved: []string{"user_id"}}
}

// Grant is a table that gives a member one kind of record: Segments,
// Policies or Devices.
type Grant struct{ Table, Col, Records string }

var (
	// GrantSegments are the Segments each member was given.
	GrantSegments = Grant{"segment_memberships", "segment_id", "segments"}
	// GrantPolicies are the Policies each member was given.
	GrantPolicies = Grant{"policy_memberships", "policy_id", "policies"}
	// GrantDevices are the Devices assigned to each member.
	GrantDevices = Grant{"device_memberships", "device_id", "devices"}
)

// GrantGiven is the members given id, as a condition on users.
func GrantGiven(g Grant, id string) common.Expr {
	return common.TableOf("EXISTS (SELECT 1 FROM "+g.Table+" WHERE "+g.Table+".user_id=users.id AND "+g.Table+"."+g.Col+"=", common.Bound(id), ")")
}

// GrantAdd gives a member a record; giving one already given is no error.
func GrantAdd(ctx context.Context, db *sql.DB, g Grant, userID, id string) error {
	_, err := db.ExecContext(ctx, "INSERT OR IGNORE INTO "+g.Table+" (user_id,"+g.Col+",created_at) VALUES (?,?,?)", userID, id, common.Now())
	return err
}

// GrantRead is one grant's row.
func GrantRead(ctx context.Context, db *sql.DB, g Grant, userID, id string) (*common.Row, error) {
	return common.One(ctx, db, "SELECT user_id,"+g.Col+",created_at FROM "+g.Table+" WHERE user_id=? AND "+g.Col+"=?", userID, id)
}

// GrantExists is whether the member was given the record.
func GrantExists(ctx context.Context, db *sql.DB, g Grant, userID, id string) (bool, error) {
	return common.Exists(ctx, db, "SELECT 1 FROM "+g.Table+" WHERE user_id=? AND "+g.Col+"=?", userID, id)
}

// GrantRemove takes the record away from the member.
func GrantRemove(ctx context.Context, db *sql.DB, g Grant, userID, id string) error {
	_, err := db.ExecContext(ctx, "DELETE FROM "+g.Table+" WHERE user_id=? AND "+g.Col+"=?", userID, id)
	return err
}

// MembersTaken is whether an account, which is a member, has the address.
func MembersTaken(ctx context.Context, db *sql.DB, address string) (bool, error) {
	return common.Exists(ctx, db, "SELECT 1 FROM users WHERE email=?", address)
}

// MembersNew is a member to add: their account, with its role.
type MembersNew struct {
	UserID, Address, FirstName, LastName string
	// PasswordHash is empty where people sign in through single sign-on.
	PasswordHash string
	Role         common.Role
	AddedBy      string
	// Given is new_segments and new_policies.
	Given int
}

// MembersAdd writes a member's account, and gives them every Segment and
// Policy there is where they take new ones, in one write.
func MembersAdd(ctx context.Context, db *sql.DB, m MembersNew) error {
	return recordsTx(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO users (id,email,first_name,last_name,password_hash,created_at,role,added_by_id,new_segments,new_policies)
			VALUES (?,?,?,?,NULLIF(?,''),?,?,?,?,?)`, m.UserID, m.Address, m.FirstName, m.LastName, m.PasswordHash, common.Now(), m.Role, m.AddedBy, m.Given, m.Given); err != nil {
			return common.Unique(err, "Member")
		}
		return GiveMember(ctx, tx, m.UserID)
	})
}

// MembersResetTwoFactor clears a person's TOTP, and any sign-in they have
// open, so the next one starts from what the settings ask.
func MembersResetTwoFactor(ctx context.Context, db *sql.DB, userID string) error {
	_, err := db.ExecContext(ctx, `UPDATE users SET totp_secret=NULL,totp_pending=NULL,totp_used_step=NULL,
		step_hash=NULL,step_expires_at=NULL,code_hash=NULL,code_expires_at=NULL,code_tries=0 WHERE id=?`, userID)
	return err
}

// GiveMember gives a member added every Segment and Policy there is, where
// they take new ones.
func GiveMember(ctx context.Context, q common.Querier, userID string) error {
	if _, err := q.ExecContext(ctx, `INSERT OR IGNORE INTO segment_memberships (user_id,segment_id,created_at)
		SELECT users.id, segments.id, unixepoch()
		FROM users JOIN segments
		WHERE users.id=? AND users.new_segments=1`, userID); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `INSERT OR IGNORE INTO policy_memberships (user_id,policy_id,created_at)
		SELECT users.id, policies.id, unixepoch()
		FROM users JOIN policies
		WHERE users.id=? AND users.new_policies=1`, userID)
	return err
}

// giveSegment gives a Segment made to every member who takes new ones.
func giveSegment(ctx context.Context, q common.Querier, segmentID string) error {
	_, err := q.ExecContext(ctx, `INSERT OR IGNORE INTO segment_memberships (user_id,segment_id,created_at)
		SELECT id, ?, unixepoch() FROM users WHERE new_segments=1`, segmentID)
	return err
}

// givePolicy gives a Policy made to every member who takes new ones.
func givePolicy(ctx context.Context, q common.Querier, policyID string) error {
	_, err := q.ExecContext(ctx, `INSERT OR IGNORE INTO policy_memberships (user_id,policy_id,created_at)
		SELECT id, ?, unixepoch() FROM users WHERE new_policies=1`, policyID)
	return err
}

// MembersRow is one member as their routes answer them.
func MembersRow(ctx context.Context, db *sql.DB, userID string) (*common.Row, error) {
	row, err := common.One(ctx, db, "SELECT "+membersCols+" FROM users WHERE users.id=?", userID)
	common.Arrays(row, MembersGrants...)
	return row, err
}

// MembersRole is the role userID holds, and whether they hold one.
func MembersRole(ctx context.Context, db *sql.DB, userID string) (common.Role, bool, error) {
	var role common.Role
	err := db.QueryRowContext(ctx, "SELECT role FROM users WHERE id=?", userID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return role, true, nil
}

// MembersSetRole writes a member's role. unframed takes any time frame away
// with it.
func MembersSetRole(ctx context.Context, db *sql.DB, userID string, role common.Role, unframed bool) error {
	q := "UPDATE users SET role=? WHERE id=?"
	if unframed {
		q = "UPDATE users SET role=?,active_from=NULL,active_until=NULL WHERE id=?"
	}
	_, err := db.ExecContext(ctx, q, role, userID)
	return err
}

// MembersSetNew writes the columns p puts on a member.
func MembersSetNew(ctx context.Context, db *sql.DB, userID string, p common.Patch) error {
	_, err := db.ExecContext(ctx, "UPDATE users SET "+p.Set()+" WHERE id=?", append(p.Args, userID)...)
	return err
}

// MembersFrame is a member's time frame as it stands.
func MembersFrame(ctx context.Context, db *sql.DB, userID string) (common.Frame, error) {
	var f common.Frame
	err := db.QueryRowContext(ctx, "SELECT active_from,active_until FROM users WHERE id=?", userID).
		Scan(&f.From, &f.Until)
	return f, err
}

// MembersSetFrame writes a member's time frame.
func MembersSetFrame(ctx context.Context, db *sql.DB, userID string, from, until sql.NullInt64) error {
	_, err := db.ExecContext(ctx, "UPDATE users SET active_from=?,active_until=? WHERE id=?", from, until, userID)
	return err
}

// MembersSetDisabled writes when a member was disabled, or null for one open
// again.
func MembersSetDisabled(ctx context.Context, db *sql.DB, userID string, at any) error {
	_, err := db.ExecContext(ctx, "UPDATE users SET disabled_at=? WHERE id=?", at, userID)
	return err
}

// MembersEndSessions ends a member's Sessions.
func MembersEndSessions(ctx context.Context, db *sql.DB, userID string) error {
	_, err := common.End(ctx, db, "user_id=?", userID)
	return err
}

// MembersIsActive is whether userID is a member neither disabled nor outside
// their time frame.
func MembersIsActive(ctx context.Context, db *sql.DB, userID string) (bool, error) {
	inside := common.Framed("users", common.Now())
	return common.Exists(ctx, db, "SELECT 1 FROM users WHERE id=? AND disabled_at IS NULL AND "+inside.SQL,
		append([]any{userID}, inside.Args...)...)
}

// MembersTransfer makes to the owner and from an admin, in one write.
func MembersTransfer(ctx context.Context, db *sql.DB, from, to string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"UPDATE users SET role='admin' WHERE id=?", []any{from}},
		// An Owner has no time frame. What they were given stays theirs.
		{"UPDATE users SET role='owner',active_from=NULL,active_until=NULL WHERE id=?", []any{to}},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MembersRemove takes a member out in one write: the temporary sessions
// their codes started deleted (nobody else reaches them), their personal
// Devices deleted and their other installed ones made nobody's (each stays
// in its Segment), and their account deleted, which takes with it their
// Sessions, identities, codes, what they were given and the invites they
// were sent.
func MembersRemove(ctx context.Context, db *sql.DB, userID string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM devices WHERE devices.owner_id=? AND devices.id IN
			(SELECT device_connections.device_id FROM device_connections WHERE device_connections.protocol='daemon' AND device_connections.installed=0)`, []any{userID}},
		// Their personal Devices are reached by nobody else, so they go: each
		// is told so once this commits, and takes itself off its computer.
		{"DELETE FROM devices WHERE owner_id=? AND segment_id IS NULL", []any{userID}},
		{"UPDATE devices SET owner_id=NULL WHERE owner_id=? AND segment_id IS NOT NULL", []any{userID}},
		{"DELETE FROM users WHERE id=?", []any{userID}},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UserSetName sets the person's first and last name.
func UserSetName(ctx context.Context, db *sql.DB, userID, first, last string) error {
	_, err := db.ExecContext(ctx, "UPDATE users SET first_name=?,last_name=? WHERE id=?", first, last, userID)
	return err
}

// UserEndAllSessions ends every browser's and every agent's Session the person
// holds.
func UserEndAllSessions(ctx context.Context, db *sql.DB, userID string) error {
	_, err := common.End(ctx, db, "user_id=? AND (kind='person' OR ("+common.AnAgent+"))", userID)
	return err
}

// UserEndBrowserSession ends the person Session with this token hash.
func UserEndBrowserSession(ctx context.Context, db *sql.DB, hash string) error {
	_, err := common.End(ctx, db, "kind='person' AND token_hash=?", hash)
	return err
}

// UserSetPending keeps a TOTP secret being set up, sealed, replacing the one
// there.
func UserSetPending(ctx context.Context, db *sql.DB, userID, sealed string) error {
	_, err := db.ExecContext(ctx, "UPDATE users SET totp_pending=? WHERE id=?", sealed, userID)
	return err
}

// UserSaveTOTP makes the secret being set up the person's, by the statement
// that proves it is still the one a code was checked against, with the step
// that code used. The answer is whether it did.
func UserSaveTOTP(ctx context.Context, db *sql.DB, userID, sealed string, step int64) (bool, error) {
	res, err := db.ExecContext(ctx, "UPDATE users SET totp_secret=totp_pending,totp_pending=NULL,totp_used_step=? WHERE id=? AND totp_pending=? AND totp_secret IS NULL",
		step, userID, sealed)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n != 0, nil
}

// UserUseTOTP spends a step by the statement that proves nothing has spent it
// or a later one, and the answer is whether it did: two of the same code at
// once, one goes.
func UserUseTOTP(ctx context.Context, db *sql.DB, userID string, step int64) (bool, error) {
	res, err := db.ExecContext(ctx, "UPDATE users SET totp_used_step=? WHERE id=? AND (totp_used_step IS NULL OR totp_used_step<?)", step, userID, step)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n != 0, nil
}

// UserClearTOTP takes TOTP off an account, and any setup open.
func UserClearTOTP(ctx context.Context, db *sql.DB, userID string) error {
	_, err := db.ExecContext(ctx, "UPDATE users SET totp_secret=NULL,totp_pending=NULL,totp_used_step=NULL WHERE id=?", userID)
	return err
}

// UserPasswordHash is an account's password hash, empty where it has none.
func UserPasswordHash(ctx context.Context, db *sql.DB, userID string) (string, error) {
	var hash sql.NullString
	err := db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id=?", userID).Scan(&hash)
	return hash.String, err
}

// UserSetPassword writes an account's password hash and ends every person
// Session of theirs but the one that changed it.
func UserSetPassword(ctx context.Context, db *sql.DB, userID, sessionID, hash string) error {
	if _, err := db.ExecContext(ctx, "UPDATE users SET password_hash=? WHERE id=?", hash, userID); err != nil {
		return err
	}
	_, err := common.End(ctx, db, "user_id=? AND kind='person' AND id<>?", userID, sessionID)
	return err
}
