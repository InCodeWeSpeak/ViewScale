// Trail: the audit trail: every write that arrived over the API,
// recorded after it was answered, with who sent it, from where, the method,
// the path, the status and the body. Reads are not recorded: the console
// polls, and a trail of that says nothing about what anybody did. A channel
// opening is recorded too, by the connect gate, as a row of its own.
//
// Recorded mechanically rather than named at each route: a list of event
// names kept by hand is a second description of what the code does, and it
// drifts.

package common

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// secretFields are never kept as sent, wherever they appear in a body.
var secretFields = []string{"sso_client_secret", "code", "token", "password"}

const (
	// payloadMax is the most of a body kept, and pathMax of a path.
	payloadMax = 4000
	pathMax    = 200
	// trailMost is the most rows the trail holds, whatever its retention: past
	// it the oldest go. One account looping a cheap write would otherwise fill
	// the database before retention did.
	trailMost = 100_000
)

// TrailRow is one row of the trail.
type TrailRow struct {
	DeviceID string
	Method   string
	Path     string
	Status   int
	Payload  *string
}

// WriteTrail adds row for c's caller in tx, naming its Device, by id and by
// the name it has now, only where that Device is there: a path can name one
// that never was, or one the call just deleted. One write in a hundred, at random,
// also takes away the rows past most, oldest first and a thousand at most:
// counting where the ceiling is reads that many rows, so no write pays for it
// every time.
func WriteTrail(ctx context.Context, tx *sql.Tx, c *Call, row TrailRow) error {
	actorType := c.ActorType
	if actorType == "" {
		actorType = "anon"
	}
	// Only a name actually set is kept; the address is a column of its own.
	var name *string
	if c.ActorName != "" && c.ActorName != c.ActorEmail {
		name = &c.ActorName
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO audit (ts,connection_id,device_id,device_name,ip,actor_type,actor_email,actor_name,method,path,status,payload)
		 VALUES (?,?,(SELECT id FROM devices WHERE id=?),(SELECT name FROM devices WHERE id=?),?,?,?,?,?,?,?,?)`,
		time.Now().Unix(), null(c.SessionID), null(row.DeviceID), null(row.DeviceID), c.IP,
		actorType, null(c.ActorEmail), name, row.Method, databaseCut(row.Path, pathMax), row.Status, row.Payload,
	); err != nil {
		return err
	}
	if rand.IntN(100) != 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx,
		`DELETE FROM audit WHERE id IN (SELECT id FROM audit
		   WHERE ts<(SELECT ts FROM audit ORDER BY ts DESC LIMIT 1 OFFSET ?) ORDER BY ts LIMIT 1000)`,
		trailMost-1)
	return err
}

// RecordTrail is c as a row, once it has been answered with status: nothing for
// a read, for a call not Trailed, or for one marked Unrecorded.
func RecordTrail(ctx context.Context, db *sql.DB, c *Call, status int) error {
	if !c.Trailed || c.Unrecorded || c.Method == "GET" || c.Method == "HEAD" || c.Method == "OPTIONS" {
		return nil
	}
	payload, keep := PayloadOf(c)
	if !keep {
		return nil
	}
	deviceID := c.DeviceID
	if deviceID == "" {
		deviceID = DeviceIn(c.Path)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := WriteTrail(ctx, tx, c, TrailRow{DeviceID: deviceID, Method: c.Method, Path: c.Path, Status: status, Payload: payload}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return SweepTrail(ctx, db)
}

// SweepTrail is what ages out, one call in a hundred: nothing runs on a clock,
// so a busy app server nobody reads still drops its expired rows. The oldest
// thousand at most.
func SweepTrail(ctx context.Context, db *sql.DB) error {
	if rand.IntN(100) != 0 {
		return nil
	}
	return SweepTrailNow(ctx, db)
}

// SweepTrailNow takes away the rows past the retention, the oldest thousand at
// most, as a read of the trail does every time.
func SweepTrailNow(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx,
		`DELETE FROM audit WHERE id IN (SELECT id FROM audit
		   WHERE `+SettingSQL("retention_days")+`>0
		     AND ts<?-`+SettingSQL("retention_days")+`*86400 ORDER BY ts LIMIT 1000)`,
		time.Now().Unix())
	return err
}

// PayloadOf is what of c's body is kept, and whether c is kept at all.
//
// A body is kept as it came, but for any secret by name, and but for the
// agent endpoint: what is sent there is a command, chat, a file or a
// password as often as not, so only a tool call is kept, as the tool and the
// names of the arguments it was sent. The handshake and the tool list are
// not something an agent did, and are not kept at all.
func PayloadOf(c *Call) (*string, bool) {
	if c.Body == "" {
		return nil, true
	}
	if agentCall(c.Parts) {
		if !json.Valid([]byte(c.Body)) {
			// Not JSON: recorded, but nothing of it kept.
			return nil, true
		}
		// Read loosely, each part on its own, so a part of the wrong shape
		// is nothing rather than the whole call unread.
		var call struct {
			Method any             `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal([]byte(c.Body), &call)
		if call.Method != "tools/call" {
			return nil, false
		}
		var params struct {
			Name      any             `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(call.Params, &params)
		var given map[string]json.RawMessage
		_ = json.Unmarshal(params.Arguments, &given)
		var tool any
		if s, ok := params.Name.(string); ok && named.MatchString(s) {
			tool = s
		}
		args := []string{}
		for _, k := range slices.Sorted(maps.Keys(given)) {
			if named.MatchString(k) && len(args) < 30 {
				args = append(args, k)
			}
		}
		b, _ := Marshal(map[string]any{"tool": tool, "arguments": args})
		s := string(b)
		return &s, true
	}

	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(c.Body), &fields) == nil {
		withheld := false
		for _, f := range secretFields {
			if _, ok := fields[f]; ok {
				fields[f] = json.RawMessage(`"withheld"`)
				withheld = true
			}
		}
		if withheld {
			b, _ := Marshal(fields)
			s := databaseCut(string(b), payloadMax)
			return &s, true
		}
	}
	s := databaseCut(c.Body, payloadMax)
	return &s, true
}

// named is a name an agent's tool or argument could have; anything else is
// something the agent wrote, and not kept.
var named = regexp.MustCompile(`^[a-z_]{1,40}$`)

// agentCall is the agent endpoint, /api/mcp, matched on the whole path.
func agentCall(parts []string) bool {
	return len(parts) == 2 && parts[0] == "api" && parts[1] == "mcp"
}

// DeviceIn is the Device a path names: /.../devices/mch_...
func DeviceIn(path string) string {
	_, after, ok := strings.Cut(path, "/devices/")
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(after, "/")
	if !strings.HasPrefix(id, "mch_") {
		return ""
	}
	return id
}

// cut is s to at most n bytes, not splitting a character.
func databaseCut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func null(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
