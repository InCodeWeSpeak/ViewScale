// Devices: the statements behind /api/devices: the Devices and their
// records, the writes of a channel opening, an agent's hold
// on a Device, and a Device's invites as its members make them.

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
	cols = append(cols, "session", "shared_by", "jump_server")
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
		Scope: scope, Sort: "name", Viewer: common.ViewerOf(c), Flags: []string{"installed", "session", "jump_server"}, Arrays: []string{"connections"},
	}
}

// DeviceDeleteInactive deletes every installed Device whose every connection
// is offline and has been since before cutoff, a connection never online
// counting from when it was made, as Delete does: its activity stays. A Jump
// Device and a session are left alone.
func DeviceDeleteInactive(ctx context.Context, db *sql.DB, cutoff int64) error {
	_, err := db.ExecContext(ctx, `DELETE FROM devices
		WHERE devices.id IN (SELECT device_connections.device_id FROM device_connections WHERE device_connections.protocol='daemon' AND device_connections.installed=1)
		AND NOT EXISTS (SELECT 1 FROM device_connections WHERE device_connections.device_id=devices.id
			AND (device_connections.online_since>=COALESCE(device_connections.offline_since,0)
				OR COALESCE(device_connections.offline_since,device_connections.created_at)>=?))`, cutoff)
	return err
}

// DeviceUpdate writes the patch to the Device.
func DeviceUpdate(ctx context.Context, db *sql.DB, id string, p common.Patch) error {
	_, err := db.ExecContext(ctx, "UPDATE devices SET "+p.Set()+" WHERE id=?", append(p.Args, id)...)
	return err
}

// DeviceDelete deletes the Device, with what points at it and the Jump
// Devices it carries. Its activity stays: each audit row names its Device
// itself.
func DeviceDelete(ctx context.Context, db *sql.DB, id string) error {
	_, err := db.ExecContext(ctx, "DELETE FROM devices WHERE id=?", id)
	return err
}

// DevicePersonalCount is how many live installed Devices userID owns: a
// session or a Jump Device is not installed, and counts toward nothing.
func DevicePersonalCount(ctx context.Context, db *sql.DB, userID string) (int64, error) {
	return common.Count(ctx, db, `SELECT COUNT(*) FROM devices JOIN device_connections ON device_connections.device_id=devices.id
		AND device_connections.protocol='daemon' AND device_connections.installed=1 WHERE devices.owner_id=?`, userID)
}

// ConnectOpened writes a client's channel opening in one transaction: its
// trail row, and the last_accessed_at of the connection it opened on, when it
// opened one. An empty connection is no channel.
func ConnectOpened(ctx context.Context, db *sql.DB, call *common.Call, row common.TrailRow, connection string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := common.WriteTrail(ctx, tx, call, row); err != nil {
		return err
	}
	if err := accessed(ctx, tx, connection, common.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

// accessed sets last_accessed_at on connection, if there is one.
func accessed(ctx context.Context, tx *sql.Tx, connection string, at int64) error {
	if connection == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, "UPDATE device_connections SET last_accessed_at=? WHERE id=?", at, connection)
	return err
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
	_, err := db.ExecContext(ctx, "UPDATE mcp_sessions SET held_device_id=NULL,held_channel_id=NULL,held_connection_id=NULL WHERE id=?", id)
	return err
}

// ConnectHold is the hold an agent's opening made. Channel is nil when no
// channel opened.
type ConnectHold struct {
	WindowID, SessionID, DeviceID, Connection string
	Channel                                   any
}

// ConnectAgentOpened writes an agent's opening in one transaction: its trail
// row, the last_accessed_at of the connection it opened on, and the hold when there is one, with
// the time of those writes as the answer.
func ConnectAgentOpened(ctx context.Context, db *sql.DB, call *common.Call, row common.TrailRow, connection string, hold *ConnectHold) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := common.WriteTrail(ctx, tx, call, row); err != nil {
		return 0, err
	}
	now := common.Now()
	if err := accessed(ctx, tx, connection, now); err != nil {
		return 0, err
	}
	if hold != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE mcp_sessions SET held_device_id=?,held_connection_id=?,held_channel_id=?,last_used_at=? WHERE id=?",
			hold.DeviceID, hold.Connection, hold.Channel, now, hold.WindowID); err != nil {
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
	UserID    sql.NullString
	Ended     sql.NullInt64
}

