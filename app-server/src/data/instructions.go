// Instructions: the statements behind /api/instructions.

package data

import (
	"context"
	"database/sql"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// instructionsOfSettings is the settings' instructions, under the id they go by.
func instructionsOfSettings(ctx context.Context, db *sql.DB) (*common.Row, error) {
	return common.One(ctx, db, "SELECT 'settings' AS id,'organization' AS kind,'ViewScale' AS name,"+
		common.SettingSQL("person_instruction")+" AS person_instruction,"+common.SettingSQL("agent_instruction")+" AS agent_instruction")
}

func instructionsSelect(table, kind string) string {
	return "SELECT id,'" + kind + "' AS kind,name,person_instruction,agent_instruction FROM " + table
}

// instructionsOf are the instructions of every record in table, by name; where
// names the ones to read, when it is not nil.
func instructionsOf(ctx context.Context, db *sql.DB, table, kind string, where *common.Expr) ([]*common.Row, error) {
	q := instructionsSelect(table, kind)
	var args []any
	if where != nil {
		q += " WHERE " + where.SQL
		args = where.Args
	}
	return common.Rows(ctx, db, q+" ORDER BY name COLLATE NOCASE", args...)
}

// InstructionsList is the settings' instructions and, with lists, those of the
// Segments, Policies and Groups, in the order they are read. segments is the
// condition on a Segment's id and policies a subquery of Policy ids, nil for
// every one.
func InstructionsList(ctx context.Context, db *sql.DB, lists bool, segments, policies *common.Expr) ([]*common.Row, error) {
	first, err := instructionsOfSettings(ctx, db)
	if err != nil {
		return nil, err
	}
	out := []*common.Row{first}
	if !lists {
		return out, nil
	}
	var seen *common.Expr
	if policies != nil {
		e := common.TableOf("id IN (", *policies, ")")
		seen = &e
	}
	for _, l := range []struct {
		table, kind string
		where       *common.Expr
	}{{"segments", "segment", segments}, {"policies", "policy", seen}, {"groups", "group", nil}} {
		rows, err := instructionsOf(ctx, db, l.table, l.kind, l.where)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// InstructionsOfDevice are the instructions that apply to the Device m, in
// the order they are read: the settings, its Segment, its Policy, its Group and
// the Device itself.
func InstructionsOfDevice(ctx context.Context, db *sql.DB, m *common.Row) ([]*common.Row, error) {
	first, err := instructionsOfSettings(ctx, db)
	if err != nil {
		return nil, err
	}
	out := []*common.Row{first}
	id, _ := m.String("id")
	for _, l := range []struct{ table, kind, id string }{
		{"segments", "segment", text(m, "segment_id")},
		{"policies", "policy", text(m, "policy_id")},
		{"groups", "group", text(m, "group_id")},
		{"devices", "device", id},
	} {
		if l.id == "" {
			continue
		}
		row, err := common.One(ctx, db, instructionsSelect(l.table, l.kind)+" WHERE id=?", l.id)
		if err != nil {
			return nil, err
		}
		if row != nil {
			out = append(out, row)
		}
	}
	return out, nil
}

func text(m *common.Row, col string) string {
	s, _ := m.String(col)
	return s
}

// InstructionsUpdate writes the columns p puts on the record id in table. A
// Device keeps no updated_at.
func InstructionsUpdate(ctx context.Context, db *sql.DB, table, id string, p common.Patch) error {
	if table != "devices" {
		p.Put("updated_at", common.Now())
	}
	_, err := db.ExecContext(ctx, "UPDATE "+table+" SET "+p.Set()+" WHERE id=?", append(p.Args, id)...)
	return err
}
