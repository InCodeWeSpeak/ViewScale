// Records: the records Devices are arranged with: Segments and
// Groups, which are the same named record with different consequences, and
// the tables that only pair two records, a member and a Segment, a member
// and a Policy, and a member and a Device.

package routes

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// Records is the Segments, Groups and pairs.
type Records struct{ DB *sql.DB }

// Register adds the routes.
func (rt *Records) Register(handle common.Handle) {
	segments := rt.named(named{
		store: data.SegmentsTable, thing: "Segment", prefix: "seg",
		write: common.Admin, narrow: true,
		// Refused while any Device or code is in it: a Device has to belong
		// to a Segment, because somebody has to be able to reach it.
		blockDelete: func(ctx context.Context, c *common.Caller, id string) (string, error) {
			for _, b := range []struct {
				held func(context.Context, *sql.DB, string) (bool, error)
				why  string
			}{
				{data.SegmentsHoldDevices, "Devices"},
				{data.SegmentsNamedByJoinCodes, "join codes"},
			} {
				if in, err := b.held(ctx, rt.DB, id); err != nil || in {
					return b.why, err
				}
			}
			return "", nil
		},
	})
	handle("/api/segments", segments)
	handle("/api/segments/{id}", segments)
	rt.groups(handle)
}

// answerer is what a route answers with.
type answerer = func(http.ResponseWriter, *http.Request) error

// recordTaken is err as AlreadyExists(taken) when the name is already taken, and err
// otherwise.
func recordTaken(err error, taken string) error {
	if errors.Is(err, data.ErrRecordNameTaken) {
		return common.AlreadyExists(taken)
	}
	return err
}

// named is one kind of named record: a unique name and a description. What
// differs is who may write one and what stops a delete.
type named struct {
	store         data.NamedTable
	thing, prefix string
	write         common.Role
	// narrow lists, below admin, only the Segments the caller is let into.
	narrow      bool
	blockDelete func(context.Context, *common.Caller, string) (string, error)
	mayWrite    func(context.Context, *common.Caller, string) (bool, error)
}

func (rt *Records) named(o named) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		id := r.PathValue("id")
		if r.Method == http.MethodGet {
			c, err := common.Require(ctx, rt.DB, r, common.Operator)
			if err != nil {
				return err
			}
			var narrow *common.Expr
			if o.narrow && c.Role.Rank() < common.Admin.Rank() {
				letIn := c.SegmentsLetIn("id")
				narrow = &letIn
			}
			return common.ListAnswer(ctx, w, r, rt.DB, data.NamedList(o.store, narrow, common.ViewerOf(c)))
		}

		c, err := common.Require(ctx, rt.DB, r, o.write)
		if err != nil {
			return err
		}
		b, err := common.ParseBody(common.From(ctx).Body)
		if err != nil {
			return err
		}
		taken := o.thing + " name"

		if r.Method == http.MethodPost && id == "" {
			made := common.NewID(o.prefix)
			p, err := rt.fields(b, true)
			if err != nil {
				return err
			}
			row, err := data.NamedCreate(ctx, rt.DB, o.store, made, p)
			if err != nil {
				return recordTaken(err, taken)
			}
			return common.JSON(w, http.StatusCreated, row)
		}

		if id == "" {
			return common.NotAllowed()
		}
		if err := common.Held(ctx, rt.DB, o.store.Table, id, o.thing); err != nil {
			return err
		}
		if o.mayWrite != nil {
			ok, err := o.mayWrite(ctx, c, id)
			if err != nil {
				return err
			}
			if !ok {
				return common.ErrNotYours
			}
		}

		switch r.Method {
		case http.MethodPatch:
			p, err := rt.fields(b, false)
			if err != nil {
				return err
			}
			if len(p.Cols) > 0 {
				if err := data.NamedUpdate(ctx, rt.DB, o.store, id, p); err != nil {
					return recordTaken(err, taken)
				}
			}
			return common.Empty(w)
		case http.MethodDelete:
			if o.blockDelete != nil {
				why, err := o.blockDelete(ctx, c, id)
				if err != nil {
					return err
				}
				if why != "" {
					return common.InUse(o.thing, why)
				}
			}
			if err := data.NamedDelete(ctx, rt.DB, o.store, id); err != nil {
				return err
			}
			return common.Empty(w)
		}
		return common.NotAllowed()
	}
}

// fields are the fields a person writes.
func (rt *Records) fields(b common.Body, creating bool) (common.Patch, error) {
	var p common.Patch
	for _, f := range []string{"name", "description"} {
		if !b.Has(f) && !(creating && f == "name") {
			continue
		}
		var v string
		var err error
		switch {
		case f == "name":
			v, err = b.MustText("name", 120)
		case creating:
			v, err = b.OptText(f, 2000)
		default:
			v, err = b.OptText(f, 4000)
		}
		if err != nil {
			return p, err
		}
		if v == "" && b[f] == nil {
			p.Put(f, nil)
		} else {
			p.Put(f, v)
		}
	}
	return p, nil
}
