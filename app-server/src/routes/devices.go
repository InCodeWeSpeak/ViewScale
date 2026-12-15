// Devices: is /api/devices: the Devices, their records, and Install from a
// session's Connect page.
//
// Connect: the one way onto a Device: the connect gate. Who is
// asking, what they reach, whether the Device is there, the trail row,
// last_accessed_at and the opening itself are decided and written here,
// once, the same for every kind of client.
//
// Invites: is /api/devices/<id>/invites: sharing a Device with one more member, or a guest with no account, by somebody
// connected to it, the host, for as long as the host stays connected.
//
// Only a person on the Device's Connect page invites, so the host is always
// a person's Connection with a channel open to the Device. The hub is what
// knows that; it keeps the host from then on, and ends the host's invites
// when they have gone a minute. A member's open invite is reach, so their
// agents reach the Device too; a guest's is a link, joined at /api/devices/<id>/invites/<id>/join.
// An invite lets somebody onto the computer, never into its record.

package routes

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// Devices is the Devices.
type Devices struct {
	DB  *sql.DB
	Hub *common.Hub
}

// Register adds the routes.
func (m *Devices) Register(handle common.Handle) {
	handle("/api/devices", func(w http.ResponseWriter, r *http.Request) error {
		if r.Method == http.MethodPost {
			return m.addJumpDevice(w, r)
		}
		return m.list(w, r)
	})
	handle("/api/devices/{device}", m.device)
	handle("/api/devices/{device}/install", m.install)
	handle("/api/devices/{device}/connections", m.connections)
	handle("/api/devices/{device}/connections/{connection}", m.connection)
}

const (
	notesMost = 5000
)

// list is the only read. Naming one Device narrows this list rather than
// answering a shape of its own, so the screen showing one and the screen
// showing forty read the same answer. A Limited member reads it too, narrowed
// to the Devices listed for them.
func (m *Devices) list(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return common.NotAllowed()
	}
	ctx := r.Context()
	c, err := common.Require(ctx, m.DB, r, common.Limited)
	if err != nil {
		return err
	}
	if err := sweep(ctx, m.DB, c.Settings); err != nil {
		return err
	}
	// The code a Device joined with is answered to an admin and up: a
	// permanent one seats Device after Device, and a Device since moved out
	// of its Segment would hand a member of the new one a way into the old.
	// Anybody may still narrow by it.
	admin := c.Role.Rank() >= common.Admin.Rank()
	return common.ListAnswer(ctx, w, r, m.DB, data.DeviceList(c, admin))
}

// sweep deletes the installed Devices offline longer than
// delete_inactive_days allows; 0 deletes none.
func sweep(ctx context.Context, db *sql.DB, s *common.Settings) error {
	if s.DeleteInactiveDays <= 0 {
		return nil
	}
	return data.DeviceDeleteInactive(ctx, db, common.Now()-s.DeleteInactiveDays*86400)
}

// appended is notes for agents with a dated line added at the end. Past the
// cap the oldest lines go, never the newest; a single line longer than the
// cap keeps its end.
func appended(had, said string) string {
	next := "[" + time.Now().UTC().Format("2006-01-02") + "] " + said
	if had != "" {
		next = had + "\n" + next
	}
	for common.Length(next) > notesMost {
		if i := strings.Index(next, "\n"); i >= 0 {
			next = next[i+1:]
			continue
		}
		r := []rune(next)
		next = string(r[len(r)-notesMost:])
	}
	return next
}

func (m *Devices) device(w http.ResponseWriter, r *http.Request) error {
	switch r.Method {
	case http.MethodPatch:
		return m.change(w, r)
	case http.MethodDelete:
		return m.delete(w, r)
	}
	return common.NotAllowed()
}

