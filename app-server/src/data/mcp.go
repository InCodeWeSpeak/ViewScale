// MCP: the statements behind /api/mcp: an agent's windows, and the
// few reads a tool makes for itself rather than through a route.

package data

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// MCPSession is one row of mcp_sessions: one chat window of an agent's, on its
// Connection, the instructions it last read and what it holds.
type MCPSession struct {
	ID, SessionID      string
	HeldDevice         sql.NullString
	HeldChannel        sql.NullString
	InstructionsDevice sql.NullString
	InstructionsHash   sql.NullString
	InstructionsAt     sql.NullInt64
	LastUsedAt         int64
	HeldConnection     sql.NullString
}

// mcpSessionCols are the columns fields scans.
const mcpSessionCols = "mcp_sessions.id,mcp_sessions.session_id,mcp_sessions.held_device_id,mcp_sessions.held_channel_id," +
	"mcp_sessions.instructions_device_id,mcp_sessions.instructions_hash,mcp_sessions.instructions_at,mcp_sessions.last_used_at,mcp_sessions.held_connection_id"

// fields are an MCPSession's columns to scan into, as a statement selects
// them.
func (s *MCPSession) fields() []any {
	return []any{&s.ID, &s.SessionID, &s.HeldDevice, &s.HeldChannel, &s.InstructionsDevice, &s.InstructionsHash, &s.InstructionsAt, &s.LastUsedAt, &s.HeldConnection}
}

// MCPSessionOf is the window named id on the Connection sessionID, or nil
// where there is none.
func MCPSessionOf(ctx context.Context, db *sql.DB, id, sessionID string) (*MCPSession, error) {
	var s MCPSession
	err := db.QueryRowContext(ctx, "SELECT "+mcpSessionCols+" FROM mcp_sessions WHERE mcp_sessions.id=? AND mcp_sessions.session_id=?", id, sessionID).Scan(s.fields()...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// MCPSessionAdd writes a new window on the Connection sessionID.
func MCPSessionAdd(ctx context.Context, db *sql.DB, id, sessionID string, now int64) error {
	_, err := db.ExecContext(ctx, "INSERT INTO mcp_sessions (id,session_id,created_at,last_used_at) VALUES (?,?,?,?)", id, sessionID, now, now)
	return err
}

// MCPSessionUsed moves a window's last use forward to now.
func MCPSessionUsed(ctx context.Context, db *sql.DB, id string, now int64) error {
	_, err := db.ExecContext(ctx, "UPDATE mcp_sessions SET last_used_at=? WHERE id=?", now, id)
	return err
}

// MCPInstructionsRead writes onto a window the Device whose instructions it
// was handed, their hash and now, which connect holds the Device on.
func MCPInstructionsRead(ctx context.Context, db *sql.DB, id, deviceID, hash string, now int64) error {
	_, err := db.ExecContext(ctx, "UPDATE mcp_sessions SET instructions_device_id=?,instructions_hash=?,instructions_at=?,last_used_at=? WHERE id=?", deviceID, hash, now, now, id)
	return err
}

// MCPSessionDelete deletes a window.
func MCPSessionDelete(ctx context.Context, db *sql.DB, id string) error {
	_, err := db.ExecContext(ctx, "DELETE FROM mcp_sessions WHERE id=?", id)
	return err
}

// MCPSessionsIdle are up to a thousand windows last used before before. A
// row that cannot be read is left out.
func MCPSessionsIdle(ctx context.Context, db *sql.DB, before int64) ([]*MCPSession, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+mcpSessionCols+`
		FROM mcp_sessions
		WHERE mcp_sessions.last_used_at<? LIMIT 1000`, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var idle []*MCPSession
	for rows.Next() {
		var s MCPSession
		if rows.Scan(s.fields()...) == nil {
			idle = append(idle, &s)
		}
	}
	return idle, nil
}

// MCPPolicy is one Policy's row.
func MCPPolicy(ctx context.Context, db *sql.DB, id string) (*common.Row, error) {
	return common.One(ctx, db, "SELECT "+common.PolicyCols+" FROM policies WHERE id=?", id)
}

// MCPDeviceNotes is a Device's agent_notes column, or nil for a Device that
// is gone.
func MCPDeviceNotes(ctx context.Context, db *sql.DB, id string) (*common.Row, error) {
	return common.One(ctx, db, "SELECT agent_notes FROM devices WHERE id=?", id)
}
