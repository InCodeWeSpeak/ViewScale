// Table: is rows read as they are: whatever columns a statement
// answers, in the order it answers them, written out as JSON objects in that
// order. It is how a route answers a record without a struct for every
// column list, and how a list answers any table the same way.

// List: the one way a list is read, the same on every route that
// answers rows:
//
//	?page= ?limit=                  which rows: 50 by default, 200 at most
//	?sort= ?dir=                    any column the rows carry, asc or desc
//	?q=                             any searched column the rows carry contains it
//	?<column>=                      that column is it; empty is empty (NULL)
//	?<column>_from= ?<column>_to=   that column is at least, at most
//	?any=<column>=<value>,...       any one of these alternatives, each all of
//	                                its filters, beside the rest
//	?resolve=true                   each id the rows carry, with its record
//
// The columns are the list's own table's, so what a row shows is what can be
// asked about it. Any other parameter is a 400 naming it. Scope is not a
// filter: it is what the caller may see at all.

package common

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Row is one row: its columns, in order, and their values.
type Row struct {
	Cols []string
	Vals []any
}

// Get is the column's value, and whether the row has it.
func (r *Row) Get(col string) (any, bool) {
	for i, c := range r.Cols {
		if c == col {
			return r.Vals[i], true
		}
	}
	return nil, false
}

// String is the column's value when it is text.
func (r *Row) String(col string) (string, bool) {
	v, _ := r.Get(col)
	s, ok := v.(string)
	return s, ok
}

// Set replaces the column's value, or adds the column at the end.
func (r *Row) Set(col string, v any) {
	for i, c := range r.Cols {
		if c == col {
			r.Vals[i] = v
			return
		}
	}
	r.Cols = append(r.Cols, col)
	r.Vals = append(r.Vals, v)
}

// Clone is a copy that can be changed apart from r.
func (r *Row) Clone() *Row {
	return &Row{Cols: append([]string(nil), r.Cols...), Vals: append([]any(nil), r.Vals...)}
}

// MarshalJSON is the row as an object, its columns in order.
func (r *Row) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, c := range r.Cols {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(c)
		b.Write(k)
		b.WriteByte(':')
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(r.Vals[i]); err != nil {
			return nil, err
		}
		b.Truncate(b.Len() - 1) // the encoder's newline
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// Querier is what a statement runs on: the database or a transaction.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Rows runs q and answers every row it gives.
func Rows(ctx context.Context, db Querier, q string, args ...any) ([]*Row, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []*Row
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		for i, v := range vals {
			// Text comes back as bytes from some drivers; it is text here.
			if b, ok := v.([]byte); ok {
				vals[i] = string(b)
			}
		}
		out = append(out, &Row{Cols: cols, Vals: vals})
	}
	return out, rows.Err()
}

// One is the first row q gives, or nil when it gives none.
func One(ctx context.Context, db Querier, q string, args ...any) (*Row, error) {
	all, err := Rows(ctx, db, q, args...)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	return all[0], nil
}

// Expr is a piece of SQL and what it binds, in the order its placeholders
// come. A rule is written once over these, so the same rule can be bound to
// one caller's id or read off a row.
type Expr struct {
	SQL  string
	Args []any
}

// Bound is one placeholder, binding v.
func Bound(v any) Expr { return Expr{SQL: "?", Args: []any{v}} }

// Raw is SQL that binds nothing.
func Raw(s string) Expr { return Expr{SQL: s} }

// TableOf is parts joined in order: text, an Expr, text, an Expr, ...; a string
// part is raw SQL.
func TableOf(parts ...any) Expr {
	var b strings.Builder
	var args []any
	for _, p := range parts {
		switch v := p.(type) {
		case string:
			b.WriteString(v)
		case Expr:
			b.WriteString(v.SQL)
			args = append(args, v.Args...)
		default:
			panic("table.Of: a part is a string or an Expr")
		}
	}
	return Expr{SQL: b.String(), Args: args}
}

// Placeholders is n question marks, comma separated.
func Placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return "?" + strings.Repeat(",?", n-1)
}

