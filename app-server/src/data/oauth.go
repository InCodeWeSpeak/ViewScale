// OAuth's statements: registered clients, and the codes and tokens riding on
// an agent's Session.

package data

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// OAuthSweepClients takes away registrations made before a time, a thousand
// at most.
func OAuthSweepClients(ctx context.Context, db *sql.DB, before int64) error {
	_, err := db.ExecContext(ctx, "DELETE FROM oauth_clients WHERE id IN (SELECT id FROM oauth_clients WHERE created_at<? LIMIT 1000)", before)
	return err
}

// OAuthAddClient keeps a registration, its redirect URIs as written JSON.
func OAuthAddClient(ctx context.Context, db *sql.DB, id, name, redirects, secret string) error {
	_, err := db.ExecContext(ctx, "INSERT INTO oauth_clients (id,name,redirect_uris,secret,created_at) VALUES (?,?,?,?,?)", id, name, redirects, secret, common.Now())
	return err
}

// OAuthClient is a registration, its redirect URIs as written JSON.
type OAuthClient struct {
	ID, Name, Redirects, Secret string
}

// OAuthClientByID is a registration made at or after a time, or nil.
func OAuthClientByID(ctx context.Context, db *sql.DB, id string, since int64) (*OAuthClient, error) {
	var c OAuthClient
	var secret sql.NullString
	err := db.QueryRowContext(ctx, "SELECT id,name,redirect_uris,secret FROM oauth_clients WHERE id=? AND created_at>=?", id, since).
		Scan(&c.ID, &c.Name, &c.Redirects, &secret)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.Secret = secret.String
	return &c, nil
}

// OAuthMember is a person's time frame as a member, not disabled, the ways in
// taken, and whether they are one.
func OAuthMember(ctx context.Context, db *sql.DB, userID string) (common.Frame, string, bool, error) {
	var signIn string
	var frame common.Frame
	err := db.QueryRowContext(ctx, `SELECT users.active_from,users.active_until,`+common.SettingSQL("sign_in")+` FROM users
		WHERE users.id=? AND users.disabled_at IS NULL`, userID).Scan(&frame.From, &frame.Until, &signIn)
	if errors.Is(err, sql.ErrNoRows) {
		return common.Frame{}, "", false, nil
	}
	if err != nil {
		return common.Frame{}, "", false, err
	}
	return frame, common.SignInOf(signIn).Ways(), true, nil
}

// OAuthGrant is what an authorization code leaves on the Session it leads to.
type OAuthGrant struct {
	ClientName, ClientID, Scopes  string
	CodeHash, Challenge, Redirect string
	// Life is how long the code lasts, in seconds.
	Life int64
}

// OAuthOpenGrant opens a Session with open, which answers its id, and leaves
// the grant on it, in one transaction.
func OAuthOpenGrant(ctx context.Context, db *sql.DB, open func(common.Querier) (string, error), g OAuthGrant) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id, err := open(tx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE sessions SET user_agent=?,client_id=?,scopes=?,code_hash=?,code_challenge=?,code_redirect=?,code_expires_at=? WHERE id=?",
		g.ClientName, g.ClientID, g.Scopes, g.CodeHash, g.Challenge, g.Redirect, common.Now()+g.Life, id); err != nil {
		return err
	}
	return tx.Commit()
}

// OAuthRefresh is the Session a refresh token names.
type OAuthRefresh struct {
	ID      string
	Revoked bool
	Expires int64
}

// OAuthRefreshSession is the agent's Session holding a refresh token, or nil.
func OAuthRefreshSession(ctx context.Context, db *sql.DB, refreshHash string) (*OAuthRefresh, error) {
	var s OAuthRefresh
	var revoked sql.NullInt64
	err := db.QueryRowContext(ctx, "SELECT id,revoked_at,expires_at FROM sessions WHERE refresh_hash=? AND kind='agent'", refreshHash).Scan(&s.ID, &revoked, &s.Expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.Revoked = revoked.Valid
	return &s, nil
}

// OAuthCode is what an authorization code left on its Session.
type OAuthCode struct {
	ID, ClientID, Redirect, Challenge string
	Expires                           int64
}

// OAuthCodeSession is the agent's Session holding a code, or nil.
func OAuthCodeSession(ctx context.Context, db *sql.DB, codeHash string) (*OAuthCode, error) {
	var s OAuthCode
	var clientID, redirect, challenge sql.NullString
	var expires sql.NullInt64
	err := db.QueryRowContext(ctx, "SELECT id,client_id,code_redirect,code_challenge,code_expires_at FROM sessions WHERE code_hash=? AND kind='agent'", codeHash).
		Scan(&s.ID, &clientID, &redirect, &challenge, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.ClientID, s.Redirect, s.Challenge, s.Expires = clientID.String, redirect.String, challenge.String, expires.Int64
	return &s, nil
}

// OAuthSpendCode clears a code off its Session by the statement that proves
// this request is the one that spent it, and the answer is whether it did.
func OAuthSpendCode(ctx context.Context, db *sql.DB, id, codeHash string) (bool, error) {
	res, err := db.ExecContext(ctx, "UPDATE sessions SET code_hash=NULL,code_challenge=NULL,code_redirect=NULL,code_expires_at=NULL WHERE id=? AND code_hash=?", id, codeHash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n != 0, nil
}

// OAuthSetTokens puts a new pair on a Session, and the answer is whether it
// did. With spending set, only a Session still holding that refresh token
// takes it.
func OAuthSetTokens(ctx context.Context, db *sql.DB, sessionID, tokenHash, refreshHash string, expires int64, spending string) (bool, error) {
	q := "UPDATE sessions SET token_hash=?,refresh_hash=?,token_expires_at=? WHERE id=?"
	args := []any{tokenHash, refreshHash, expires, sessionID}
	if spending != "" {
		q += " AND refresh_hash=?"
		args = append(args, spending)
	}
	res, err := db.ExecContext(ctx, q, args...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n != 0, nil
}

// OAuthScopes are the scopes on a Session.
func OAuthScopes(ctx context.Context, db *sql.DB, sessionID string) (string, error) {
	var scopes sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT scopes FROM sessions WHERE id=?", sessionID).Scan(&scopes); err != nil {
		return "", err
	}
	return scopes.String, nil
}

// OAuthLiveSession is the id of the live agent's Session holding a token of
// either kind, and whether there is one. An API key's is not one.
func OAuthLiveSession(ctx context.Context, db *sql.DB, tokenHash string) (string, bool, error) {
	row, err := common.One(ctx, db, "SELECT id FROM sessions WHERE "+common.AnAgent+" AND revoked_at IS NULL AND (refresh_hash=? OR token_hash=?)", tokenHash, tokenHash)
	if err != nil || row == nil {
		return "", false, err
	}
	id, _ := row.String("id")
	return id, true, nil
}

// OAuthEndSession ends a Session.
func OAuthEndSession(ctx context.Context, db *sql.DB, id string) error {
	_, err := common.End(ctx, db, "id=?", id)
	return err
}
