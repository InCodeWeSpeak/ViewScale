// The Sessions, which the web app calls Connections.

package data

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// SessionList is the Sessions as a list, resolved for viewer: only the
// viewer's own when own.
func SessionList(viewer common.Viewer, own bool) common.ListOf {
	var scope []common.Expr
	if own {
		scope = append(scope, common.TableOf("user_id=", common.Bound(viewer.UserID)))
	}
	return common.ListOf{
		Name: "sessions", From: "sessions", Cols: common.SessionCols, Scope: scope,
		Sort: "last_used_at", Desc: true,
		Viewer: viewer,
	}
}

// SessionKey is an API key to write: its id, its token's hash, the name it
// was given, and what it may do, from now until expires.
type SessionKey struct {
	ID, UserID, Via, Hash, Name, Scopes string
	Now, Expires                        int64
}

// SessionKeyAdd writes an API key.
func SessionKeyAdd(ctx context.Context, db *sql.DB, k SessionKey) error {
	_, err := db.ExecContext(ctx, `INSERT INTO sessions (id,user_id,kind,name,via,token_hash,scopes,created_at,expires_at,token_expires_at)
		VALUES (?,?,'api_key',?,?,?,?,?,?,?)`,
		k.ID, k.UserID, k.Name, k.Via, k.Hash, k.Scopes, k.Now, k.Expires, k.Expires)
	return err
}

// SessionOwner is whose a Session is, their role, and whether there is such a
// Session.
func SessionOwner(ctx context.Context, db *sql.DB, id string) (string, string, bool, error) {
	var owner, role sql.NullString
	err := db.QueryRowContext(ctx, `SELECT sessions.user_id, users.role FROM sessions
		LEFT JOIN users ON users.id=sessions.user_id
		WHERE sessions.id=?`, id).Scan(&owner, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return owner.String, role.String, true, nil
}

// SessionEnd ends one Session.
func SessionEnd(ctx context.Context, db *sql.DB, id string) error {
	_, err := common.End(ctx, db, "id=?", id)
	return err
}