// Strings is ss as bound values.
func Strings(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// Patch is a write's columns, put one at a time: Set and Args are what an
// UPDATE takes, Cols the columns put, in order, for an INSERT.
type Patch struct {
	Cols []string
	Args []any
}

// Put adds col with its value.
func (p *Patch) Put(col string, v any) {
	p.Cols = append(p.Cols, col)
	p.Args = append(p.Args, v)
}

// Set is the patch as an UPDATE's SET list.
func (p *Patch) Set() string {
	parts := make([]string, len(p.Cols))
	for i, c := range p.Cols {
		parts[i] = c + "=?"
	}
	return strings.Join(parts, ",")
}

// Unique is err as AlreadyExists(thing) when a unique index refused the
// write, and err otherwise.
func Unique(err error, thing string) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return AlreadyExists(thing)
	}
	return err
}

// Held is NotFound(thing) unless table holds id.
func Held(ctx context.Context, q Querier, table, id, thing string) error {
	var ok int
	err := q.QueryRowContext(ctx, "SELECT 1 FROM "+table+" WHERE id=?", id).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) {
		return NotFound(thing)
	}
	return err
}

// refs are the table each id a body may carry is in, and what it is called.
var refs = map[string][2]string{
	"policy_id":  {"policies", "Policy"},
	"segment_id": {"segments", "Segment"},
	"group_id":   {"groups", "Group"},
}

// RefMode is how an id sent in a body may be left out.
type RefMode int

const (
	// Clearable: empty or null clears it, answered as null.
	Clearable RefMode = iota
	// MustRef: empty, null or absent is a 400.
	MustRef
	// Optional: empty or null is the same as absent.
	Optional
)

// Ref is an id sent in a body, read one way on every route: the id, or nil
// for one cleared, and whether it was sent at all. What it names is a record
// that is there, or 404.
func Ref(ctx context.Context, q Querier, b Body, field string, mode RefMode) (id *string, sent bool, err error) {
	v, err := b.OptText(field, 64)
	if err != nil {
		return nil, false, err
	}
	if v == "" {
		switch {
		case mode == MustRef:
			return nil, false, Required(field)
		case mode == Clearable && b.Has(field):
			return nil, true, nil
		}
		return nil, false, nil
	}
	ref := refs[field]
	if err := Held(ctx, q, ref[0], v, ref[1]); err != nil {
		return nil, false, err
	}
	return &v, true, nil
}

