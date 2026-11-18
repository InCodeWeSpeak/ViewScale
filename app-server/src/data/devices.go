// Devices: the statements behind /api/devices: the Devices and their
// records, the writes of a channel opening, an agent's hold
// on a Device, and a Device's invites.

package data

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// DeviceList is the list of the Devices c reaches. With admin
// the code each Device joined with is answered; without it, that code only
// narrows the list.
func DeviceList(c *common.Caller, admin bool) common.ListOf {
	reach := c.Reachable("devices", true)
	cols := strings.Split(common.DeviceCols, ",")
	cols = append(cols, "session", "shared_by", "routes")
	// The names of its Policy, Group and Segment sort the list, and a search
	// with resolve finds a Device by them.
	named := ",devices.policy_name,devices.group_name,devices.segment_name"
	also := "devices.owner_name,devices.owner_email,devices.join_code" + named
	if admin {
		cols = append(cols, "join_code")
		also = "devices.owner_name,devices.owner_email" + named
	}
	for i, col := range cols {
		cols[i] = "devices." + col
	}
	// A Device reached only because somebody connected to it shared it says
	// who did, as shared_by, worked out for this caller. A search finds a
	// personal Device by its owner's name or address too.
	shared := c.SharedBy("devices")
	scope := []common.Expr{{SQL: strings.TrimPrefix(reach.SQL, " AND "), Args: reach.Args}}
	from := common.TableOf("(SELECT devices.*, ", shared, ` AS shared_by,
		(SELECT `+common.UserNameSQL+` FROM users WHERE users.id=devices.owner_id) AS owner_name,
		(SELECT users.email FROM users WHERE users.id=devices.owner_id) AS owner_email,
		(SELECT policies.name FROM policies WHERE policies.id=devices.policy_id) AS policy_name,
		(SELECT groups.name FROM groups WHERE groups.id=devices.group_id) AS group_name,
		(SELECT segments.name FROM segments WHERE segments.id=devices.segment_id) AS segment_name FROM `+common.DeviceFrom+") AS devices")
	return common.ListOf{
		Name: "devices", From: from.SQL, FromArgs: from.Args, Cols: strings.Join(cols, ","), Also: also,
		Scope: scope, Sort: "name", Viewer: common.ViewerOf(c), Flags: []string{"session", "routes"},
	}
}

