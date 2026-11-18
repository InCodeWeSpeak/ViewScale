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
			return m.addRouted(w, r)
		}
		return m.list(w, r)
	})
	handle("/api/devices/{device}", m.device)
	handle("/api/devices/{device}/install", m.install)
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
	if common.GuestOnly(r) {
		return m.guestList(w, r)
	}
	c, err := common.Require(ctx, m.DB, r, common.Limited)
	if err != nil {
		return err
	}
	if err := sweep(ctx, m.DB, c.Settings, 1000); err != nil {
		return err
	}
	// The code a Device joined with is answered to an admin and up: a
	// permanent one seats Device after Device, and a Device since moved out
	// of its Segment would hand a member of the new one a way into the old.
	// Anybody may still narrow by it.
	admin := c.Role.Rank() >= common.Admin.Rank()
	return common.ListAnswer(ctx, w, r, m.DB, data.DeviceList(c, admin))
}

// guestList is the Devices list as a guest reads it: the one Device their
// invite is to, as their page draws it, ?id= naming it or nothing. With
// ?resolve=true the person levels of its Policy are beside it, as policy.
func (m *Devices) guestList(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if err := common.Known(r.URL, "id", "resolve", "limit", "page"); err != nil {
		return err
	}
	resolve, err := common.Resolving(r)
	if err != nil {
		return err
	}
	guest, err := common.RequireGuest(ctx, m.DB, r)
	if err != nil {
		return err
	}
	rows := []*common.Row{}
	if id := r.URL.Query().Get("id"); id == "" || id == guest.DeviceID {
		d, policy, err := guestDevice(ctx, m.DB, guest.DeviceID)
		if err != nil {
			return err
		}
		if d != nil {
			if resolve {
				d.Set("policy", policy)
			}
			rows = append(rows, d)
		}
	}
	return common.JSON(w, http.StatusOK, map[string]any{"devices": rows, "total": len(rows), "page": 0, "size": len(rows)})
}

// sweep archives the installed Devices offline longer than the settings allow,
// and takes away the archived Devices kept longer than they allow, or not
// among the keep most recently archived.
// An archived Device is kept as long as the activity trail is, retention_days.
// A setting of 0 is never: nothing archived for being offline, nothing deleted
// for its age.
func sweep(ctx context.Context, db *sql.DB, s *common.Settings, keep int) error {
	now := common.Now()
	if s.ArchiveInactiveDays > 0 {
		if err := data.DeviceArchiveInactive(ctx, db, now-s.ArchiveInactiveDays*86400, now); err != nil {
			return err
		}
	}
	cutoff := int64(0)
	if s.RetentionDays > 0 {
		cutoff = now - s.RetentionDays*86400
	}
	return data.DeviceSweep(ctx, db, cutoff, keep)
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
	row, err := c.Reached(ctx, m.DB, r.PathValue("device"), false, false)
	if err != nil {
		return err
	}
	b, err := common.ParseBody(common.From(ctx).Body)
	if err != nil {
		return err
	}
	id, _ := row.String("id")
	archived, _ := row.Get("archived_at")
	// The one field that may be set on a Device already archived: asking
	// twice changes nothing. The Device is told it is gone at once, and
	// removes itself.
	if b["archived"] == true {
		if archived == nil {
			if err := data.DeviceArchive(ctx, m.DB, id, common.Now()); err != nil {
				return err
			}
			// Nobody is let onto an archived Device: its invites end with it.
			if err := common.EndDeviceInvites(ctx, m.DB, id); err != nil {
				return err
			}
			m.Hub.Settle(ctx, id)
		}
		return common.Empty(w)
	}
	if archived != nil {
		return common.InState("Device", "archived")
	}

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
	// A Device's Policy is a Power User's to set, and only to one they are
	// given. Either is cleared by an empty one.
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
		}
		p.Put(f, v)
	}
	// A session moves by Install, which says where it goes. A personal Device
	// is in no Segment and never moves into one. Any other Device moves
	// between Segments the same way, and keeps its Policy when it does. Whose
	// a Device is, is said at Install alone: owner_id is not taken here.
	installed, _ := row.Get("installed")
	if routed, _ := row.String("protocol"); installed == int64(0) && routed == "" && b.Has("segment_id") {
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
	if b.Has("route_id") || b.Has("address") || b.Has("port") || b.Has("protocol") {
		if err := m.changeRouted(ctx, c, row, b, &p); err != nil {
			return err
		}
	}
	if len(p.Cols) == 0 {
		return common.Empty(w)
	}
	// A name is unique among the live Devices. A new Policy is offered to
	// the Device now, a new Segment reaches who is on it, and what carries
	// an Appliance, before the change and after, hears of it.
	err = data.DeviceUpdate(ctx, m.DB, id, p)
	if err := common.Unique(err, "Device name"); err != nil {
		return err
	}
	route, _ := row.String("route_id")
	m.Hub.Settle(ctx, id, route)
	return common.Empty(w)
}

