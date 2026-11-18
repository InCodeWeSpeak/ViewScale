// Session: a person's Session: the one cookie a browser holds, and the row it
// stands for.

package common

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Session is one row of sessions, less its token's hash: the cookie is
// HttpOnly, so nothing derived from it leaves the app server.
type Session struct {
	ID         string
	UserID     string
	Kind       string
	Via        string
	ExpiresAt  int64
	LastUsedAt int64
	RevokedAt  sql.NullInt64
}

type sessionKey struct{}

// SessionWith is ctx for a route an agent's tool calls: the Session its token proved.
func SessionWith(ctx context.Context, s *Session) context.Context {
	return context.WithValue(ctx, sessionKey{}, s)
}

// CookieName is a Session's cookie.
const CookieName = "vs_session"

// SessionHash is what a token is kept as.
func SessionHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Hash is the hash of the Session cookie r carries; 401 when it carries none.
func Hash(r *http.Request) (string, error) {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return "", ErrSignIn
	}
	token, err := url.PathUnescape(c.Value)
	if err != nil {
		return "", ErrSignIn
	}
	return SessionHash(token), nil
}

// Person is the Session r arrived on.
func Person(ctx context.Context, db *sql.DB, r *http.Request) (*Session, error) {
	if s, ok := ctx.Value(sessionKey{}).(*Session); ok {
		return s, nil
	}
	hash, err := Hash(r)
	if err != nil {
		return nil, err
	}
	var s Session
	err = db.QueryRowContext(ctx, `SELECT id,user_id,kind,via,expires_at,COALESCE(last_used_at,0),revoked_at
		FROM sessions WHERE kind='person' AND token_hash=?`, hash).
		Scan(&s.ID, &s.UserID, &s.Kind, &s.Via, &s.ExpiresAt, &s.LastUsedAt, &s.RevokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSignIn
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	if s.RevokedAt.Valid || s.ExpiresAt <= now {
		return nil, ErrSignIn
	}
	if err := Touch(ctx, db, &s, now); err != nil {
		return nil, err
	}
	if c := From(ctx); c != nil {
		c.SessionID = s.ID
		c.ActorType = "user"
	}
	return &s, nil
}

// Touch moves s's last use forward, lazily: a write on every call would
// record to the minute what nobody reads to the minute.
func Touch(ctx context.Context, db *sql.DB, s *Session, now int64) error {
	if s.LastUsedAt >= now-300 {
		return nil
	}
	if _, err := db.ExecContext(ctx, "UPDATE sessions SET last_used_at=? WHERE id=?", now, s.ID); err != nil {
		return err
	}
	s.LastUsedAt = now
	return nil
}

// Days is how long a Session lasts.
const Days = 30

// Cookie is the header that sets the Session cookie. SameSite=None and
// Partitioned so the Connect page works inside a frame on another site: the
// browser keeps a framed sign-in apart, for that site only. A request
// carrying one from anywhere else is refused before any route reads it.
func Cookie(token string) string {
	return fmt.Sprintf("%s=%s; Path=/; HttpOnly; Secure; SameSite=None; Partitioned; Max-Age=%d", CookieName, url.PathEscape(token), Days*86400)
}

// ClearCookie is the header that ends the cookie named name.
func ClearCookie(name string) string {
	return name + "=; Path=/; HttpOnly; Secure; SameSite=None; Partitioned; Max-Age=0"
}

// SessionOpen is a new Session, thirty days, recorded with where it was opened from
// and the way in that opened it: its id and its token.
func SessionOpen(ctx context.Context, db Querier, r *http.Request, userID, kind, via string) (id, token string, err error) {
	id, token = NewID("ses"), Secret(32)
	c := From(ctx)
	var ip any
	if c != nil {
		ip = c.IP
	}
	var agent any
	if ua := r.UserAgent(); ua != "" {
		agent = ua
	}
	now := Now()
	_, err = db.ExecContext(ctx,
		`INSERT INTO sessions (id,user_id,kind,via,token_hash,ip,user_agent,created_at,last_used_at,expires_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?)`,
		id, userID, kind, via, SessionHash(token), ip, agent, now, now, now+Days*86400)
	return id, token, err
}

// End revokes the live Sessions matching where and answers how many there
// were. Each reads as revoked under Connections.
func End(ctx context.Context, db Querier, where string, args ...any) (int64, error) {
	res, err := db.ExecContext(ctx, "UPDATE sessions SET revoked_at=? WHERE ("+where+") AND revoked_at IS NULL", append([]any{Now()}, args...)...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// AnAgent picks out an agent's Session, signed in through OAuth.
const AnAgent = "kind='agent'"

// SessionCols are a Session's columns as its routes answer them: all but its
// token's hash and the OAuth exchange's working columns. name is an API
// key's.
const SessionCols = "id,user_id,kind,name,client_id,ip,user_agent,created_at,last_used_at,expires_at,revoked_at,via,invite_id"

// SweepSignIn runs on every way in, so it is what catches what nobody opens:
// expired Sessions.
func SweepSignIn(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `DELETE FROM sessions WHERE id IN (
		SELECT id FROM sessions WHERE expires_at<? ORDER BY expires_at LIMIT 1000)`, Now())
	return err
}

// SweepSessions takes away Sessions that ended longer ago than the retention,
// the oldest thousand at most.
func SweepSessions(ctx context.Context, db *sql.DB, retentionDays int64) error {
	// 0 keeps everything.
	if retentionDays == 0 {
		return nil
	}
	now := Now()
	_, err := db.ExecContext(ctx, `DELETE FROM sessions WHERE id IN (
		SELECT id FROM sessions WHERE (revoked_at IS NOT NULL OR expires_at<=?)
		   AND COALESCE(revoked_at, expires_at) < ?
		 ORDER BY COALESCE(revoked_at, expires_at) LIMIT 1000)`, now, now-retentionDays*86400)
	return err
}
