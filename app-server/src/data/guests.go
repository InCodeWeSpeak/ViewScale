// Guests: the statements behind /api/guests: a guest link's invite, the
// guest Connection it is traded for, and the one Device it reaches.

package data

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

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
	m, err := common.One(ctx, db, `SELECT devices.id,devices.name,devices.connections,devices.hostname,devices.os,devices.os_version,
		devices.arch,devices.installed,devices.run_as,devices.online_since,devices.offline_since,devices.policy_id
		FROM `+common.DeviceFrom+` WHERE devices.id=?`, deviceID)
	common.Arrays(m, "connections")
	return m, err
}

// personLevels are what a guest's page draws by: the Device's person
// settings, which are a guest's, and nothing else of the Policy.
const personLevels = "person_connect,person_commands,person_screen_view,person_screen_control,person_files,person_elevate"

// GuestPolicy is the person levels of the Policy id, or nil.
func GuestPolicy(ctx context.Context, db *sql.DB, id string) (*common.Row, error) {
	return common.One(ctx, db, "SELECT "+personLevels+" FROM policies WHERE id=?", id)
}

// GuestConnectDevice is the Device a guest connects to, read without reach, or nil.
func GuestConnectDevice(ctx context.Context, db *sql.DB, deviceID string) (*common.Row, error) {
	m, err := common.One(ctx, db, "SELECT "+common.DeviceCols+" FROM "+common.DeviceFrom+" WHERE devices.id=?", deviceID)
	common.Arrays(m, "connections")
	return m, err
}