// personalFull is the refusal of one more Device of a member's own, with the
// numbers as they stand.
func personalFull(have, most int64) error {
	return common.LimitReached("personal_devices.limit", int64(have), int64(most))
}

// delete is deleting a Device for good, an admin's. Connected, it is told
// it is gone at once, as an archived one is; an Appliance's Routing Device
// hears it is gone.
func (m *Devices) delete(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, m.DB, r, common.Admin)
	if err != nil {
		return err
	}
	row, err := c.Reached(ctx, m.DB, r.PathValue("device"), false, true)
	if err != nil {
		return err
	}
	b, err := common.ParseBody(common.From(ctx).Body)
	if err != nil {
		return err
	}
	name, _ := row.String("name")
	if confirm, _ := b["confirm"].(string); confirm != name {
		return common.DoesNotMatch("confirm", "the Device name")
	}
	id, _ := row.String("id")
	if err := data.DeviceDelete(ctx, m.DB, id); err != nil {
		return err
	}
	route, _ := row.String("route_id")
	m.Hub.Settle(ctx, id, route)
	return common.Empty(w)
}

// install is Install, pressed on a session's Connect page: the computer's
// own service takes the session over, the same Device and key. With personal
// true it is the installer's own, in no Segment, counted toward their
// Personal Devices Max; else it goes into the Segment the body names, or else
// stays in the session's own, nobody's. Either way it is on the Policy the
// body names, or else the session's own. This is the one place whose a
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
	row, err := c.Reached(ctx, m.DB, r.PathValue("device"), true, false)
	if err != nil {
		return err
	}
	if v, _ := row.Get("installed"); v == int64(1) {
		return common.InState("Device", "already installed")
	}
	if !Online(row) {
		return common.ErrOffline
	}
	b, err := common.ParseBody(common.From(ctx).Body)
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
	// Another Policy is held to the rule a code is: any member installing may
	// name a Policy they were given. Naming the session's own changes nothing.
	to.PolicyID, _ = row.String("policy_id")
	if named, err := b.OptText("policy_id", 64); err != nil {
		return err
	} else if named != "" && named != to.PolicyID {
		policy, _, err := common.Ref(ctx, m.DB, b, "policy_id", common.Optional)
		if err != nil {
			return err
		}
		if err := c.MayName(ctx, m.DB, *policy); err != nil {
			return err
		}
		to.PolicyID = *policy
	}
	if to.PolicyID == "" {
		return common.Required("policy_id")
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

// Online is whether the Device in row is reachable now.
func Online(row *common.Row) bool {
	at := func(col string) sql.NullInt64 {
		v, _ := row.Get(col)
		n, ok := v.(int64)
		return sql.NullInt64{Int64: n, Valid: ok}
	}
	return common.Online(at("online_since"), at("offline_since"))
}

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

// channel is a client's one channel to a Device: a WebSocket upgrade, not
// JSON. A person opens it with their Session cookie, a script with an API
// key, a guest with their link's Connection. What it is used for travels
// sealed on it, and the Device checks each use against the Policy, so none
// of it is decided or seen here.
func (c *Connect) channel(w http.ResponseWriter, r *http.Request) error {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return common.ErrUpgrade
	}
	if err := common.Known(r.URL, "viewerKey", "guest"); err != nil {
		return err
	}
	// A person is always encrypted: a browser holds a key, so there is no
	// keyless channel here.
	q := r.URL.Query()
	viewerKey := q.Get("viewerKey")
	if viewerKey == "" {
		return common.Required("viewerKey")
	}
	// A guest's page says it is one, so a browser holding both a member's
	// sign-in and a guest link opens the one it was asked to.
	guest := q.Has("guest")
	if guest && q.Get("guest") != "true" {
		return common.MustBe("guest", "true or omitted")
	}
	ctx := r.Context()
	call := common.From(ctx)
	// The row below is this request's, so nothing else writes one for it.
	call.Unrecorded = true
	deviceID := r.PathValue("device")

	// Who. An API key comes in through Require, which refuses an agent's
	// token. A refused credential leaves no row.
	var caller *common.Caller
	var g *common.Guest
	var err error
	client := "browser"
	if guest {
		// Nothing a member's sign-in in the same browser says counts here. An
		// ended invite is refused before anything is opened.
		if g, err = common.RequireGuest(ctx, c.DB, r); err != nil {
			return err
		}
	} else {
		// A Limited member comes in too, to the Devices listed for them.
		if caller, err = common.Require(ctx, c.DB, r, common.Limited); err != nil {
			return err
		}
		if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			client = "api"
		}
	}

	// What. A client names a Device by the id in the path; a guest only
	// their invite's.
	var m *common.Row
	if g != nil {
		m, err = c.invitedTo(ctx, g, deviceID)
	} else {
		m, err = caller.Reached(ctx, c.DB, deviceID, false, true)
	}
	if err == nil {
		if archived, _ := m.Get("archived_at"); archived != nil {
			err = common.InState("Device", "archived")
		} else if !Online(m) {
			err = common.ErrOffline
		}
	}
	id := ""
	if m != nil {
		id, _ = m.String("id")
	}
	if err != nil {
		c.written(ctx, id, client, statusOf(err))
		return err
	}

	channel := common.UUID()
	open := common.Open{
		Channel: channel, Audience: "person", ViewerKey: viewerKey, Client: client,
		ICE: c.iceServers(),
	}
	// Who is on it travels with it, and everybody on the Device sees who
	// else is. A guest is the name they were invited under, said to be a
	// guest, with no address, and their invite stands in for an account.
	if g != nil {
		open.UserID, open.Session, open.Who = g.InviteID, g.SessionID, g.Name+" (guest)"
	} else {
		open.UserID, open.Session, open.Email, open.Who = caller.UserID, caller.Session.ID, call.ActorEmail, call.ActorName
		if open.Who == "" {
			open.Who = "Somebody"
		}
	}
	// An Appliance has nothing of its own to open a channel on: the Device
	// carrying it opens one, and holds it to this Device's Policy.
	on := id
	if route, _ := m.String("route_id"); route != "" {
		on, open.Routed = route, id
	}
	err = c.Hub.ViewerOn(on, w, r, open, func() { c.written(ctx, id, client, http.StatusSwitchingProtocols) })
	if err != nil {
		c.written(ctx, id, client, statusOf(err))
	}
	return err
}

