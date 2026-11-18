// Groups: the SQL of /api/groups. A Group is a named record, read
// and written as data/segments.go has it.

package data

import (
	"context"
	"database/sql"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// GroupsTable is the Groups. Deleting one is allowed while Devices wear it:
// they stop carrying the label and nothing else changes, which is done here
// because nothing clears devices.group_id on the way out.
var GroupsTable = NamedTable{Table: "groups", ListName: "groups", Cols: common.NamedCols,
	BeforeDelete: []string{"UPDATE devices SET group_id=NULL WHERE group_id=?"}}

// GroupsDeviceCounts are the Devices wearing the Group, and those of them
// reach lets through.
func GroupsDeviceCounts(ctx context.Context, db *sql.DB, id string, reach common.Expr) (all, mine int64, err error) {
	all, err = common.Count(ctx, db, "SELECT COUNT(*) FROM devices WHERE devices.group_id=?", id)
	if err != nil {
		return 0, 0, err
	}
	mine, err = common.Count(ctx, db, "SELECT COUNT(*) FROM devices WHERE devices.group_id=?"+reach.SQL,
		append([]any{id}, reach.Args...)...)
	return all, mine, err
}