// Count is the one number q answers.
func Count(ctx context.Context, db Querier, q string, args ...any) (int64, error) {
	var n int64
	err := db.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

// Exists is whether q answers a row.
func Exists(ctx context.Context, db Querier, q string, args ...any) (bool, error) {
	var first any
	err := db.QueryRowContext(ctx, q, args...).Scan(&first)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// ListOf is one list.
type ListOf struct {
	// Name is the key the rows are answered under.
	Name string
	// From is the table, with its one join if any.
	From string
	// FromArgs are what a From with a subquery binds, ahead of the scope's.
	FromArgs []any
	// Cols are its columns, comma separated, qualified by table where there
	// is a join.
	Cols string
	// Also are the joined row's columns a list is narrowed, searched and
	// sorted by, and never answers.
	Also  string
	Scope []Expr
	Sort  string
	Desc  bool
	// Viewer is who the ids are resolved for.
	Viewer Viewer
	// Flags are columns worked out as 0 or 1, answered true or false and
	// narrowed by ?<col>=true or false.
	Flags []string
	// Arrays are columns worked out as a JSON array, answered as one.
	Arrays []string
	// Unresolved are columns ?resolve=true leaves as they are: user_id on a
	// member row is that row.
	Unresolved []string
}

var paging = []string{"page", "limit", "sort", "dir", "q", "resolve"}

// searched are what ?q= looks in: the columns a person types into a search
// box. Never a body, a payload, a pattern, a prompt or notes, which made one
// search read every large field of every row.
var searched = map[string]bool{}

// searchedResolved are what ?q= looks in too when the call asks for
// ?resolve=true: the names of the records a row points at, which the answer
// then carries, so what was found by them is there to be seen.
var searchedResolved = map[string]bool{"policy_name": true, "group_name": true, "segment_name": true}

func init() {
	for _, c := range strings.Fields("name description hostname email owner_name owner_email actor_email actor_name device_name path label code ip os user_agent subject requester") {
		searched[c] = true
	}
}

// column is an answered name, the column it is, and how it is selected:
// "users.id AS user_id" answers users.id as user_id.
type column struct{ name, col, sel string }

func columns(cols string) []column {
	var out []column
	for _, c := range strings.Split(cols, ",") {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if col, name, as := strings.Cut(c, " AS "); as {
			out = append(out, column{name, col, c})
			continue
		}
		name := c[strings.LastIndex(c, ".")+1:]
		out = append(out, column{name, c, c})
	}
	return out
}

func find(cols []column, name string) (string, bool) {
	for _, c := range cols {
		if c.name == name {
			return c.col, true
		}
	}
	return "", false
}

var rangeParam = regexp.MustCompile(`^(.+)_(from|to)$`)

// Like is a search as the pattern it is matched with: the search with a %
// either side, refused past forty-eight bytes.
func Like(q string) (string, error) {
	if len(q) > 48 {
		return "", Exceeds("q", "50 bytes")
	}
	return "%" + q + "%", nil
}

// Resolving is whether the call asks for ?resolve=true.
func Resolving(r *http.Request) (bool, error) {
	v, ok := r.URL.Query()["resolve"]
	if !ok {
		return false, nil
	}
	if len(v) == 0 || v[len(v)-1] != "true" {
		return false, MustBe("resolve", "true or omitted")
	}
	return true, nil
}

// ListAnswer answers the list o as r asks for it.
func ListAnswer(ctx context.Context, w http.ResponseWriter, r *http.Request, db *sql.DB, o ListOf) error {
	out, err := ListRead(ctx, r, db, o)
	if err != nil {
		return err
	}
	return JSON(w, http.StatusOK, out)
}

// FiltersMost is the most filters one list request may carry, any= and
// column=value together.
const FiltersMost = 100

// ListRead is the answer ListAnswer sends, for a route that adds to its rows:
// the rows under o.Name, with total, page and size. user_id=me narrows to the
// viewer's own.
func ListRead(ctx context.Context, r *http.Request, db *sql.DB, o ListOf) (map[string]any, error) {
	resolve, err := Resolving(r)
	if err != nil {
		return nil, err
	}
	cols := columns(o.Cols)
	asked := append(slices.Clone(cols), columns(o.Also)...)
	var where []string
	var args []any
	for _, s := range o.Scope {
		where = append(where, s.SQL)
		args = append(args, s.Args...)
	}
	q := r.URL.Query()
	// filter is one parameter as a condition on the rows. Past FiltersMost
	// the conditions are refused: each is a level of the statement, and the
	// database stops at a thousand.
	filters := 0
	filter := func(key, value string) (string, []any, error) {
		if filters++; filters > FiltersMost {
			return "", nil, Exceeds("Request query", fmt.Sprintf("%d filters", FiltersMost))
		}
		if key == "user_id" && value == "me" {
			value = o.Viewer.UserID
		}
		if slices.Contains(o.Flags, key) {
			if value != "true" && value != "false" {
				return "", nil, MustBe(key, "a boolean")
			}
			col, _ := find(asked, key)
			return col + "=?", []any{map[string]int{"true": 1, "false": 0}[value]}, nil
		}
		if col, ok := find(asked, key); ok {
			if value == "" {
				return col + " IS NULL", nil, nil
			}
			return col + "=?", []any{value}, nil
		}
		if m := rangeParam.FindStringSubmatch(key); m != nil {
			col, ok := find(asked, m[1])
			if !ok {
				return "", nil, Unknown("parameter", key)
			}
			op := ">="
			if m[2] == "to" {
				op = "<="
			}
			return col + op + "?", []any{number(value)}, nil
		}
		return "", nil, Unknown("parameter", key)
	}
	// Every any= is one alternative: filters written as their own parameters
	// would be, column=value, comma separated, all of which hold. Together the
	// alternatives are one condition, any of them, beside the rest.
	var anyOf []string
	var anyArgs []any
	for _, p := range Query(r.URL) {
		key, value := p[0], p[1]
		if slices.Contains(paging, key) {
			continue
		}
		if key == "any" {
			var all []string
			for _, f := range strings.Split(value, ",") {
				k, v, ok := strings.Cut(f, "=")
				if !ok {
					return nil, MustBe("any", "filters, column=value, comma separated")
				}
				cond, a, err := filter(k, v)
				if err != nil {
					return nil, err
				}
				all = append(all, cond)
				anyArgs = append(anyArgs, a...)
			}
			anyOf = append(anyOf, "("+strings.Join(all, " AND ")+")")
			continue
		}
		cond, a, err := filter(key, value)
		if err != nil {
			return nil, err
		}
		where = append(where, cond)
		args = append(args, a...)
	}
	if len(anyOf) > 0 {
		where = append(where, "("+strings.Join(anyOf, " OR ")+")")
		args = append(args, anyArgs...)
	}
	if search := strings.TrimSpace(q.Get("q")); search != "" {
		like, err := Like(search)
		if err != nil {
			return nil, err
		}
		var in []string
		for _, c := range asked {
			if searched[c.name] || (resolve && searchedResolved[c.name]) {
				in = append(in, c.col+" LIKE ?")
				args = append(args, like)
			}
		}
		if len(in) == 0 {
			return nil, Unknown("parameter", "q")
		}
		where = append(where, "("+strings.Join(in, " OR ")+")")
	}
	sort := o.Sort
	if q.Has("sort") {
		sort = q.Get("sort")
	}
	sortCol, ok := find(asked, sort)
	if !ok {
		return nil, Unknown("sort", sort)
	}
	dir := "ASC"
	if d := q.Get("dir"); d == "desc" || (!q.Has("dir") && !q.Has("sort") && o.Desc) {
		dir = "DESC"
	}
	// A page far past any list is still a number the database can bind.
	page := min(1_000_000, max(0, integer(q.Get("page"), 0)))
	limit := min(200, max(1, integer(q.Get("limit"), 50)))

	w2 := ""
	if len(where) > 0 {
		w2 = " WHERE " + strings.Join(where, " AND ")
	}
	selected := make([]string, len(cols))
	for i, c := range cols {
		selected[i] = c.sel
	}
	all := append(slices.Clone(o.FromArgs), args...)
	found, err := Rows(ctx, db, "SELECT "+strings.Join(selected, ",")+" FROM "+o.From+w2+" ORDER BY "+sortCol+" "+dir+" LIMIT ? OFFSET ?",
		append(slices.Clone(all), limit, page*limit)...)
	if err != nil {
		return nil, err
	}
	var total int64
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+o.From+w2, all...).Scan(&total); err != nil {
		return nil, err
	}
	for _, row := range found {
		for _, f := range o.Flags {
			if v, ok := row.Get(f); ok {
				row.Set(f, v == int64(1))
			}
		}
		Arrays(row, o.Arrays...)
	}
	if found == nil {
		found = []*Row{}
	}
	if resolve {
		if found, err = ResolveSkipping(ctx, db, o.Viewer, found, o.Unresolved); err != nil {
			return nil, err
		}
	}
	return map[string]any{o.Name: found, "total": total, "page": page, "size": limit}, nil
}

// Arrays reads each of cols on row, a JSON array as text, as the list it is.
func Arrays(row *Row, cols ...string) {
	if row == nil {
		return
	}
	for _, c := range cols {
		if v, ok := row.Get(c); ok {
			list := []any{}
			if s, isText := v.(string); isText {
				json.Unmarshal([]byte(s), &list)
			}
			row.Set(c, list)
		}
	}
}

// integer is s as a whole number, or d when it is none.
func integer(s string, d int64) int64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if s == "" || err != nil || f != f || f > 1e18 || f < -1e18 {
		return d
	}
	return int64(f)
}

