package routes

import (
	"net/http"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// me is GET /api/me, the first thing every page asks: who is signed in, as
// their member row with their Session and 2FA beside it, and what the web app
// needs to draw itself -- the ways in, whether members may have Devices of
// their own, and the release. A member disabled or outside their time frame is
// answered too, with no role, so the page can say so.
func (m *Members) me(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if r.Method != http.MethodGet {
		return common.NotAllowed()
	}
	if err := common.Known(r.URL); err != nil {
		return err
	}
	c, err := common.Require(ctx, m.DB, r, common.Limited)
	refused := false
	if err != nil {
		e, ok := common.As(err)
		if !ok || e.Status != http.StatusForbidden {
			return err
		}
		refused = true
	}
	s, serr := common.Person(ctx, m.DB, r)
	var userID string
	switch {
	case !refused:
		userID = c.UserID
	case serr == nil:
		userID = s.UserID
	default:
		return err
	}
	u, err := data.MembersRow(ctx, m.DB, userID)
	if err != nil {
		return err
	}
	if u == nil {
		return common.NotFound("Member")
	}
	if serr == nil {
		if err := m.account(ctx, u, s); err != nil {
			return err
		}
	}
	if refused {
		u.Set("role", nil)
	}
	settings, err := common.LoadSettings(ctx, m.DB)
	if err != nil {
		return err
	}
	ways := strings.Fields(settings.SignIn)
	if ways == nil {
		ways = []string{}
	}
	u.Set("sign_in", ways)
	u.Set("personal_devices", settings.PersonalDevices)
	u.Set("version", common.Version)
	return common.JSON(w, http.StatusOK, u)
}