func (m *Devices) change(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, m.DB, r, common.Operator)
	if err != nil {
		return err
	}
	// An invite lets somebody onto the computer, not into its record: a
	// Device shared with the caller is not one they change.
	row, err := c.Reached(ctx, m.DB, r.PathValue("device"), false)
	if err != nil {
		return err
	}
	b, err := common.ParseBody(common.From(ctx).Body, "name", "person_notes", "agent_notes", "agent_notes_append", "policy_id", "group_id", "segment_id")
	if err != nil {
		return err
	}
	id, _ := row.String("id")

	var p common.Patch
	text := func(f string, max int, required bool) (any, error) {
		v, err := func() (string, error) {
			if required {
				return b.MustText(f, max)
			}
			return b.OptText(f, max)
		}()
		if err != nil || (v == "" && b[f] == nil) {
			return nil, err
		}
		return v, nil
	}
	if b.Has("name") {
		v, err := text("name", 120, true)
		if err != nil {
			return err
		}
		p.Put("name", v)
	}
	if b.Has("person_notes") {
		v, err := text("person_notes", notesMost, false)
		if err != nil {
			return err
		}
		p.Put("person_notes", v)
	}
	// Notes for agents are handed to every agent that connects, so words put
	// there steer the next agent the way an instruction does: a Power User's.
	// Notes for people nobody has to read, and stay anybody's.
	if b.Has("agent_notes") && b.Has("agent_notes_append") {
		return common.ExactlyOne("agent_notes", "agent_notes_append")
	}
	if b.Has("agent_notes") {
		if err := c.Need(common.Power); err != nil {
			return err
		}
		v, err := text("agent_notes", notesMost, false)
		if err != nil {
			return err
		}
		p.Put("agent_notes", v)
	}
	// What an agent learned is added, dated, rather than written over, so
	// nothing another agent wrote is lost.
	if b.Has("agent_notes_append") {
		if err := c.Need(common.Power); err != nil {
			return err
		}
		said, err := b.OptText("agent_notes_append", notesMost)
		if err != nil {
			return err
		}
		if said != "" {
			had, _ := row.String("agent_notes")
			p.Put("agent_notes", appended(had, said))
		}
	}
	// A Device's Policy is a Power User's to set, from one of their Allowed
	// Policies to another. Either is cleared by an empty one.
	if b.Has("policy_id") {
		if err := c.Need(common.Power); err != nil {
			return err
		}
	}
	for _, f := range []string{"policy_id", "group_id"} {
		v, sent, err := common.Ref(ctx, m.DB, b, f, common.Clearable)
		if err != nil {
			return err
		}
		if !sent {
			continue
		}
		if v != nil && f == "policy_id" {
			if err := c.MayAssign(ctx, m.DB, *v); err != nil {
				return err
			}
			had, _ := row.String("policy_id")
			if err := c.MayChange(ctx, m.DB, had, *v); err != nil {
				return err
			}
		}
		p.Put(f, v)
	}
	// A session moves by Install, which says where it goes. A personal Device
	// is in no Segment and never moves into one. Any other Device moves
	// between Segments the same way, and keeps its Policy when it does. Whose
	// a Device is, is said at Install alone: owner_id is not taken here.
	if session(row) && b.Has("segment_id") {
		return common.Requires("segment_id on a session", "POST /api/devices/:id/install")
	}
	if segment, _ := row.String("segment_id"); segment == "" && b.Has("segment_id") {
		return common.CannotChange("segment_id", "on a personal Device")
	}
	if b.Has("segment_id") {
		v, _, err := common.Ref(ctx, m.DB, b, "segment_id", common.Optional)
		if err != nil {
			return err
		}
		// segment_id is never empty: a Device has to belong to a Segment.
		if v == nil {
			return common.Required("segment_id")
		}
		// One they are not let into is not there to them, as an unknown one
		// is not: a different answer would say it exists.
		in, err := c.InSegment(ctx, m.DB, *v)
		if err != nil {
			return err
		}
		if !in {
			return common.NotFound("Segment")
		}
		p.Put("segment_id", *v)
	}
	if len(p.Cols) == 0 {
		return common.Empty(w)
	}
	// A name is unique among the Devices. A new Policy is offered to the
	// Device now, a new Segment reaches who is on it, and what carries its
	// connections hears of it.
	err = data.DeviceUpdate(ctx, m.DB, id, p)
	if err := common.Unique(err, "Device name"); err != nil {
		return err
	}
	m.Hub.Settle(ctx, id)
	return common.Empty(w)
}

// connectionsOf are the Device's connections, as row answers them.
func connectionsOf(row *common.Row) []map[string]any {
	v, _ := row.Get("connections")
	list, _ := v.([]any)
	var out []map[string]any
	for _, x := range list {
		if c, ok := x.(map[string]any); ok {
			out = append(out, c)
		}
	}
	return out
}

// connectionNamed is the Device's connection with id, or nil.
func connectionNamed(row *common.Row, id string) map[string]any {
	for _, c := range connectionsOf(row) {
		if c["id"] == id {
			return c
		}
	}
	return nil
}

// daemonOf is the Device's daemon connection, or nil for a Jump Device.
func daemonOf(row *common.Row) map[string]any {
	for _, c := range connectionsOf(row) {
		if c["protocol"] == "daemon" {
			return c
		}
	}
	return nil
}

// session is whether the Device is a temporary session: a daemon not
// installed.
func session(row *common.Row) bool {
	installed, _ := row.Get("installed")
	return daemonOf(row) != nil && installed == int64(0)
}

