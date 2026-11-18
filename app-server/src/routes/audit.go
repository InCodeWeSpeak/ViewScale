// Audit: is /api/audit: the requests, every write that
// arrived over the API and every channel opened. Reads are not recorded: the
// web app polls, and a trail of that says nothing about what anybody did.

package routes

import (
	"database/sql"
	"net/http"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// Audit is the trail.
type Audit struct{ DB *sql.DB }

// Register adds the route.
func (a *Audit) Register(handle common.Handle) {
	handle("/api/audit", a.audit)
}

func (a *Audit) audit(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return common.NotAllowed()
	}
	ctx := r.Context()
	c, err := common.Require(ctx, a.DB, r, common.Limited)
	if err != nil {
		return err
	}
	// The whole trail is an admin's. Below that a member reads one Device's
	// requests, on a Device they reach, and nothing else; and where a request
	// came from is an admin's to see, so below admin rows come without ip.
	deviceID := r.URL.Query().Get("device_id")
	narrowed := c.Role.Rank() < common.Admin.Rank()
	// 0 keeps everything.
	floor := int64(0)
	if c.Settings.RetentionDays > 0 {
		floor = common.Now() - c.Settings.RetentionDays*86400
	}
	only := ""
	if narrowed {
		if deviceID == "" {
			return common.ErrNotYours
		}
		if _, err := c.Reached(ctx, a.DB, deviceID, false, true); err != nil {
			return err
		}
		only = deviceID
	}
	// Swept before it answers: the sweep takes the oldest thousand rows and
	// no more, so a backlog outlives one call, and the read carries the same
	// floor, since nothing outside the window comes back either way.
	if err := common.SweepTrailNow(ctx, a.DB); err != nil {
		return err
	}
	return common.ListAnswer(ctx, w, r, a.DB, data.AuditList(floor, only, common.ViewerOf(c)))
}
