// Groups: is /api/groups, the named shelves Devices wear.

package routes

import (
	"context"
	"database/sql"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// groups adds the Groups' routes.
func (rt *Records) groups(handle common.Handle) {
	groups := rt.named(named{
		store: data.GroupsTable, thing: "Group", prefix: "grp",
		// Naming a shelf is not an administrative act.
		write: common.Operator,
		mayWrite: func(ctx context.Context, c *common.Caller, id string) (bool, error) {
			return groupReached(ctx, rt.DB, c, id)
		},
	})
	handle("/api/groups", groups)
	handle("/api/groups/{id}", groups)
}

// groupReached is whether c reaches every Device wearing the Group: below
// admin one worn by a Device they do not reach is not theirs to change, since
// that relabels the Device, and its instructions are read by whoever does.
func groupReached(ctx context.Context, db *sql.DB, c *common.Caller, id string) (bool, error) {
	if c.Role.Rank() >= common.Admin.Rank() {
		return true, nil
	}
	all, mine, err := data.GroupsDeviceCounts(ctx, db, id, c.Reachable("devices", true))
	if err != nil {
		return false, err
	}
	return all == mine, nil
}