// personalFull is the refusal of one more Device of a member's own, with the
// numbers as they stand.
func personalFull(have, most int64) error {
	return common.LimitReached("personal_devices.limit", int64(have), int64(most))
}

// delete is Remove, or End on a temporary session: the Device is deleted, an
// Operator's and up, as changing one is. Connected, it is told it is gone at
// once, and removes itself; a Jump Device's Jump Server hears it is gone, and
// a Jump Server's Jump Devices go with it. Its activity stays.
func (m *Devices) delete(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, m.DB, r, common.Operator)
	if err != nil {
		return err
	}
	// An invite is onto the computer, not into its record.
	row, err := c.Reached(ctx, m.DB, r.PathValue("device"), false)
	if err != nil {
		return err
	}
	id, _ := row.String("id")
	carriers, err := data.DeviceJumpServersOf(ctx, m.DB, id)
	if err != nil {
		return err
	}
	if err := data.DeviceDelete(ctx, m.DB, id); err != nil {
		return err
	}
	m.Hub.Settle(ctx, append([]string{id}, carriers...)...)
	return common.Empty(w)
}

// install is Install, pressed on a session's Connect page: the computer's
// own service takes the session over, the same Device and key. With personal
// true it is the installer's own, in no Segment, counted toward their
// Personal Devices Max; else it goes into the Segment the body names, or else
// stays in the session's own, nobody's. Either way it is on the Policy the
// body names, or else the session's own, and under the name the body gives,
// or else its own. This is the one place whose a
// Device is gets said, and it is never changed after. Who may put it there,
// and on that Policy, is asked as moving one and setting its Policy are.
// Answered once the computer has: 204 once it is installed, or what it
// refused with.
func (m *Devices) install(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return devicesNoRoute
	}
	ctx := r.Context()
	// An Operator's and up: a Limited member changes no Device.
	c, err := common.Require(ctx, m.DB, r, common.Operator)
	if err != nil {
		return err
	}
	// Install moves the Device into a list, which an invite does not reach.
	row, err := c.Reached(ctx, m.DB, r.PathValue("device"), false)
	if err != nil {
		return err
	}
	if !session(row) {
		return common.InState("Device", "already installed")
	}
	if d := daemonOf(row); d == nil || !connectionOnline(d) {
		return common.ErrOffline
	}
	b, err := common.ParseBody(common.From(ctx).Body, "segment_id", "personal", "policy_id", "name")
	if err != nil {
		return err
	}
	named, _, err := common.Ref(ctx, m.DB, b, "segment_id", common.Optional)
	if err != nil {
		return err
	}
	var to common.Destination
	if b["personal"] == true {
		if !c.Settings.PersonalDevices {
			return common.PolicyForbids("personal_devices.enabled", "false")
		}
		mine, err := data.DevicePersonalCount(ctx, m.DB, c.UserID)
		if err != nil {
			return err
		}
		// 0 is no most.
		if most := c.Settings.PersonalLimit; most > 0 && mine >= most {
			return personalFull(mine, c.Settings.PersonalLimit)
		}
		to.OwnerID = c.UserID
	} else {
		to.SegmentID, _ = row.String("segment_id")
		if named != nil {
			to.SegmentID = *named
		}
		in, err := c.InSegment(ctx, m.DB, to.SegmentID)
		if err != nil {
			return err
		}
		if !in {
			if named != nil {
				return common.NotFound("Segment")
			}
			return common.Required("segment_id")
		}
	}
	// Another Policy is held to the rule a Device is: the session's own and
	// the one named both among the installer's Allowed Policies. Naming the
	// session's own changes nothing.
	to.PolicyID, _ = row.String("policy_id")
	if named, err := b.OptText("policy_id", 64); err != nil {
		return err
	} else if named != "" && named != to.PolicyID {
		policy, _, err := common.Ref(ctx, m.DB, b, "policy_id", common.Optional)
		if err != nil {
			return err
		}
		if err := c.MayChange(ctx, m.DB, to.PolicyID, *policy); err != nil {
			return err
		}
		to.PolicyID = *policy
	}
	if to.PolicyID == "" {
		return common.Required("policy_id")
	}
	// A name given here replaces the one the computer joined with, as a
	// rename would; none keeps it.
	if to.Name, err = b.OptText("name", 120); err != nil {
		return err
	}
	id, _ := row.String("id")
	// Linux has nobody to ask for root: a session not running as root is
	// refused, and the person runs the join script as root instead.
	os, _ := row.String("os")
	runAs, _ := row.String("run_as")
	if os == "linux" && runAs != "system" {
		return common.Requires("Install", "root")
	}
	if err := m.Hub.Install(ctx, id, to); err != nil {
		return err
	}
	return common.Empty(w)
}