// invitedTo is the one Device a guest's invite is for, read without reach: a
// guest has no membership to reach anything with. Any other is not there to
// them.
func (c *Connect) invitedTo(ctx context.Context, g *common.Guest, deviceID string) (*common.Row, error) {
	var m *common.Row
	var err error
	if deviceID == g.DeviceID {
		m, err = data.ConnectGuestDevice(ctx, c.DB, deviceID)
	}
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, common.NotFound("Device")
	}
	common.From(ctx).DeviceID = deviceID
	return m, nil
}

func statusOf(err error) int {
	if e, ok := common.As(err); ok {
		return e.Status
	}
	return http.StatusInternalServerError
}

// written is the opening's one write: its row, the same shape for every kind
// of client, and last_accessed_at when a channel opened. A client's socket
// has already been handed over by then, so a failure is dropped, never put in
// place of the answer.
func (c *Connect) written(ctx context.Context, deviceID, client string, status int) {
	ctx = context.WithoutCancel(ctx)
	call := common.From(ctx)
	payload := `{"client":"` + client + `"}`
	row := common.TrailRow{DeviceID: deviceID, Method: "GET", Path: call.Path, Status: status, Payload: &payload}
	if data.ConnectOpened(ctx, c.DB, call, row, status == http.StatusSwitchingProtocols && deviceID != "") == nil {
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
		c.Hub.AgentClose(w.HeldDevice.String, w.HeldChannel.String, "")
	}
}

// LetHoldGo clears the window's hold, on its row and as read.
func (c *Connect) LetHoldGo(ctx context.Context, w *Window) error {
	err := data.ConnectHoldClear(ctx, c.DB, w.ID)
	w.HeldDevice, w.HeldChannel = sql.NullString{}, sql.NullString{}
	return err
}

