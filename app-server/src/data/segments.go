// Segments: the SQL of /api/segments, the named records Segments
// and Groups share, and the tables that only pair two records, a member and a
// Segment, a member and a Policy, and a member and a Device.

package data

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// ErrRecordNameTaken is a write a unique index refused: a Segment, a Group or
// a Policy of that name is already there.
var ErrRecordNameTaken = errors.New("record name taken")

// recordNameTaken is err as ErrRecordNameTaken when a unique index refused
// the write, and err otherwise.
func recordNameTaken(err error) error {
	if _, refused := common.As(common.Unique(err, "")); refused {
		return ErrRecordNameTaken
	}
	return err
}

// recordsTx is do in one transaction, which takes the database's write lock
// when it begins: a write and the hash worked out from it are never apart.
func recordsTx(ctx context.Context, db *sql.DB, do func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// NamedTable is where one kind of named record is kept: a unique name, a
// description.
type NamedTable struct {
	Table, ListName, Cols string
	// BeforeDelete are statements run on the record's id ahead of its delete,
	// in the same transaction.
	BeforeDelete []string
}

// SegmentsTable is the Segments.
var SegmentsTable = NamedTable{Table: "segments", ListName: "segments", Cols: common.NamedCols}

// NamedList is the list of the records of one kind; narrow, when there is one,
// is the condition that lets only some of them through.
func NamedList(t NamedTable, narrow *common.Expr, viewer common.Viewer) common.ListOf {
	var scope []common.Expr
	if narrow != nil {
		scope = append(scope, *narrow)
	}
	return common.ListOf{Name: t.ListName, From: t.Table, Cols: t.Cols, Scope: scope, Sort: "name", Viewer: viewer}
}

// NamedCreate adds a record and answers its row.
func NamedCreate(ctx context.Context, db *sql.DB, t NamedTable, id string, p common.Patch) (*common.Row, error) {
	now := common.Now()
	if err := recordsTx(ctx, db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO "+t.Table+" (id,created_at,updated_at,"+strings.Join(p.Cols, ",")+") VALUES (?,?,?,"+common.Placeholders(len(p.Cols))+")",
			append([]any{id, now, now}, p.Args...)...)
		if err := recordNameTaken(err); err != nil {
			return err
		}
		if t.Table == "segments" {
			return giveSegment(ctx, tx, id)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return common.One(ctx, db, "SELECT "+t.Cols+" FROM "+t.Table+" WHERE id=?", id)
}

// NamedUpdate writes p over a record.
func NamedUpdate(ctx context.Context, db *sql.DB, t NamedTable, id string, p common.Patch) error {
	_, err := db.ExecContext(ctx, "UPDATE "+t.Table+" SET "+p.Set()+",updated_at=? WHERE id=?", append(p.Args, common.Now(), id)...)
	return recordNameTaken(err)
}

// NamedDelete deletes a record, in one transaction with what runs before it.
func NamedDelete(ctx context.Context, db *sql.DB, t NamedTable, id string) error {
	return recordsTx(ctx, db, func(tx *sql.Tx) error {
		for _, q := range append(append([]string{}, t.BeforeDelete...), "DELETE FROM "+t.Table+" WHERE id=?") {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// SegmentsHoldDevices is whether any Device is in the Segment.
func SegmentsHoldDevices(ctx context.Context, db *sql.DB, id string) (bool, error) {
	return common.Exists(ctx, db, "SELECT 1 FROM devices WHERE segment_id=? LIMIT 1", id)
}

// SegmentsNamedByJoinCodes is whether any join code names the Segment.
func SegmentsNamedByJoinCodes(ctx context.Context, db *sql.DB, id string) (bool, error) {
	return common.Exists(ctx, db, "SELECT 1 FROM join_codes WHERE segment_id=? LIMIT 1", id)
}