// DeviceInviteOf is the invite on the Device, or nil.
func DeviceInviteOf(ctx context.Context, db *sql.DB, inviteID, deviceID string) (*DeviceInviteHeld, error) {
	var i DeviceInviteHeld
	err := db.QueryRowContext(ctx, "SELECT invited_by_id,user_id,ended_at FROM device_invites WHERE id=? AND device_id=?", inviteID, deviceID).Scan(&i.InvitedBy, &i.UserID, &i.Ended)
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

// DeviceIsJumpServer is whether id's Policy has Jump Server on, so that Jump Devices
// can be added through it.
func DeviceIsJumpServer(ctx context.Context, db *sql.DB, id string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM devices JOIN policies ON policies.id = devices.policy_id WHERE devices.id=? AND policies.jump_server <> 'off'", id).Scan(&n)
	return n > 0, err
}

// DeviceJumpDeviceNew is a Jump Device to write, with its first connection.
type DeviceJumpDeviceNew struct {
	ID, Name string
	Segment, Policy any
	CreatedAt       int64
	First           DeviceConnectionNew
}

// DeviceJumpDeviceCreate writes a Jump Device and its first connection
// together: nothing on it reports, so it has no daemon.
func DeviceJumpDeviceCreate(ctx context.Context, db *sql.DB, d DeviceJumpDeviceNew) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO devices (id,name,segment_id,policy_id,created_at) VALUES (?,?,?,?,?)",
		d.ID, d.Name, d.Segment, d.Policy, d.CreatedAt); err != nil {
		return err
	}
	if err := deviceConnectionWrite(ctx, tx, d.First); err != nil {
		return err
	}
	return tx.Commit()
}

// DeviceConnectionNew is a Web, SSH or RDP connection to write.
type DeviceConnectionNew struct {
	ID, DeviceID, Name, Protocol, Address, Path, JumpServer string
	Port, CreatedAt                                         int64
}

// DeviceConnectionCreate writes an HTTP, HTTPS, SSH or RDP connection on a Device.
func DeviceConnectionCreate(ctx context.Context, db *sql.DB, c DeviceConnectionNew) error {
	return deviceConnectionWrite(ctx, db, c)
}

func deviceConnectionWrite(ctx context.Context, db common.Querier, c DeviceConnectionNew) error {
	var path any
	if c.Path != "" {
		path = c.Path
	}
	_, err := db.ExecContext(ctx, `INSERT INTO device_connections (id,device_id,name,protocol,address,port,path,jump_server_id,created_at)
		VALUES (?,?,?,?,?,?,?,?,?)`, c.ID, c.DeviceID, c.Name, c.Protocol, c.Address, c.Port, path, c.JumpServer, c.CreatedAt)
	return err
}

// DeviceConnectionOf is the connection id on the Device, or nil.
func DeviceConnectionOf(ctx context.Context, db *sql.DB, deviceID, id string) (*common.Row, error) {
	return common.One(ctx, db, `SELECT id,device_id,name,protocol,address,port,path,jump_server_id FROM device_connections
		WHERE id=? AND device_id=?`, id, deviceID)
}

// DeviceConnectionUpdate writes p to the connection id. A connection carried
// by another Jump Server than before holds no Policy until that one says.
func DeviceConnectionUpdate(ctx context.Context, db *sql.DB, id string, p common.Patch) error {
	_, err := db.ExecContext(ctx, "UPDATE device_connections SET "+p.Set()+" WHERE id=?", append(p.Args, id)...)
	return err
}

// DeviceConnectionDelete deletes the connection id, and its Device with it
// when that was the Device's last, together. It answers whether the Device
// went.
func DeviceConnectionDelete(ctx context.Context, db *sql.DB, deviceID, id string) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM device_connections WHERE id=? AND device_id=?", id, deviceID); err != nil {
		return false, err
	}
	left, err := common.Count(ctx, tx, "SELECT COUNT(*) FROM device_connections WHERE device_id=?", deviceID)
	if err != nil {
		return false, err
	}
	if left == 0 {
		if _, err := tx.ExecContext(ctx, "DELETE FROM devices WHERE id=?", deviceID); err != nil {
			return false, err
		}
	}
	return left == 0, tx.Commit()
}

// DeviceJumpServersOf are the Devices carrying the Device's connections.
func DeviceJumpServersOf(ctx context.Context, db *sql.DB, deviceID string) ([]string, error) {
	rows, err := common.Rows(ctx, db, "SELECT DISTINCT jump_server_id FROM device_connections WHERE device_id=? AND jump_server_id IS NOT NULL", deviceID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rows {
		id, _ := r.String("jump_server_id")
		out = append(out, id)
	}
	return out, nil
}