var devicesNoRoute = common.NotFound("Endpoint")

// Connect is a Device's channel.
type Connect struct {
	DB  *sql.DB
	Cfg common.Config
	Hub *common.Hub
}

// Register adds the route.
func (c *Connect) Register(handle common.Handle) {
	handle("/api/devices/{device}/connect", c.channel)
}

// channel is a member's or a script's one channel to a Device: a WebSocket
// upgrade, not JSON. A person opens it with their Session cookie, a script
// with an API key; a guest opens theirs at /api/guests. What it is used for
// travels sealed on it, and the Device checks each use against the Policy, so
// none of it is decided or seen here.
func (c *Connect) channel(w http.ResponseWriter, r *http.Request) error {
	viewerKey, err := channelAsked(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	call := common.From(ctx)

	// Who. An API key comes in through Require, which refuses an agent's
	// token. A refused credential leaves no row. A Limited member comes in
	// too, to the Devices listed for them.
	caller, err := common.Require(ctx, c.DB, r, common.Limited)
	if err != nil {
		return err
	}
	client := "browser"
	if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		client = "api"
	}
	// What: the Device the path names.
	m, err := caller.Reached(ctx, c.DB, r.PathValue("device"), true)
	return c.open(w, r, m, err, client, viewerKey, func(open *common.Open) {
		open.UserID, open.Session, open.Email, open.Who = caller.UserID, caller.Session.ID, call.ActorEmail, call.ActorName
		if open.Who == "" {
			open.Who = "Somebody"
		}
	})
}

// channelAsked is the viewer key a channel is asked for with, once it is
// known to be a socket's upgrade. A person is always encrypted: a browser
// holds a key, so there is no keyless channel here. The row the opening
// writes is its own, so nothing else writes one for it.
func channelAsked(r *http.Request) (string, error) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return "", common.ErrUpgrade
	}
	if err := common.Known(r.URL, "viewerKey", "connection"); err != nil {
		return "", err
	}
	viewerKey := r.URL.Query().Get("viewerKey")
	if viewerKey == "" {
		return "", common.Required("viewerKey")
	}
	common.From(r.Context()).Unrecorded = true
	return viewerKey, nil
}

// carrier is where a channel to the Device's connection named opens: the
// Device itself for its daemon, or the Jump Server carrying a Web, SSH or
// RDP connection, with that connection's id, which the Jump Server holds it
// under. Naming none is the daemon, or the Device's first connection.
// online is whether a channel to it is tried (tried).
func carrier(m *common.Row, named string) (on, jumpDevice, picked string, online bool, err error) {
	var conn map[string]any
	for _, c := range connectionsOf(m) {
		id, _ := c["id"].(string)
		name, _ := c["name"].(string)
		if id == named || (named != "" && name == named && conn == nil) || (named == "" && conn == nil) {
			conn = c
		}
	}
	if conn == nil {
		return "", "", "", false, common.NotFound("Connection")
	}
	picked, _ = conn["id"].(string)
	online = tried(conn)
	if conn["protocol"] == "daemon" {
		on, _ = m.String("id")
		return on, "", picked, online, nil
	}
	on, _ = conn["jump_server_id"].(string)
	return on, picked, picked, online, nil
}

// tried is whether a channel to a connection is tried: a daemon's while it is
// online, and a Web, SSH or RDP connection's always, since the minute-old
// check of its port is no reason not to try it now. Its Jump Server's own
// link decides, and the Jump Server says what the port answered.
func tried(conn map[string]any) bool {
	return conn != nil && (conn["protocol"] != "daemon" || connectionOnline(conn))
}

// connectionOnline is whether a connection, as a Device's row answers it, is
// reachable now. Only a connection has a status: a Device is as each of its
// connections is.
func connectionOnline(conn map[string]any) bool {
	if conn == nil {
		return false
	}
	at := func(key string) sql.NullInt64 {
		f, ok := conn[key].(float64)
		return sql.NullInt64{Int64: int64(f), Valid: ok}
	}
	return common.Online(at("online_since"), at("offline_since"))
}