// Agent is an agent coming in through the gate: its token proved it at the
// agent endpoint, it holds no socket and no key, and it comes in on the
// Device's instructions the window was handed by the instructions tool. The window's hold stands on an offline
// Device, without a channel: a record change needs the hold and not the
// Device, and a call that needs the Device is refused until the agent
// connects again. It answers the Device it holds.
func (c *Connect) Agent(ctx context.Context, caller *common.Caller, w *Window, device string) (*common.Row, error) {
	call := common.From(ctx)
	// The row below is this request's, so nothing else writes one for it.
	call.Unrecorded = true
	if caller.Token == nil || caller.Token.ClientID == "" {
		return nil, common.ErrSignIn
	}
	if routed, err := data.DeviceIsRouted(ctx, c.DB, device); err != nil {
		return nil, err
	} else if routed {
		return nil, common.Requires("This channel", "a person")
	}
	h := hold{status: http.StatusInternalServerError}
	m, err := c.opened(ctx, caller, w, device, &h)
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
	deviceID string
	// agreed is that a hold is to be written, with channel.
	agreed  bool
	channel string
	status  int
}

func (c *Connect) opened(ctx context.Context, caller *common.Caller, w *Window, device string, h *hold) (*common.Row, error) {
	m, err := caller.DeviceNamed(ctx, c.DB, device, false)
	if err != nil {
		return nil, err
	}
	h.deviceID, _ = m.String("id")
	if archived, _ := m.Get("archived_at"); archived != nil {
		return m, common.InState("Device", "archived")
	}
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
	if !Online(m) {
		h.status = http.StatusConflict
		return m, nil
	}
	call := common.From(ctx)
	who := call.ActorName
	if who == "" {
		who = "Somebody"
	}
	channel := common.UUID()
	// The app server is the agent's end of the channel: a refusal at the Device
	// is this call's refusal.
	if err := c.Hub.OpenAgent(ctx, h.deviceID, common.Open{
		Channel: channel, Audience: "agent", Client: "agent", UserID: caller.UserID, Session: caller.Session.ID, Who: who, Email: call.ActorEmail,
	}); err != nil {
		return m, err
	}
	h.channel, h.status = channel, http.StatusSwitchingProtocols
	return m, nil
}

