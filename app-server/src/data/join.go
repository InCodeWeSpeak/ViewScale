// Join: the statements behind /api/join-codes: the codes a computer joins
// with.

package data

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// joinCodeCols are a code's columns.
const joinCodeCols = "code,label,segment_id,policy_id,issuer_id,kind,created_at,expires_at"

// JoinCodesSweep takes away the temporary codes expired before now, a thousand
// at most.
func JoinCodesSweep(ctx context.Context, db *sql.DB, now int64) error {
	_, err := db.ExecContext(ctx, `DELETE FROM join_codes WHERE code IN (
		SELECT code FROM join_codes WHERE kind='temporary' AND expires_at<? ORDER BY expires_at LIMIT 1000)`, now)
	return err
}

// JoinCodeList is the list of the codes c is shown. With allPermanent every
// permanent code is in it; without, only those seating a Segment c is let
// into.
func JoinCodeList(c *common.Caller, allPermanent bool) common.ListOf {
	permanent := common.Raw("kind='permanent'")
	if !allPermanent {
		permanent = common.TableOf("kind='permanent' AND ", c.SegmentsLetIn("segment_id"))
	}
	return common.ListOf{
		Name: "codes", From: "join_codes", Cols: joinCodeCols,
		Scope: []common.Expr{common.TableOf("((", permanent, ") OR issuer_id=", common.Bound(c.UserID), ")")},
		Sort:  "created_at", Desc: true, Viewer: common.ViewerOf(c),
	}
}

// JoinCodeTaken is whether code is in use.
func JoinCodeTaken(ctx context.Context, db *sql.DB, code int64) (bool, error) {
	return common.Exists(ctx, db, "SELECT 1 FROM join_codes WHERE code=?", code)
}

// JoinCodeNew is a code to write.
type JoinCodeNew struct {
	Code               int64
	Label              any
	SegmentID          string
	PolicyID           string
	IssuerID, Kind     string
	CreatedAt, Expires int64
}

// JoinCodeCreate writes the code.
func JoinCodeCreate(ctx context.Context, db *sql.DB, j JoinCodeNew) error {
	_, err := db.ExecContext(ctx, `INSERT INTO join_codes (code,label,segment_id,policy_id,issuer_id,kind,created_at,expires_at)
		VALUES (?,?,?,?,?,?,?,?)`, j.Code, j.Label, j.SegmentID, j.PolicyID, j.IssuerID, j.Kind, j.CreatedAt, j.Expires)
	return err
}

// JoinCodeHeld is a code as cancelling it reads it: Seat is the Segment it
// names.
type JoinCodeHeld struct {
	Kind, Seat string
	Issuer     sql.NullString
}

// JoinCodeOf is the code, or nil.
func JoinCodeOf(ctx context.Context, db *sql.DB, code int64) (*JoinCodeHeld, error) {
	var j JoinCodeHeld
	err := db.QueryRowContext(ctx, "SELECT kind,issuer_id,segment_id FROM join_codes WHERE code=?", code).Scan(&j.Kind, &j.Issuer, &j.Seat)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// JoinCodeDelete deletes the code.
func JoinCodeDelete(ctx context.Context, db *sql.DB, code int64) error {
	_, err := db.ExecContext(ctx, "DELETE FROM join_codes WHERE code=?", code)
	return err
}

// JoinCodeExpiry is the code's kind and when it expires, and whether it is
// there.
func JoinCodeExpiry(ctx context.Context, db *sql.DB, code int64) (string, int64, bool, error) {
	var kind string
	var expires int64
	err := db.QueryRowContext(ctx, "SELECT kind,expires_at FROM join_codes WHERE code=?", code).Scan(&kind, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}
	return kind, expires, err == nil, err
}