// open is the channel to Device m, read as err says, for a client who says
// who is on it, on the connection the request names (carrier). An offline
// connection is refused. The opening, or its refusal, is written either way.
func (c *Connect) open(w http.ResponseWriter, r *http.Request, m *common.Row, err error, client, viewerKey string, who func(*common.Open)) error {
	ctx := r.Context()
	var on, jumpDevice, picked string
	if err == nil {
		var online bool
		on, jumpDevice, picked, online, err = carrier(m, r.URL.Query().Get("connection"))
		if err == nil && !online {
			err = common.ErrOffline
		}
	}
	id := ""
	if m != nil {
		id, _ = m.String("id")
	}
	if err != nil {
		c.written(ctx, id, "", client, statusOf(err))
		return err
	}

	open := common.Open{
		Channel: common.UUID(), Audience: "person", ViewerKey: viewerKey, Client: client,
		ICE: c.iceServers(),
	}
	// Who is on it travels with it, and everybody on the Device sees who
	// else is.
	who(&open)
	// A Web, SSH or RDP connection has nothing of its own to open a channel
	// on: the Device carrying it opens one, and holds it to this Device's
	// Policy.
	open.JumpDevice = jumpDevice
	err = c.Hub.ViewerOn(on, w, r, open, func() { c.written(ctx, id, picked, client, http.StatusSwitchingProtocols) })
	if err != nil {
		c.written(ctx, id, "", client, statusOf(err))
	}
	return err
}

func statusOf(err error) int {
	if e, ok := common.As(err); ok {
		return e.Status
	}
	return http.StatusInternalServerError
}

// written is the opening's one write: its row, the same shape for every kind
// of client, and last_accessed_at on the connection a channel opened on. A client's socket
// has already been handed over by then, so a failure is dropped, never put in
// place of the answer.
func (c *Connect) written(ctx context.Context, deviceID, connection, client string, status int) {
	ctx = context.WithoutCancel(ctx)
	call := common.From(ctx)
	payload := `{"client":"` + client + `"}`
	row := common.TrailRow{DeviceID: deviceID, Method: "GET", Path: call.Path, Status: status, Payload: &payload}
	if status != http.StatusSwitchingProtocols || deviceID == "" {
		connection = ""
	}
	if data.ConnectOpened(ctx, c.DB, call, row, connection) == nil {
		_ = common.SweepTrail(ctx, c.DB)
	}
}

// HoldLife is how long instructions read stand: a hold on them lapses an
// hour after they were read, or the moment any instruction changes. Ten minutes unused is the Device's
// to measure: it closes an agent's channel after ten quiet minutes, and the
// next call finds it gone, so no call writes anything to keep the time.
const HoldLife = 3600

// Window is one MCP session: one chat window of an agent's, on its
// Connection. The hold is the window's, not the Connection's: two windows on
// one token each hold their own Device, on instructions each read itself,
// while access stays the Connection's for both.
type Window struct {
	ID, SessionID string
	HeldDevice    sql.NullString
	// HeldConnection is the connection of the held Device its channel is on.
	HeldConnection sql.NullString
	// HeldChannel is the window's channel to the Device it holds, kept open
	// on the Device while the hold lasts.
	HeldChannel sql.NullString
	// Instructions are the Device whose instructions the window was last
	// handed, their hash and when: what connect holds it to.
	InstructionsDevice sql.NullString
	InstructionsHash   sql.NullString
	InstructionsAt     sql.NullInt64
	LastUsedAt         int64
}

// unread is "" when the window read deviceID's instructions, as hash, under
// an hour ago, and otherwise why not.
func (w *Window) unread(deviceID, hash string) string {
	switch {
	case w.InstructionsDevice.String != deviceID || !w.InstructionsAt.Valid:
		return "its instructions were not read"
	case common.Now()-w.InstructionsAt.Int64 > HoldLife:
		return "its instructions were read over an hour ago"
	case w.InstructionsHash.String != hash:
		return "its instructions changed"
	}
	return ""
}