// number is a range's bound: a number when it is one, as written otherwise.
func number(s string) any {
	if s == "" {
		return s
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return s
}

// Viewer is who ids are resolved for: a record is read through their own
// membership.
type Viewer struct {
	UserID string
}

// ViewerOf is a caller.
func ViewerOf(c *Caller) Viewer { return Viewer{UserID: c.UserID} }

// names are each column that names another record, and the kind it names.
// Not sso_client_id, a client at the single sign-on provider, and not a
// Device's join code.
var names = map[string]string{
	"user_id":       "user",
	"owner_id":      "user",
	"issuer_id":     "user",
	"invited_by_id": "user",
	"added_by_id":   "user",
	"policy_id":     "policy",
	"segment_id":    "segment",
	"group_id":      "group",
	"device_id":     "device",
	"session_id":    "session",
	"connection_id": "session",
}

// lists are each column that is a list of ids, the kind they name, and the
// key the records go under.
var lists = map[string][2]string{
	"segment_ids": {"segment", "segments"},
	"device_ids":  {"device", "devices"},
}

// reader is how a kind is read, and who may read it: the rule its own route
// answers by, over the viewer's account. table holds the record's id. A
// person is shown as the members list shows them, with their role, which is
// users a second time in the statement, so the viewer alone goes by another
// name there.
type reader struct {
	table, from, cols string
	may               *Expr
}

func prefixed(table, cols string) string {
	return table + "." + strings.ReplaceAll(cols, ",", ","+table+".")
}

func readerOf(kind, viewer string) reader {
	me := Raw(viewer + ".id")
	may := func(e Expr) *Expr { return &e }
	switch kind {
	case "user":
		return reader{table: "users", from: "users", cols: "users.id,users.first_name,users.last_name,users.email,users.role,users.last_login_at"}
	case "group":
		return reader{table: "groups", from: "groups", cols: prefixed("groups", NamedCols)}
	case "segment":
		return reader{table: "segments", from: "segments", cols: prefixed("segments", NamedCols),
			may: may(SeesSegment("segments", me))}
	case "device":
		return reader{table: "devices", from: DeviceFrom, cols: prefixed("devices", DeviceCols),
			may: may(Reaches("devices", me, true))}
	case "policy":
		return reader{table: "policies", from: "policies", cols: prefixed("policies", PolicyCols),
			may: may(SeesPolicy("policies", me))}
	case "session":
		// All the Connections are an admin's; anybody's own are theirs.
		return reader{table: "sessions", from: "sessions", cols: prefixed("sessions", SessionCols),
			may: may(TableOf("sessions.user_id=", me))}
	}
	panic("no kind " + kind)
}

// ResolveSkipping is ?resolve=true on any read: every row exactly as the plain read
// answers it, and beside each column that names another record that record,
// under the column's name without _id (user_id gets user), as its own route
// would show it to this viewer. No id, a record that is gone, and one the
// viewer could not read there are all null. A column that is a list of ids
// gets the list of records beside it, those gone or not to be read left out.
// One query per kind of record the rows name, never one a row. The columns in
// skip are left as they are.
func ResolveSkipping(ctx context.Context, db *sql.DB, who Viewer, found []*Row, skip []string) ([]*Row, error) {
	wanted := map[string][]string{}
	var kinds []string
	want := func(kind string, v any) {
		id, isText := v.(string)
		if !isText {
			return
		}
		if _, seen := wanted[kind]; !seen {
			kinds = append(kinds, kind)
		}
		if !slices.Contains(wanted[kind], id) {
			wanted[kind] = append(wanted[kind], id)
		}
	}
	for _, r := range found {
		for i, col := range r.Cols {
			if slices.Contains(skip, col) {
				continue
			}
			if kind, ok := names[col]; ok {
				want(kind, r.Vals[i])
			}
			if l, ok := lists[col]; ok {
				ids, _ := r.Vals[i].([]any)
				for _, id := range ids {
					want(l[0], id)
				}
			}
		}
	}
	records := map[string]map[string]*Row{}
	now := Now()
	for _, kind := range kinds {
		// The viewer's account, read beside the records; beside people it is
		// users a second time, and goes by viewers.
		viewer, join := "users", "users"
		if kind == "user" {
			viewer, join = "viewers", "users AS viewers"
		}
		k := readerOf(kind, viewer)
		list, _ := json.Marshal(wanted[kind])
		parts := []any{"SELECT " + k.cols + " FROM " + k.from +
			"\n      JOIN " + join + " ON " + viewer + ".id=", Bound(who.UserID),
			" AND " + viewer + ".disabled_at IS NULL AND ", Framed(viewer, now),
			"\n      WHERE " + k.table + ".id IN (SELECT value FROM json_each(", Bound(string(list)), "))"}
		if k.may != nil {
			parts = append(parts, " AND ("+viewer+".role IN ('admin','owner') OR ", *k.may, ")")
		}
		q := TableOf(parts...)
		rows, err := Rows(ctx, db, q.SQL, q.Args...)
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", kind, err)
		}
		by := map[string]*Row{}
		for _, r := range rows {
			id, _ := r.Get("id")
			by[fmt.Sprint(id)] = r
		}
		records[kind] = by
	}
	out := make([]*Row, len(found))
	for i, r := range found {
		o := r.Clone()
		for j, col := range r.Cols {
			if slices.Contains(skip, col) {
				continue
			}
			if l, ok := lists[col]; ok {
				ids, _ := r.Vals[j].([]any)
				got := []*Row{}
				for _, id := range ids {
					if rec := records[l[0]][fmt.Sprint(id)]; rec != nil {
						got = append(got, rec)
					}
				}
				o.Set(l[1], got)
				continue
			}
			kind, ok := names[col]
			if !ok {
				continue
			}
			key := strings.TrimSuffix(col, "_id")
			v := r.Vals[j]
			if v == nil {
				o.Set(key, nil)
				continue
			}
			if rec := records[kind][fmt.Sprint(v)]; rec != nil {
				o.Set(key, rec)
			} else {
				o.Set(key, nil)
			}
		}
		out[i] = o
	}
	return out, nil
}
