// Daemons: the statements behind /api/daemon: a Device's daemon joining and
// staying connected.

package data

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// DaemonCode is a join code as a join reads it.
type DaemonCode struct {
	Kind                    string
	Segment, Policy, Issuer sql.NullString
	Expires                 int64
}

// DaemonCodeOf is the code, or nil.
func DaemonCodeOf(ctx context.Context, db *sql.DB, code int64) (*DaemonCode, error) {
	var j DaemonCode
	err := db.QueryRowContext(ctx, "SELECT segment_id,policy_id,issuer_id,kind,expires_at FROM join_codes WHERE code=?", code).
		Scan(&j.Segment, &j.Policy, &j.Issuer, &j.Kind, &j.Expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// DaemonCodeRedeem deletes the code, and says whether this call was the one
// that did.
func DaemonCodeRedeem(ctx context.Context, db *sql.DB, code int64) (bool, error) {
	res, err := db.ExecContext(ctx, "DELETE FROM join_codes WHERE code=?", code)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n != 0, nil
}

// DaemonIssuer is userID as an enabled member, and whether they are one.
func DaemonIssuer(ctx context.Context, db *sql.DB, userID string) (common.Role, common.Frame, bool, error) {
	var role common.Role
	var f common.Frame
	err := db.QueryRowContext(ctx, "SELECT role,active_from,active_until FROM users WHERE id=? AND disabled_at IS NULL",
		userID).Scan(&role, &f.From, &f.Until)
	if errors.Is(err, sql.ErrNoRows) {
		return role, f, false, nil
	}
	return role, f, err == nil, err
}

// DaemonNamesTaken are the names of the Devices that start with hostname.
func DaemonNamesTaken(ctx context.Context, db *sql.DB, hostname string) (map[string]bool, error) {
	taken := map[string]bool{}
	rows, err := common.Rows(ctx, db, "SELECT name FROM devices WHERE substr(name,1,?)=?", len([]rune(hostname)), hostname)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		n, _ := row.String("name")
		taken[n] = true
	}
	return taken, nil
}

// DaemonDeviceNew is a Device a join writes.
type DaemonDeviceNew struct {
	ID, Name, Hostname, OS              string
	OSVersion, Arch, Version, PublicKey any
	Installed                           int
	RunAs                               string
	PolicyID                            sql.NullString
	OwnerID, SegmentID                  any
	CreatedAt, JoinCode                 int64
	PublicIP                            string
}

// DaemonDeviceCreate writes the Device and its daemon, named Daemon, together.
func DaemonDeviceCreate(ctx context.Context, db *sql.DB, m DaemonDeviceNew) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO devices (id,name,policy_id,owner_id,segment_id,created_at,join_code) VALUES (?,?,?,?,?,?,?)`,
		m.ID, m.Name, m.PolicyID, m.OwnerID, m.SegmentID, m.CreatedAt, m.JoinCode); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO device_connections (id,device_id,name,protocol,hostname,os,os_version,arch,vsmachine_version,
			public_key,installed,run_as,public_ip,created_at)
		VALUES (?,?,'Daemon','daemon',?,?,?,?,?,?,?,?,?,?)`,
		common.NewID("con"), m.ID, m.Hostname, m.OS, m.OSVersion, m.Arch, m.Version, m.PublicKey, m.Installed, m.RunAs, m.PublicIP, m.CreatedAt); err != nil {
		return err
	}
	return tx.Commit()
}

// DaemonDevice is a Device as its socket reads it.
type DaemonDevice struct {
	ID, PublicKey string
	PolicyID      sql.NullString
}

// DaemonDeviceOf is the Device id, or nil.
func DaemonDeviceOf(ctx context.Context, db *sql.DB, id string) (*DaemonDevice, error) {
	var m DaemonDevice
	err := db.QueryRowContext(ctx, `SELECT devices.id,device_connections.public_key,devices.policy_id FROM devices
		JOIN device_connections ON device_connections.device_id=devices.id AND device_connections.protocol='daemon' WHERE devices.id=?`, id).
		Scan(&m.ID, &m.PublicKey, &m.PolicyID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}
