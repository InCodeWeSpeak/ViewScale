// Policies: is /api/policies, what may be done to a
// Device, for people and for agents.

package routes

import (
	"database/sql"
	"net/http"
	"slices"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// Policies is the Policies.
type Policies struct {
	DB  *sql.DB
	Hub *common.Hub
}

// Register adds the routes.
func (p *Policies) Register(handle common.Handle) {
	handle("/api/policies", p.policies)
	handle("/api/policies/{id}", p.policies)
}

// madeWith is what a level not sent is when a Policy is made: the column's
// own default, as docs/schema.sql gives it.
var madeWith = map[string]string{
	"person_screen_view":    "prompt",
	"agent_screen_view":     "prompt",
	"person_screen_control": "prompt",
	"agent_screen_control":  "disabled",
}

// policyFields are what a Policy write may set. Every level is what a
// Device is held to, and so is hashed; the name and the description are never
// sent to a Device, so editing one changes no Device's compliance.
func routesPolicyFields(b common.Body) (common.Patch, error) {
	var p common.Patch
	if b.Has("name") {
		v, err := b.MustText("name", 120)
		if err != nil {
			return p, err
		}
		p.Put("name", v)
	}
	if b.Has("description") {
		v, err := b.OptText("description", 2000)
		if err != nil {
			return p, err
		}
		p.Put("description", textOrNull(v, b, "description"))
	}
	for _, f := range common.Handed {
		if !b.Has(f) {
			continue
		}
		v, _ := b[f].(string)
		if f == "jump_server" {
			if v != "disabled" && v != "allow" {
				return p, common.MustBe(f, common.OneOf("disabled", "allow"))
			}
		} else if !slices.Contains(common.PolicyLevels, v) {
			return p, common.MustBe(f, common.OneOf("disabled", "prompt", "allow"))
		}
		p.Put(f, v)
	}
	return p, nil
}

// viewCoversControl refuses Screen Control above Screen View, for either
// audience: driving a screen nobody may see. Checked over the Policy as it
// would stand, so changing either half is checked.
func viewCoversControl(would map[string]any) error {
	rank := func(v any) int { s, _ := v.(string); return slices.Index(common.PolicyLevels, s) }
	for _, who := range []string{"person", "agent"} {
		if rank(would[who+"_screen_control"]) > rank(would[who+"_screen_view"]) {
			return common.ControlAboveView(who)
		}
	}
	return nil
}

func (p *Policies) policies(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id := r.PathValue("id")
	if r.Method == http.MethodGet {
		c, err := common.Require(ctx, p.DB, r, common.Operator)
		if err != nil {
			return err
		}
		return common.ListAnswer(ctx, w, r, p.DB, data.PoliciesList(c.SeenPolicies(), common.ViewerOf(c)))
	}

	if _, err := common.Require(ctx, p.DB, r, common.Admin); err != nil {
		return err
	}
	b, err := common.ParseBody(common.From(ctx).Body, append([]string{"name", "description"}, common.Handed...)...)
	if err != nil {
		return err
	}
	const taken = "Policy name"

	if r.Method == http.MethodPost && id == "" {
		// One statement, with its name: the column is NOT NULL, and a name
		// that is taken leaves nothing behind.
		if _, err := b.MustText("name", 120); err != nil {
			return err
		}
		f, err := routesPolicyFields(b)
		if err != nil {
			return err
		}
		would := map[string]any{}
		for k, v := range madeWith {
			would[k] = v
		}
		for i, col := range f.Cols {
			would[col] = f.Args[i]
		}
		if err := viewCoversControl(would); err != nil {
			return err
		}
		made := common.NewID("pol")
		row, err := data.PoliciesCreate(ctx, p.DB, made, f)
		if err != nil {
			return recordTaken(err, taken)
		}
		return common.JSON(w, http.StatusCreated, row)
	}

	if id == "" {
		return common.NotAllowed()
	}
	if err := common.Held(ctx, p.DB, "policies", id, "Policy"); err != nil {
		return err
	}

	switch r.Method {
	case http.MethodPatch:
		f, err := routesPolicyFields(b)
		if err != nil {
			return err
		}
		if len(f.Cols) == 0 {
			return common.Empty(w)
		}
		// The rule over both screen levels, the write and the hash are one
		// transaction, so two edits at once cannot leave the hash of the
		// older rules on the newer ones.
		var check func(*common.Row) error
		if slices.ContainsFunc(f.Cols, func(c string) bool {
			return strings.HasSuffix(c, "_screen_view") || strings.HasSuffix(c, "_screen_control")
		}) {
			check = func(stored *common.Row) error {
				would := map[string]any{}
				for i, col := range stored.Cols {
					would[col] = stored.Vals[i]
				}
				for i, col := range f.Cols {
					would[col] = f.Args[i]
				}
				return viewCoversControl(would)
			}
		}
		// Editing a level changes the hash, and every Device on the
		// Policy reads as not holding it until it takes it: each online is
		// offered it now, and Jump Devices on it go to their Jump Servers
		// again. Nothing is written about the Devices.
		rehash := slices.ContainsFunc(f.Cols, func(c string) bool { return slices.Contains(common.Handed, c) })
		if err := data.PoliciesUpdate(ctx, p.DB, id, f, check, rehash); err != nil {
			return recordTaken(err, taken)
		}
		if rehash {
			p.Hub.Settle(ctx)
		}
		return common.Empty(w)

	case http.MethodDelete:
		// Refused while any Device holds it. The join codes naming it go
		// with it.
		in, err := data.PoliciesAnyDevices(ctx, p.DB, id)
		if err != nil {
			return err
		}
		if in {
			return common.InUse("Policy", "Devices")
		}
		if err := data.PoliciesDelete(ctx, p.DB, id); err != nil {
			return err
		}
		return common.Empty(w)
	}
	return common.NotAllowed()
}

// textOrNull is v, or null when the field was sent as null or not at all.
func textOrNull(v string, b common.Body, f string) any {
	if v == "" && b[f] == nil {
		return nil
	}
	return v
}