// RulesOf are the rules for the Device in m, and the print they are held to.
// Only the instructions are hashed: notes change constantly and are not what
// was agreed, so changing one does not throw an agent out of its connection,
// and changing an instruction does. A Group decides nothing, but the line
// somebody wrote on it is still one an agent has to agree to.
func (c *Connect) RulesOf(ctx context.Context, m *common.Row, settings *common.Settings) (map[string]any, string, error) {
	instruction := func(read func(context.Context, *sql.DB, string) (any, error), col string) (any, error) {
		id, _ := m.String(col)
		if id == "" {
			return nil, nil
		}
		return read(ctx, c.DB, id)
	}
	policy, err := instruction(data.ConnectPolicyInstruction, "policy_id")
	if err != nil {
		return nil, "", err
	}
	segment, err := instruction(data.ConnectSegmentInstruction, "segment_id")
	if err != nil {
		return nil, "", err
	}
	group, err := instruction(data.ConnectGroupInstruction, "group_id")
	if err != nil {
		return nil, "", err
	}
	settingsSay, err := data.ConnectSettingsInstruction(ctx, c.DB)
	if err != nil {
		return nil, "", err
	}
	deviceSays, err := instruction(data.ConnectDeviceInstruction, "id")
	if err != nil {
		return nil, "", err
	}
	name, _ := m.String("name")
	text := func(v any) string { s, _ := v.(string); return s }
	sum := sha256.Sum256([]byte(strings.Join([]string{text(settingsSay), text(policy), text(segment), text(group), text(deviceSays)}, "\n")))
	return map[string]any{
		"device": name, "organization_instruction": settingsSay, "policy_instruction": policy,
		"segment_instruction": segment, "group_instruction": group, "device_instruction": deviceSays,
	}, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// NotConnected is a call on a Device the agent is not connected to, refused
// with why and what to call.
func NotConnected(name, why string) error {
	return common.NotConnected(name, why)
}

// Holds is "" while the window's hold on the Device stands, and otherwise
// why it does not: an agent that cannot act is told the fix. A lapsed hold is
// cleared as it is read, so the next call says the same thing for the same
// reason instead of finding half a connection.
func (c *Connect) Holds(ctx context.Context, w *Window, deviceID, hash string) (string, error) {
	why := ""
	switch {
	case w.HeldDevice.String != deviceID && w.HeldDevice.Valid:
		why = "another Device is held"
	case w.HeldDevice.String != deviceID:
		why = "no connection is held"
	default:
		why = w.unread(deviceID, hash)
	}
	if why == "" {
		return "", nil
	}
	// The channel held for it goes with it.
	c.CloseHeld(w)
	return why, c.LetHoldGo(ctx, w)
}

// CloseHeld closes the window's channel on the Device it holds. Nothing is
// written.
func (c *Connect) CloseHeld(w *Window) {
	if w.HeldDevice.Valid && w.HeldChannel.Valid {
		c.Hub.AgentClose(w.HeldChannel.String, "")
	}
}

// LetHoldGo clears the window's hold, on its row and as read.
func (c *Connect) LetHoldGo(ctx context.Context, w *Window) error {
	err := data.ConnectHoldClear(ctx, c.DB, w.ID)
	w.HeldDevice, w.HeldChannel, w.HeldConnection = sql.NullString{}, sql.NullString{}, sql.NullString{}
	return err
}

// Agent is an agent coming in through the gate: its token proved it at the
// agent endpoint, it holds no socket and no key, and it comes in on the
// Device's instructions the window was handed by the instructions tool. The window's hold stands on an offline
// Device, without a channel: a record change needs the hold and not the
// Device, and a call that needs the Device is refused until the agent
// connects again. It answers the Device it holds.
func (c *Connect) Agent(ctx context.Context, caller *common.Caller, w *Window, device, connection string) (*common.Row, error) {
	call := common.From(ctx)
	// The row below is this request's, so nothing else writes one for it.
	call.Unrecorded = true
	if caller.Token == nil || caller.Token.ClientID == "" {
		return nil, common.ErrSignIn
	}
	h := hold{status: http.StatusInternalServerError}
	m, err := c.opened(ctx, caller, w, device, connection, &h)
	if err != nil {
		h.status = statusOf(err)
	}
	if werr := c.writtenAgent(ctx, caller, w, &h); werr != nil && err == nil {
		// What its next call is checked against, so failing to write it fails
		// the connect.
		err = werr
	}
	return m, err
}

// hold is how far an agent's opening got, for its one write.
type hold struct {
	deviceID, connection string
	// agreed is that a hold is to be written, with channel.
	agreed  bool
	channel string
	status  int
}

func (c *Connect) opened(ctx context.Context, caller *common.Caller, w *Window, device, connection string, h *hold) (*common.Row, error) {
	m, err := caller.DeviceNamed(ctx, c.DB, device)
	if err != nil {
		return nil, err
	}
	h.deviceID, _ = m.String("id")
	// A window holds one Device at a time: connecting to another lets the
	// first go, and its channel with it, so two devices cannot blur together
	// in one piece of work. It comes in only on this Device's instructions as
	// they stand now, read by this window, whatever another window on the
	// same Connection read; a refusal leaves any hold it has.
	_, hash, err := c.RulesOf(ctx, m, caller.Settings)
	if err != nil {
		return m, err
	}
	if why := w.unread(h.deviceID, hash); why != "" {
		name, _ := m.String("name")
		return m, NotConnected(name, why)
	}
	h.agreed = true
	c.CloseHeld(w)
	on, jumpDevice, picked, online, err := carrier(m, connection)
	if err != nil {
		return m, err
	}
	h.connection = picked
	if !online {
		h.status = http.StatusConflict
		return m, nil
	}
	call := common.From(ctx)
	who := call.ActorName
	if who == "" {
		who = "Somebody"
	}
	channel := common.UUID()
	open := common.Open{
		Channel: channel, Audience: "agent", Client: "agent", UserID: caller.UserID, Session: caller.Session.ID, Who: who, Email: call.ActorEmail,
	}
	// A Web, SSH or RDP connection's channel is opened by the Device
	// carrying it, as a person's is, and held to the Device's own Policy
	// there.
	open.JumpDevice = jumpDevice
	// The app server is the agent's end of the channel: a refusal at the Device
	// is this call's refusal.
	if err := c.Hub.OpenAgent(ctx, on, open); err != nil {
		return m, err
	}
	h.channel, h.status = channel, http.StatusSwitchingProtocols
	return m, nil
}

// writtenAgent is the opening's one write: its row, last_accessed_at on the
// connection a channel opened on, and the hold, together. An agent naming no Device it
// reaches leaves no row, since all it sent was its own words.
func (c *Connect) writtenAgent(ctx context.Context, caller *common.Caller, w *Window, h *hold) error {
	if h.deviceID == "" {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	payload := `{"client":"agent"}`
	path := "/api/devices/" + h.deviceID + "/connect"
	row := common.TrailRow{DeviceID: h.deviceID, Method: "GET", Path: path, Status: h.status, Payload: &payload}
	var agreed *data.ConnectHold
	if h.agreed {
		var channel any
		if h.channel != "" {
			channel = h.channel
		}
		agreed = &data.ConnectHold{WindowID: w.ID, SessionID: caller.Session.ID, DeviceID: h.deviceID, Connection: h.connection, Channel: channel}
	}
	connection := ""
	if h.status == http.StatusSwitchingProtocols {
		connection = h.connection
	}
	now, err := data.ConnectAgentOpened(ctx, c.DB, common.From(ctx), row, connection, agreed)
	if err != nil {
		return err
	}
	if h.agreed {
		w.HeldDevice = sql.NullString{String: h.deviceID, Valid: true}
		w.HeldConnection = sql.NullString{String: h.connection, Valid: h.connection != ""}
		w.HeldChannel = sql.NullString{String: h.channel, Valid: h.channel != ""}
		w.LastUsedAt = now
	}
	return nil
}

// iceServers are the servers each end of a client's channel tries its direct
// path with: STUN alone, or an empty list, since a browser refuses a server
// with no URLs. When direct fails, the channel goes through the app server.
func (c *Connect) iceServers() []any {
	if len(c.Cfg.STUNURLs) == 0 {
		return []any{}
	}
	return []any{map[string]any{"urls": c.Cfg.STUNURLs}}
}

// Invites is a Device's invites, as its members make them. A guest's own
// routes are Guests'.
type Invites struct {
	DB  *sql.DB
	Hub *common.Hub
}

// Register adds the routes.
func (i *Invites) Register(handle common.Handle) {
	handle("/api/devices/{device}/invites", func(w http.ResponseWriter, r *http.Request) error {
		switch r.Method {
		case http.MethodGet:
			return i.listed(w, r)
		case http.MethodPost:
			return i.invite(w, r)
		}
		return common.NotAllowed()
	})
	handle("/api/devices/{device}/invites/{invite}", func(w http.ResponseWriter, r *http.Request) error {
		if r.Method != http.MethodDelete {
			return common.NotAllowed()
		}
		return i.remove(w, r)
	})
}

// host is who may invite onto this Device: a member who reaches it for good,
// any role, signed in as a person, so from the Connect page. An API key and
// an agent never invite, and a member who reaches it only through an invite
// does not invite in turn. Whether they are connected now is the hub's to
// say.
func (i *Invites) host(ctx context.Context, r *http.Request) (*common.Caller, string, error) {
	return inviteHost(ctx, i.DB, r, r.PathValue("device"))
}

// inviteHost is host, for the Device named deviceID.
func inviteHost(ctx context.Context, db *sql.DB, r *http.Request, deviceID string) (*common.Caller, string, error) {
	c, err := common.Require(ctx, db, r, common.Limited)
	if err != nil {
		return nil, "", err
	}
	m, err := c.Reached(ctx, db, deviceID, true)
	if err != nil {
		return nil, "", err
	}
	if c.Token != nil || c.Session.Kind != "person" {
		return nil, "", common.Requires("Invites", "a browser Session")
	}
	id, _ := m.String("id")
	forGood, err := c.ReachesForGood(ctx, db, id)
	if err != nil {
		return nil, "", err
	}
	if !forGood {
		return nil, "", common.ErrNotYours
	}
	return c, id, nil
}

// listed is a Device's invites, read as every list is: ?ended_at= is the
// open ones. Anybody who reaches the Device reads them.
func (i *Invites) listed(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, i.DB, r, common.Limited)
	if err != nil {
		return err
	}
	m, err := c.Reached(ctx, i.DB, r.PathValue("device"), true)
	if err != nil {
		return err
	}
	id, _ := m.String("id")
	return common.ListAnswer(ctx, w, r, i.DB, data.DeviceInviteList(id, common.ViewerOf(c)))
}

// invite is { user_id } for a member, { name } for a guest link, which only
// a Power User and above may. The member must not reach the Device already.
// The host is the Connection asking, connected to the Device now. A guest
// invite is answered with its link, once: only the hash of its secret is
// kept. Nothing is emailed.
func (i *Invites) invite(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, deviceID, err := i.host(ctx, r)
	if err != nil {
		return err
	}
	b, err := common.ParseBody(common.From(ctx).Body, "user_id", "name")
	if err != nil {
		return err
	}
	if b.Has("user_id") == b.Has("name") {
		return common.ExactlyOne("user_id", "name")
	}
	if b.Has("name") && c.Role.Rank() < common.Power.Rank() {
		return common.ErrNotYours
	}
	// Asked before who is invited is looked at, so somebody not connected
	// learns nothing about who can reach the Device.
	if !i.Hub.InvitesHost(deviceID, c.Session.ID) {
		return common.Requires("Invites", "an open channel")
	}
	var userID, name, tokenHash any
	token := ""
	if b.Has("name") {
		n, err := b.MustText("name", 80)
		if err != nil {
			return err
		}
		name, token = n, common.Secret(32)
		tokenHash = common.SessionHash(token)
	} else {
		id, _ := b["user_id"].(string)
		ok, err := data.DeviceInvitable(ctx, i.DB, deviceID, id)
		if err != nil {
			return err
		}
		if !ok {
			member, err := data.DeviceInviteMember(ctx, i.DB, id)
			if err != nil {
				return err
			}
			if member {
				return common.AlreadyExists("Membership")
			}
			return common.NotFound("Member")
		}
		userID = id
	}
	id := common.NewID("inv")
	if err := data.DeviceInviteCreate(ctx, i.DB, data.DeviceInviteNew{
		ID: id, DeviceID: deviceID, HostSessionID: c.Session.ID, InvitedByID: c.UserID,
		UserID: userID, Name: name, TokenHash: tokenHash, CreatedAt: common.Now(),
	}); err != nil {
		return err
	}
	made, err := data.DeviceInviteRow(ctx, i.DB, id)
	if err != nil {
		return err
	}
	if token != "" {
		made.Set("link", common.Reached(r)+"/guests/"+url.PathEscape(deviceID)+"/"+url.PathEscape(id)+"/"+token)
	}
	return common.JSON(w, http.StatusCreated, made)
}

// remove is Remove: it ends one invite, as the host leaving does. Its
// host's, the invited member's own (Decline), or an admin's and up. A guest's Connections are revoked with it,
// and the invitees' channels close now, "Removed.". Removing one already
// ended changes nothing.
func (i *Invites) remove(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, i.DB, r, common.Limited)
	if err != nil {
		return err
	}
	m, err := c.Reached(ctx, i.DB, r.PathValue("device"), true)
	if err != nil {
		return err
	}
	deviceID, _ := m.String("id")
	inviteID := r.PathValue("invite")
	held, err := data.DeviceInviteOf(ctx, i.DB, inviteID, deviceID)
	if err != nil {
		return err
	}
	if held == nil {
		return common.NotFound("Invite")
	}
	// Its host and its member remove one; any member but a Limited one a
	// guest's; an Admin any.
	guest := !held.UserID.Valid && c.Role.Rank() >= common.Operator.Rank()
	if held.InvitedBy != c.UserID && held.UserID.String != c.UserID && !guest && c.Role.Rank() < common.Admin.Rank() {
		return common.ErrNotYours
	}
	if held.Ended.Valid {
		return common.Empty(w)
	}
	if err := data.DeviceInviteEnd(ctx, i.DB, inviteID); err != nil {
		return err
	}
	// Not waited on past the hub: one not checked here is checked again by
	// settling the Device.
	if err := i.Hub.InvitesEnded(ctx, deviceID, []string{inviteID}, "Removed."); err != nil {
		i.Hub.Settle(ctx, deviceID)
	}
	return common.Empty(w)
}