// DeviceSweep takes away the archived Devices for either reason enough on
// its own: archived before cutoff, or not among the keep most recently
// archived, with their activity.
func DeviceSweep(ctx context.Context, db *sql.DB, cutoff int64, keep int) error {
	doomed := `SELECT id FROM devices WHERE archived_at IS NOT NULL
		AND (archived_at<?1 OR id NOT IN (
		  SELECT id FROM devices WHERE archived_at IS NOT NULL ORDER BY archived_at DESC LIMIT ?2))
		ORDER BY archived_at LIMIT 1000`
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{"DELETE FROM audit WHERE device_id IN (" + doomed + ")", "DELETE FROM devices WHERE id IN (" + doomed + ")"} {
		if _, err := tx.ExecContext(ctx, q, cutoff, keep); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeviceArchiveInactive archives, at now, every installed Device that is
// offline and has been since before cutoff, or was never online and was made
// before it. An Appliance and a session are left alone.
func DeviceArchiveInactive(ctx context.Context, db *sql.DB, cutoff, now int64) error {
	_, err := db.ExecContext(ctx, `UPDATE devices SET archived_at=?,public_ip=NULL,local_ips=NULL
		WHERE archived_at IS NULL AND installed=1 AND protocol IS NULL
		AND COALESCE(offline_since,created_at)<? AND (online_since IS NULL OR online_since<COALESCE(offline_since,0))`, now, cutoff)
	return err
}

// DeviceArchive marks the Device archived at now and clears its addresses.
func DeviceArchive(ctx context.Context, db *sql.DB, id string, now int64) error {
	_, err := db.ExecContext(ctx, "UPDATE devices SET archived_at=?,public_ip=NULL,local_ips=NULL WHERE id=?", now, id)
	return err
}

// DeviceUpdate writes the patch to the Device.
func DeviceUpdate(ctx context.Context, db *sql.DB, id string, p common.Patch) error {
	_, err := db.ExecContext(ctx, "UPDATE devices SET "+p.Set()+" WHERE id=?", append(p.Args, id)...)
	return err
}

// DeviceDelete deletes the Device and its activity together.
func DeviceDelete(ctx context.Context, db *sql.DB, id string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{"DELETE FROM audit WHERE device_id=?", "DELETE FROM devices WHERE id=?"} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DevicePersonalCount is how many live installed Devices userID owns: a
// session or an Appliance is not installed, and counts toward nothing.
func DevicePersonalCount(ctx context.Context, db *sql.DB, userID string) (int64, error) {
	return common.Count(ctx, db, "SELECT COUNT(*) FROM devices WHERE owner_id=? AND archived_at IS NULL AND installed=1", userID)
}

// ConnectGuestDevice is the Device, read without reach, or nil.
func ConnectGuestDevice(ctx context.Context, db *sql.DB, deviceID string) (*common.Row, error) {
	return common.One(ctx, db, "SELECT "+common.DeviceCols+" FROM "+common.DeviceFrom+" WHERE devices.id=?", deviceID)
}

// ConnectOpened writes a client's channel opening in one transaction: its
// trail row, and last_accessed_at when connected.
func ConnectOpened(ctx context.Context, db *sql.DB, call *common.Call, row common.TrailRow, connected bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := common.WriteTrail(ctx, tx, call, row); err != nil {
		return err
	}
	if connected {
		if _, err := tx.ExecContext(ctx, "UPDATE devices SET last_accessed_at=? WHERE id=?", common.Now(), row.DeviceID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func connectInstruction(ctx context.Context, db *sql.DB, table, id string) (any, error) {
	var v sql.NullString
	err := db.QueryRowContext(ctx, "SELECT agent_instruction FROM "+table+" WHERE id=?", id).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !v.Valid) {
		return nil, nil
	}
	return v.String, err
}

// ConnectPolicyInstruction is the agent instruction on the Policy id, or nil.
func ConnectPolicyInstruction(ctx context.Context, db *sql.DB, id string) (any, error) {
	return connectInstruction(ctx, db, "policies", id)
}

// ConnectSegmentInstruction is the agent instruction on the Segment id, or nil.
func ConnectSegmentInstruction(ctx context.Context, db *sql.DB, id string) (any, error) {
	return connectInstruction(ctx, db, "segments", id)
}

// ConnectGroupInstruction is the agent instruction on the Group id, or nil.
func ConnectGroupInstruction(ctx context.Context, db *sql.DB, id string) (any, error) {
	return connectInstruction(ctx, db, "groups", id)
}

// ConnectDeviceInstruction is the agent instruction on the Device id, or nil.
func ConnectDeviceInstruction(ctx context.Context, db *sql.DB, id string) (any, error) {
	return connectInstruction(ctx, db, "devices", id)
}

// ConnectSettingsInstruction is the agent instruction in the settings, or nil.
func ConnectSettingsInstruction(ctx context.Context, db *sql.DB) (any, error) {
	v, err := common.SettingRead(ctx, db, "agent_instruction")
	if err != nil || !v.Valid {
		return nil, err
	}
	return v.String, nil
}

// ConnectHoldClear clears the hold on the MCP session id.
func ConnectHoldClear(ctx context.Context, db *sql.DB, id string) error {
	_, err := db.ExecContext(ctx, "UPDATE mcp_sessions SET held_device_id=NULL,held_channel_id=NULL WHERE id=?", id)
	return err
}

// ConnectHold is the hold an agent's opening made. Channel is nil when no
// channel opened.
type ConnectHold struct {
	WindowID, SessionID, DeviceID string
	Channel                       any
}

// ConnectAgentOpened writes an agent's opening in one transaction: its trail
// row, last_accessed_at when connected, and the hold when there is one, with
// the time of those writes as the answer.
func ConnectAgentOpened(ctx context.Context, db *sql.DB, call *common.Call, row common.TrailRow, connected bool, hold *ConnectHold) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := common.WriteTrail(ctx, tx, call, row); err != nil {
		return 0, err
	}
	now := common.Now()
	if connected {
		if _, err := tx.ExecContext(ctx, "UPDATE devices SET last_accessed_at=? WHERE id=?", now, row.DeviceID); err != nil {
			return 0, err
		}
	}
	if hold != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE mcp_sessions SET held_device_id=?,held_channel_id=?,last_used_at=? WHERE id=?",
			hold.DeviceID, hold.Channel, now, hold.WindowID); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE sessions SET last_used_at=? WHERE id=?", now, hold.SessionID); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return now, nil
}

// deviceInviteCols are every column but the hash of a guest link's secret,
// which no route answers.
const deviceInviteCols = "id,device_id,host_session_id,invited_by_id,user_id,name,created_at,ended_at"

// deviceInvitable are the members a picker offers: enabled, inside their time
// frame, and not reaching the Device already. The rule is NULL, not false, on
// a Device with no owner, so it is read through COALESCE.
func deviceInvitable(deviceID string) common.Expr {
	return common.TableOf("FROM users JOIN devices ON devices.id=", common.Bound(deviceID),
		"\n WHERE users.disabled_at IS NULL AND ", common.Framed("users", common.Now()),
		" AND NOT COALESCE(", common.MemberReaches("devices"), ",0)")
}

// DeviceInviteList is the list of a Device's invites.
func DeviceInviteList(deviceID string, viewer common.Viewer) common.ListOf {
	return common.ListOf{
		Name: "invites", From: "device_invites", Cols: deviceInviteCols,
		Scope: []common.Expr{common.TableOf("device_id=", common.Bound(deviceID))},
		Sort:  "created_at", Viewer: viewer,
	}
}

// DeviceGuestInviteList is the list of a guest's own invite.
func DeviceGuestInviteList(deviceID, inviteID string) common.ListOf {
	return common.ListOf{
		Name: "invites", From: "device_invites", Cols: deviceInviteCols,
		Scope: []common.Expr{common.TableOf("device_id=", common.Bound(deviceID), " AND id=", common.Bound(inviteID))},
		Sort:  "created_at",
	}
}

// DeviceInvitable is whether a picker for the Device would offer userID.
func DeviceInvitable(ctx context.Context, db *sql.DB, deviceID, userID string) (bool, error) {
	q := common.TableOf("SELECT users.id ", deviceInvitable(deviceID), " AND users.id=", common.Bound(userID))
	return common.Exists(ctx, db, q.SQL, q.Args...)
}

// DeviceInviteMember is whether userID is an enabled member.
func DeviceInviteMember(ctx context.Context, db *sql.DB, userID string) (bool, error) {
	return common.Exists(ctx, db, "SELECT 1 FROM users WHERE id=? AND disabled_at IS NULL", userID)
}

// DeviceInviteNew is an invite to write. UserID is set for a member; Name
// and TokenHash for a guest link.
type DeviceInviteNew struct {
	ID, DeviceID, HostSessionID, InvitedByID string
	UserID, Name, TokenHash                  any
	CreatedAt                                int64
}

// DeviceInviteCreate writes the invite.
func DeviceInviteCreate(ctx context.Context, db *sql.DB, i DeviceInviteNew) error {
	_, err := db.ExecContext(ctx, `INSERT INTO device_invites (id,device_id,host_session_id,invited_by_id,user_id,name,token_hash,created_at)
		VALUES (?,?,?,?,?,?,?,?)`, i.ID, i.DeviceID, i.HostSessionID, i.InvitedByID, i.UserID, i.Name, i.TokenHash, i.CreatedAt)
	return err
}

// DeviceInviteRow is the invite id as its route answers it, or nil.
func DeviceInviteRow(ctx context.Context, db *sql.DB, id string) (*common.Row, error) {
	return common.One(ctx, db, "SELECT "+deviceInviteCols+" FROM device_invites WHERE id=?", id)
}

// DeviceInviteHeld is who made an invite and when it ended.
type DeviceInviteHeld struct {
	InvitedBy string
	Ended     sql.NullInt64
}

// DeviceInviteOf is the invite on the Device, or nil.
func DeviceInviteOf(ctx context.Context, db *sql.DB, inviteID, deviceID string) (*DeviceInviteHeld, error) {
	var i DeviceInviteHeld
	err := db.QueryRowContext(ctx, "SELECT invited_by_id,ended_at FROM device_invites WHERE id=? AND device_id=?", inviteID, deviceID).Scan(&i.InvitedBy, &i.Ended)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &i, nil
}

// DeviceInviteEnd ends the invite and revokes its guest Connections, in one
// transaction.
func DeviceInviteEnd(ctx context.Context, db *sql.DB, inviteID string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := common.Now()
	if _, err := tx.ExecContext(ctx, "UPDATE device_invites SET ended_at=? WHERE id=? AND ended_at IS NULL", now, inviteID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE sessions SET revoked_at=? WHERE invite_id=? AND kind='guest' AND revoked_at IS NULL", now, inviteID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeviceIsRouted is whether id is an Appliance.
func DeviceIsRouted(ctx context.Context, db *sql.DB, id string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM devices WHERE id=? AND protocol IS NOT NULL", id).Scan(&n)
	return n > 0, err
}

// DeviceRoutes is whether id's Policy has Route Appliances on, so that Appliances
// can be added through it.
func DeviceRoutes(ctx context.Context, db *sql.DB, id string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM devices JOIN policies ON policies.id = devices.policy_id WHERE devices.id=? AND policies.route <> 'off'", id).Scan(&n)
	return n > 0, err
}

// DeviceRoutedNew is an Appliance to write.
type DeviceRoutedNew struct {
	ID, Name, Route, Address, Protocol string
	Port, CreatedAt                    int64
	Segment, Policy                    any
}

// DeviceRoutedCreate writes an Appliance: nothing on it reports, so what
// the software would have said is left empty.
func DeviceRoutedCreate(ctx context.Context, db *sql.DB, d DeviceRoutedNew) error {
	_, err := db.ExecContext(ctx, `INSERT INTO devices (id,name,hostname,os,arch,public_key,installed,run_as,route_id,address,port,protocol,segment_id,policy_id,created_at)
		VALUES (?,?,?,'other','','',0,'user',?,?,?,?,?,?,?)`,
		d.ID, d.Name, d.Address, d.Route, d.Address, d.Port, d.Protocol, d.Segment, d.Policy, d.CreatedAt)
	return err
}

// GuestInvite is an invite as its link reads it.
type GuestInvite struct {
	ID, DeviceID, Name string
	Ended              sql.NullInt64
}

// GuestInviteOf is the invite whose link's secret hashes to tokenHash, or nil.
func GuestInviteOf(ctx context.Context, db *sql.DB, tokenHash string) (*GuestInvite, error) {
	var inv GuestInvite
	err := db.QueryRowContext(ctx, `SELECT device_invites.id,device_invites.device_id,COALESCE(device_invites.name,''),device_invites.ended_at
		FROM device_invites WHERE device_invites.token_hash=?`, tokenHash).
		Scan(&inv.ID, &inv.DeviceID, &inv.Name, &inv.Ended)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &inv, nil
}

// GuestSessionID is the id of the live guest Connection of the invite whose
// secret hashes to tokenHash, or "".
func GuestSessionID(ctx context.Context, db *sql.DB, tokenHash, inviteID string, now int64) (string, error) {
	var id string
	err := db.QueryRowContext(ctx, "SELECT id FROM sessions WHERE token_hash=? AND invite_id=? AND kind='guest' AND revoked_at IS NULL AND expires_at>?",
		tokenHash, inviteID, now).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// GuestInviteClaim claims the invite in the same statement that checks it, and
// says whether this call was the one that did.
func GuestInviteClaim(ctx context.Context, db *sql.DB, inviteID string, now int64) (bool, error) {
	res, err := db.ExecContext(ctx, "UPDATE device_invites SET claimed_at=? WHERE id=? AND claimed_at IS NULL AND ended_at IS NULL", now, inviteID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n != 0, nil
}

// GuestSessionNew is a guest Connection to write.
type GuestSessionNew struct {
	ID, TokenHash, IP    string
	UserAgent            any
	CreatedAt, ExpiresAt int64
	InviteID             string
}

// GuestSessionCreate writes the guest Connection.
func GuestSessionCreate(ctx context.Context, db *sql.DB, s GuestSessionNew) error {
	_, err := db.ExecContext(ctx, `INSERT INTO sessions (id,user_id,kind,via,token_hash,ip,user_agent,created_at,last_used_at,expires_at,invite_id)
		VALUES (?,NULL,'guest','link',?,?,?,?,?,?,?)`,
		s.ID, s.TokenHash, s.IP, s.UserAgent, s.CreatedAt, s.CreatedAt, s.ExpiresAt, s.InviteID)
	return err
}

// GuestDevice is what a guest's page reads of the Device, or nil. policy_id
// is the last column.
func GuestDevice(ctx context.Context, db *sql.DB, deviceID string) (*common.Row, error) {
	return common.One(ctx, db, `SELECT id,name,hostname,os,os_version,arch,installed,run_as,online_since,offline_since,archived_at,policy_id
		FROM devices WHERE id=?`, deviceID)
}

// personLevels are what a guest's page draws by: the Device's person
// settings, which are a guest's, and nothing else of the Policy.
const personLevels = "person_connect,person_commands,person_screen_view,person_screen_control,person_files,person_elevate"

// GuestPolicy is the person levels of the Policy id, or nil.
func GuestPolicy(ctx context.Context, db *sql.DB, id string) (*common.Row, error) {
	return common.One(ctx, db, "SELECT "+personLevels+" FROM policies WHERE id=?", id)
}