// writtenAgent is the opening's one write: its row, last_accessed_at when a
// channel opened, and the hold, together. An agent naming no Device it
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
		agreed = &data.ConnectHold{WindowID: w.ID, SessionID: caller.Session.ID, DeviceID: h.deviceID, Channel: channel}
	}
	now, err := data.ConnectAgentOpened(ctx, c.DB, common.From(ctx), row, h.status == http.StatusSwitchingProtocols, agreed)
	if err != nil {
		return err
	}
	if h.agreed {
		w.HeldDevice = sql.NullString{String: h.deviceID, Valid: true}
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

// Invites is a Device's invites.
type Invites struct {
	DB     *sql.DB
	Hub    *common.Hub
	Limits *common.Limits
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
	handle("/api/devices/{device}/invites/{invite}/join", func(w http.ResponseWriter, r *http.Request) error {
		if r.Method != http.MethodPost {
			return common.NotAllowed()
		}
		return i.join(w, r)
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
	m, err := c.Reached(ctx, db, deviceID, true, true)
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
// open ones. Anybody who reaches the Device reads them; a guest reads their
// own invite alone.
func (i *Invites) listed(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if common.GuestOnly(r) {
		guest, err := common.RequireGuest(ctx, i.DB, r)
		if err != nil {
			return err
		}
		if guest.DeviceID != r.PathValue("device") {
			return common.NotFound("Device")
		}
		return common.ListAnswer(ctx, w, r, i.DB, data.DeviceGuestInviteList(guest.DeviceID, guest.InviteID))
	}
	c, err := common.Require(ctx, i.DB, r, common.Limited)
	if err != nil {
		return err
	}
	m, err := c.Reached(ctx, i.DB, r.PathValue("device"), false, true)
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
	b, err := common.ParseBody(common.From(ctx).Body)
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
		made.Set("link", common.Reached(r)+"/guest/"+url.PathEscape(deviceID)+"/"+url.PathEscape(id)+"/"+token)
	}
	return common.JSON(w, http.StatusCreated, made)
}

// remove is Remove: it ends one invite, as the host leaving does. Its
// host's, or an admin's and up. A guest's Connections are revoked with it,
// and the invitees' channels close now, "Removed.". Removing one already
// ended changes nothing.
func (i *Invites) remove(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, i.DB, r, common.Limited)
	if err != nil {
		return err
	}
	m, err := c.Reached(ctx, i.DB, r.PathValue("device"), false, true)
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
	if held.InvitedBy != c.UserID && c.Role.Rank() < common.Admin.Rank() {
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

// join is a guest link's secret, exchanged for a guest Connection, once: the
// link is /guest/<device>/<invite>/<token>, and its page hands the token here.
// The first browser to open it claims it; opened again there while the
// invite is open, its Connection is the one it already has, and opened
// anywhere else it is 410. The Connection ends with the invite, and reaches
// the Connect channel of that one Device and nothing else. The answer is what
// the guest's Connect page draws. The token is withheld from the trail by
// name. A guest is a person to the Device.
func (i *Invites) join(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c := common.From(ctx)
	// Another site cannot hand this browser a Connection of its choosing, as
	// it cannot sign it in.
	if o := r.Header.Get("Origin"); o != "" && o != common.Reached(r) {
		return common.ErrCrossOrigin
	}
	// The join check's limiter, counted apart: guessing at join codes does
	// not use up an address's guest links, nor the other way round.
	if err := i.Limits.JoinIP.Take("guest:" + c.IP); err != nil {
		return err
	}
	b, err := common.ParseBody(c.Body)
	if err != nil {
		return err
	}
	token, _ := b["token"].(string)
	if len(token) > 100 {
		token = ""
	}
	noLink := common.NotFound("Invite")
	if token == "" {
		return noLink
	}
	inv, err := data.GuestInviteOf(ctx, i.DB, common.SessionHash(token))
	if err != nil {
		return err
	}
	if inv == nil || inv.ID != r.PathValue("invite") || inv.DeviceID != r.PathValue("device") {
		return noLink
	}
	// The row is the Device's, under the guest's name.
	c.Trailed, c.DeviceID, c.ActorType, c.ActorName = true, inv.DeviceID, "guest", inv.Name
	if inv.Ended.Valid {
		return common.ExpiredOrUsed(http.StatusGone, "Invite")
	}

	// The browser that claimed it, back: the Connection it has is its own.
	if had, err := r.Cookie(common.GuestCookieName); err == nil && had.Value != "" {
		if v, err := url.PathUnescape(had.Value); err == nil {
			id, err := data.GuestSessionID(ctx, i.DB, common.SessionHash(v), inv.ID, common.Now())
			if err != nil {
				return err
			}
			if id != "" {
				c.SessionID = id
				return i.drawn(w, r, inv)
			}
		}
	}
	// Claimed in the same statement that checks it, so two openings at once
	// cannot both have it.
	claimed, err := data.GuestInviteClaim(ctx, i.DB, inv.ID, common.Now())
	if err != nil {
		return err
	}
	if !claimed {
		return common.ExpiredOrUsed(http.StatusGone, "Invite")
	}

	id, held := common.NewID("ses"), common.Secret(32)
	now := common.Now()
	var agent any
	if ua := r.UserAgent(); ua != "" {
		agent = ua
	}
	if err := data.GuestSessionCreate(ctx, i.DB, data.GuestSessionNew{
		ID: id, TokenHash: common.SessionHash(held), IP: c.IP, UserAgent: agent,
		CreatedAt: now, ExpiresAt: now + common.Days*86400, InviteID: inv.ID,
	}); err != nil {
		return err
	}
	c.SessionID = id
	w.Header().Add("Set-Cookie", common.GuestCookie(held))
	return i.drawn(w, r, inv)
}

// drawn is what a guest's Connect page draws itself with: the guest's name and
// invite, the Device as the guest reads it, and the person levels of its
// Policy, which are a guest's.
func (i *Invites) drawn(w http.ResponseWriter, r *http.Request, inv *data.GuestInvite) error {
	ctx := r.Context()
	m, policy, err := guestDevice(ctx, i.DB, inv.DeviceID)
	if err != nil {
		return err
	}
	if m == nil {
		return common.ExpiredOrUsed(http.StatusGone, "Invite")
	}
	m.Set("policy", policy)
	return common.JSON(w, http.StatusOK, map[string]any{
		"guest":  map[string]string{"invite_id": inv.ID, "name": inv.Name},
		"device": m,
	})
}

// guestDevice is the Device as a guest reads it, what it is called, what it
// runs and whether it is there, and nothing written on its record, with the
// person levels of its Policy; nil when it is gone.
func guestDevice(ctx context.Context, db *sql.DB, deviceID string) (*common.Row, *common.Row, error) {
	m, err := data.GuestDevice(ctx, db, deviceID)
	if err != nil || m == nil {
		return nil, nil, err
	}
	policyID, _ := m.String("policy_id")
	// The Policy is read for its levels; the Device is answered without it.
	n := len(m.Cols) - 1
	m = &common.Row{Cols: m.Cols[:n], Vals: m.Vals[:n]}
	var policy *common.Row
	if policyID != "" {
		if policy, err = data.GuestPolicy(ctx, db, policyID); err != nil {
			return nil, nil, err
		}
	}
	return m, policy, nil
}
