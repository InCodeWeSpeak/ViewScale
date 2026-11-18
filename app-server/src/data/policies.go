// Policies: the SQL of /api/policies, and of the table that pairs
// a member and a Policy.

package data

import (
	"context"
	"database/sql"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// PoliciesList is the list of the Policies; seen, when there is one, is the
// subquery of the ids the caller is shown.
func PoliciesList(seen *common.Expr, viewer common.Viewer) common.ListOf {
	var scope []common.Expr
	if seen != nil {
		scope = append(scope, common.TableOf("id IN (", *seen, ")"))
	}
	return common.ListOf{Name: "policies", From: "policies", Cols: common.PolicyCols, Scope: scope, Sort: "name", Viewer: viewer}
}

// PoliciesCreate adds a Policy and works out its hash in one transaction, and
// answers its row.
func PoliciesCreate(ctx context.Context, db *sql.DB, id string, f common.Patch) (*common.Row, error) {
	if err := recordsTx(ctx, db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO policies (id,updated_at,"+strings.Join(f.Cols, ",")+") VALUES (?,?,"+common.Placeholders(len(f.Cols))+")",
			append([]any{id, common.Now()}, f.Args...)...)
		if err := recordNameTaken(err); err != nil {
			return err
		}
		if err := givePolicy(ctx, tx, id); err != nil {
			return err
		}
		_, err = common.Rehash(ctx, tx, id)
		return err
	}); err != nil {
		return nil, err
	}
	return common.One(ctx, db, "SELECT "+common.PolicyCols+" FROM policies WHERE id=?", id)
}

// PoliciesUpdate writes f over a Policy. check, when there is one, is given
// the Policy as stored and may refuse the write. rehash works its hash out
// again. All of it is one transaction.
func PoliciesUpdate(ctx context.Context, db *sql.DB, id string, f common.Patch, check func(stored *common.Row) error, rehash bool) error {
	return recordsTx(ctx, db, func(tx *sql.Tx) error {
		if check != nil {
			stored, err := common.One(ctx, tx, "SELECT "+common.PolicyCols+" FROM policies WHERE id=?", id)
			if err != nil {
				return err
			}
			if err := check(stored); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "UPDATE policies SET "+f.Set()+",updated_at=? WHERE id=?", append(f.Args, common.Now(), id)...)
		if err := recordNameTaken(err); err != nil {
			return err
		}
		if rehash {
			_, err = common.Rehash(ctx, tx, id)
		}
		return err
	})
}

// PoliciesLiveDevices is whether any Device not archived is on the Policy.
func PoliciesLiveDevices(ctx context.Context, db *sql.DB, id string) (bool, error) {
	return common.Exists(ctx, db, "SELECT 1 FROM devices WHERE policy_id=? AND archived_at IS NULL LIMIT 1", id)
}

// PoliciesAnyDevices is whether any Device, archived or not, is on the
// Policy.
func PoliciesAnyDevices(ctx context.Context, db *sql.DB, id string) (bool, error) {
	return common.Exists(ctx, db, "SELECT 1 FROM devices WHERE policy_id=? LIMIT 1", id)
}

// PoliciesNamedByJoinCodes is whether any join code names the Policy.
func PoliciesNamedByJoinCodes(ctx context.Context, db *sql.DB, id string) (bool, error) {
	return common.Exists(ctx, db, "SELECT 1 FROM join_codes WHERE policy_id=? LIMIT 1", id)
}

// PoliciesDelete deletes a Policy.
func PoliciesDelete(ctx context.Context, db *sql.DB, id string) error {
	_, err := db.ExecContext(ctx, "DELETE FROM policies WHERE id=?", id)
	return err
}
