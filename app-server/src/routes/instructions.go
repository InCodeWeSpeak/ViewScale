// Instructions: is /api/instructions: what people accept and agents agree to
// before working on a Device, written on the settings, a Segment, a Policy, a
// Group and a Device. No other route reads or writes them.

package routes

import (
	"context"
	"database/sql"
	"net/http"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// instructionsMost is the most either instruction holds.
const instructionsMost = 1000

// settingsInstructions is the id the settings' instructions go by.
const settingsInstructions = "settings"

// Instructions is /api/instructions.
type Instructions struct{ DB *sql.DB }

// Register adds the routes.
func (i *Instructions) Register(handle common.Handle) {
	handle("/api/instructions", i.read)
	handle("/api/instructions/{id}", i.write)
}

// instructed is a record that carries instructions, known by the prefix of its
// id, and the role that writes them.
type instructed struct {
	prefix, table, thing string
	write                common.Role
}

var instructedRecords = []instructed{
	{"seg_", "segments", "Segment", common.Admin},
	{"pol_", "policies", "Policy", common.Admin},
	{"grp_", "groups", "Group", common.Power},
	{"mch_", "devices", "Device", common.Power},
}

// read is every instruction the caller may read, or with device_id the ones
// that apply to that Device, in the order they are read. Whoever reaches a
// Device reads what stands in front of it, whatever lists they are shown. A
// Limited member reads no lists, so is answered the settings' alone.
func (i *Instructions) read(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return common.NotAllowed()
	}
	ctx := r.Context()
	c, err := common.Require(ctx, i.DB, r, common.Limited)
	if err != nil {
		return err
	}
	if err := common.Known(r.URL, "device_id"); err != nil {
		return err
	}
	var rows []*common.Row
	if id := r.URL.Query().Get("device_id"); id != "" {
		m, err := c.Reached(ctx, i.DB, id, true)
		if err != nil {
			return err
		}
		rows, err = data.InstructionsOfDevice(ctx, i.DB, m)
		if err != nil {
			return err
		}
	} else {
		var segments *common.Expr
		if c.Role.Rank() < common.Admin.Rank() {
			letIn := c.SegmentsLetIn("id")
			segments = &letIn
		}
		rows, err = data.InstructionsList(ctx, i.DB, c.Role != common.Limited, segments, c.SeenPolicies())
		if err != nil {
			return err
		}
	}
	return common.JSON(w, http.StatusOK, map[string]any{"instructions": rows})
}

// write is one record's instructions. Either may be sent alone, and an empty
// one is cleared.
func (i *Instructions) write(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPatch {
		return common.NotAllowed()
	}
	ctx := r.Context()
	c, err := common.Require(ctx, i.DB, r, common.Limited)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	var at *instructed
	if id == settingsInstructions {
		if err := c.Need(common.Admin); err != nil {
			return err
		}
	} else {
		for n := range instructedRecords {
			if strings.HasPrefix(id, instructedRecords[n].prefix) {
				at = &instructedRecords[n]
			}
		}
		if at == nil {
			return common.NotFound("Record")
		}
		if err := c.Need(at.write); err != nil {
			return err
		}
		if err := i.reached(ctx, c, at, id); err != nil {
			return err
		}
	}
	b, err := common.ParseBody(common.From(ctx).Body, "person_instruction", "agent_instruction")
	if err != nil {
		return err
	}
	var p common.Patch
	for _, f := range []string{"person_instruction", "agent_instruction"} {
		if b.Has(f) {
			v, err := b.OptText(f, instructionsMost)
			if err != nil {
				return err
			}
			p.Put(f, orNull(v))
		}
	}
	if len(p.Cols) == 0 {
		return common.Empty(w)
	}
	if at == nil {
		err = data.SettingsUpdate(ctx, i.DB, p)
	} else {
		err = data.InstructionsUpdate(ctx, i.DB, at.table, id, p)
	}
	if err != nil {
		return err
	}
	return common.Empty(w)
}

// reached is 404 for a record that is not there, and refuses one the caller
// does not reach: a Device they do not, or a Group on one, whose instructions
// are read on a Device they cannot see.
func (i *Instructions) reached(ctx context.Context, c *common.Caller, at *instructed, id string) error {
	if at.table == "devices" {
		_, err := c.Reached(ctx, i.DB, id, false)
		return err
	}
	if err := common.Held(ctx, i.DB, at.table, id, at.thing); err != nil {
		return err
	}
	if at.table != "groups" {
		return nil
	}
	ok, err := groupReached(ctx, i.DB, c, id)
	if err == nil && !ok {
		return common.ErrNotYours
	}
	return err
}

// orNull is s, or null for none.
func orNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}
