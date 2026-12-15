// Package access is who is calling and what they may do: the Session or the
// API key a request came with, the role it holds, and the time frame a member
// is held to.

package common

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Role is a member's role, Limited lowest.
type Role string

const (
	Limited  Role = "limited"
	Operator Role = "operator"
	Power    Role = "power"
	Admin    Role = "admin"
	Owner    Role = "owner"
)

// Rank orders the roles: Limited is Operator with every write in the web app
// taken away, and reaches only the Devices listed for it.
func (r Role) Rank() int { return slices.Index([]Role{Limited, Operator, Power, Admin, Owner}, r) }

// Settings are the settings a request reads, as LoadSettings reads them: all
// but the instructions, the secrets still sealed.
type Settings struct {
	// Whether a member may install a Device of their own, and how many.
	PersonalDevices bool
	PersonalLimit   int64
	RetentionDays   int64
	SignIn          string
	TwoFactor       string
	SSOIssuer       sql.NullString
	SSOClientID     sql.NullString
	// How long an installed Device may be offline before it is deleted;
	// never when 0.
	DeleteInactiveDays int64
	// sign_in and two_factor as kept, the sealed secret in the first.
	SignInSetting    SignInSetting
	TwoFactorSetting TwoFactorSetting
	// mail as kept, its password sealed.
	Mail MailSetting
}

// Takes is whether the settings take a way in.
func (s *Settings) Takes(via string) bool { return Takes(s.SignIn, via) }

// Takes is whether signIn, the ways in, names via.
func Takes(signIn, via string) bool { return slices.Contains(strings.Fields(signIn), via) }

// The settings' two_factor: what a password sign-in has to get past.
const (
	TwoFactorOff   = "off"
	TwoFactorTOTP  = "totp"
	TwoFactorEmail = "email"
)

// TwoFactors are the values two_factor's method can have.
var TwoFactors = []string{TwoFactorOff, TwoFactorTOTP, TwoFactorEmail}

// UserNameSQL is a person's name as one line, first then last, for where a
// name is shown beside or in place of the address; blank where they gave none.
const UserNameSQL = "TRIM(users.first_name||' '||users.last_name)"

// Scopes are everything a key or an agent's token can be lent.
var Scopes = []string{"devices:read", "devices:run", "settings:manage"}

// Token is what an API key or an agent's token grants.
type Token struct {
	SessionID string
	Scopes    []string
	ClientID  string
	ExpiresAt int64
}

// Caller is a Session, the settings as they stand, and the role it holds.
type Caller struct {
	Session  *Session
	Settings *Settings
	Role     Role
	UserID   string
	// Token is set when the call came with a bearer token.
	Token *Token
}

// Need is ErrNotYours when c's role is below min.
func (c *Caller) Need(min Role) error {
	if c.Role.Rank() < min.Rank() {
		return ErrNotYours
	}
	return nil
}

// Frame is a member's access time frame, in unix seconds; an end that is
// null is open. Only a Power User, an Operator or a Limited member has one.
type Frame struct {
	From, Until sql.NullInt64
}

// UTCWords is a time as a refusal says it: plainly, in UTC, to the minute.
func UTCWords(t int64) string { return time.Unix(t, 0).UTC().Format("2006-01-02 15:04") + " UTC" }

// Outside is "" when at is inside the frame, and otherwise the refusal, in
// the same words wherever it is read. Outside the frame nothing is revoked,
// which sets it apart from Disable: the same Connections work again once the
// frame comes round.
func (f Frame) Outside(at int64) string {
	if f.Until.Valid && at >= f.Until.Int64 {
		return "access expired"
	}
	if f.From.Valid && at < f.From.Int64 {
		return "access starts " + UTCWords(f.From.Int64)
	}
	return ""
}

// Framed is Outside as a condition on the member in table, for a statement
// that picks out the members inside theirs.
func Framed(table string, at int64) Expr {
	return TableOf("((", table, ".active_until IS NULL OR ", table, ".active_until>", Bound(at), ") AND (",
		table, ".active_from IS NULL OR ", table, ".active_from<=", Bound(at), "))")
}

// OwnAccount refuses a Session opened through single sign-on or an
// identity-aware proxy: either can name any address, so it is trusted with
// what the member reaches and nothing past it, the account's 2FA, password
// and name among them.
func OwnAccount(s *Session) error {
	switch s.Via {
	case SignInSSO:
		return CannotChange("the account", "from a single sign-on Session")
	case SignInIAP:
		return CannotChange("the account", "from an IAP Session")
	}
	return nil
}

// The Session and the member, as one statement, rather than two reads, one
// waiting on the other. The settings are read beside it.
const callerRead = `sessions.id,sessions.user_id,sessions.kind,sessions.via,sessions.expires_at,COALESCE(sessions.last_used_at,0),sessions.revoked_at,
	users.role,users.disabled_at,users.active_from,users.active_until,users.email,` + UserNameSQL

const callerFrom = `sessions
	LEFT JOIN users ON users.id=sessions.user_id`

// seat is one row of callerRead, scanned.
type seat struct {
	s        Session
	role     sql.NullString
	disabled sql.NullInt64
	frame    Frame
	email    sql.NullString
	name     sql.NullString
	settings Settings
	// For a token.
	scopes, clientID sql.NullString
	tokenExpires     sql.NullInt64
}

func (x *seat) fields(token bool) []any {
	f := []any{&x.s.ID, &x.s.UserID, &x.s.Kind, &x.s.Via, &x.s.ExpiresAt, &x.s.LastUsedAt, &x.s.RevokedAt,
		&x.role, &x.disabled, &x.frame.From, &x.frame.Until, &x.email, &x.name}
	if token {
		f = append(f, &x.scopes, &x.clientID, &x.tokenExpires)
	}
	return f
}

// loadSettings reads the settings onto the seat.
func (x *seat) loadSettings(ctx context.Context, db *sql.DB) error {
	s, err := LoadSettings(ctx, db)
	if err == nil {
		x.settings = *s
	}
	return err
}

// seated is the Session's role, or the refusal: no live member is a 403, a way
// in no longer taken is a 401 in ended's words, and a member outside their
// frame is 403 saying so.
func (x *seat) seated(ended error, now int64) error {
	if !x.role.Valid || x.disabled.Valid {
		return ErrNotMember
	}
	if !x.settings.Takes(x.s.Via) {
		return ended
	}
	if out := x.frame.Outside(now); out != "" {
		return AccountIs(out)
	}
	return nil
}

// actor is who the trail records the call as.
func (x *seat) actor(c *Call) {
	c.Trailed = true
	c.SessionID = x.s.ID
	c.ActorType = "user"
	c.ActorEmail = x.email.String
	c.ActorName = x.name.String
	if c.ActorName == "" {
		c.ActorName = x.email.String
	}
}

// Require is who is calling with at least min: an API key's member, or a
// person's Session.
func Require(ctx context.Context, db *sql.DB, r *http.Request, min Role) (*Caller, error) {
	// A route called by an agent's tool: the token already proved all of this.
	if c, ok := ctx.Value(callerKey{}).(*Caller); ok {
		return c, c.Need(min)
	}
	if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		c, err := RequireToken(ctx, db, r, "key")
		if err != nil {
			return nil, err
		}
		return c, c.Need(min)
	}
	hash, err := Hash(r)
	if err != nil {
		return nil, err
	}
	var x seat
	err = db.QueryRowContext(ctx, "SELECT "+callerRead+" FROM "+callerFrom+
		" WHERE sessions.kind='person' AND sessions.token_hash=?", hash).Scan(x.fields(false)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSignIn
	}
	if err != nil {
		return nil, err
	}
	now := Now()
	if x.s.RevokedAt.Valid || x.s.ExpiresAt <= now {
		return nil, ErrSignIn
	}
	if err := x.loadSettings(ctx, db); err != nil {
		return nil, err
	}
	if err := x.seated(ErrSignIn, now); err != nil {
		return nil, err
	}
	if err := Touch(ctx, db, &x.s, now); err != nil {
		return nil, err
	}
	if c := From(ctx); c != nil {
		x.actor(c)
	}
	caller := &Caller{Session: &x.s, Settings: &x.settings, Role: Role(x.role.String), UserID: x.s.UserID}
	return caller, caller.Need(min)
}

type callerKey struct{}

// WithCaller is ctx for a route an agent's tool calls: the caller its token
// proved, read there instead of proved again, and only ever set by the agent
// endpoint. An agent's token is refused at every route otherwise.
func WithCaller(ctx context.Context, c *Caller) context.Context {
	return SessionWith(context.WithValue(ctx, callerKey{}, c), c.Session)
}

// RequireToken is the caller a bearer token is: as is "key" for an API key,
// a Session of kind api_key, which reaches the web app's routes, or "agent"
// for an agent's token, which reaches the agent endpoint. Each is refused at
// the other's door in words that say which to use.
func RequireToken(ctx context.Context, db *sql.DB, r *http.Request, as string) (*Caller, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return nil, ErrSignIn
	}
	var x seat
	err := db.QueryRowContext(ctx, "SELECT "+callerRead+",sessions.scopes,sessions.client_id,sessions.token_expires_at FROM "+callerFrom+
		" WHERE sessions.token_hash=? AND sessions.kind IN ('agent','api_key')", SessionHash(token)).Scan(x.fields(true)...)
	found := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	now := Now()
	if found && (x.s.Kind == "agent") != (as == "agent") {
		if as == "agent" {
			return nil, ErrSignIn
		}
		return nil, ErrSignIn
	}
	if !found || x.tokenExpires.Int64 <= now {
		return nil, CredentialEnded("Token")
	}
	if x.s.RevokedAt.Valid || x.s.ExpiresAt <= now {
		return nil, CredentialEnded("Session")
	}
	if err := x.loadSettings(ctx, db); err != nil {
		return nil, err
	}
	if err := x.seated(CredentialEnded("Session"), now); err != nil {
		return nil, err
	}
	if err := Touch(ctx, db, &x.s, now); err != nil {
		return nil, err
	}
	if c := From(ctx); c != nil {
		x.actor(c)
	}
	return &Caller{
		Session: &x.s, Settings: &x.settings, Role: Role(x.role.String), UserID: x.s.UserID,
		Token: &Token{SessionID: x.s.ID, Scopes: strings.Fields(x.scopes.String), ClientID: x.clientID.String, ExpiresAt: x.tokenExpires.Int64},
	}, nil
}

// NeedScope is 403 naming the first of scopes c's token was not lent.
func (c *Caller) NeedScope(scopes ...string) error {
	for _, s := range scopes {
		if c.Token == nil || !slices.Contains(c.Token.Scopes, s) {
			return ErrNotYours
		}
	}
	return nil
}

// Guest is a guest's Connection and the invite it came from.
type Guest struct {
	SessionID, InviteID, DeviceID string
	// Name is the name the guest was invited under, as typed.
	Name string
}

// GuestCookieName is a guest's cookie, named apart from a member's so that
// opening a guest link never touches the sign-in a browser already holds here,
// and nothing that reads vs_session ever reads it.
const GuestCookieName = "vs_guest"

// GuestCookie is the header that sets it, with a Session cookie's flags, for
// the same reasons, sent only to a guest's own routes.
func GuestCookie(token string) string {
	return GuestCookieName + "=" + url.PathEscape(token) + "; Path=/api/guests; HttpOnly; Secure; SameSite=None; Partitioned; Max-Age=" + strconv.Itoa(Days*86400)
}

// RequireGuest is the guest Connection r carries: its own cookie, a live
// Session of kind guest, and an invite still open. Require never reads that
// cookie and never takes that kind, so a guest reaches nothing in /api but
// /api/guests, its only caller. No cookie, or one for no live Connection, is
// 401 in a guest's words; an ended invite is 410.
func RequireGuest(ctx context.Context, db *sql.DB, r *http.Request) (*Guest, error) {
	open := ErrSignIn
	c, err := r.Cookie(GuestCookieName)
	if err != nil || c.Value == "" {
		return nil, open
	}
	token, err := url.PathUnescape(c.Value)
	if err != nil {
		return nil, open
	}
	var g Guest
	var revoked, ended, lastUsed sql.NullInt64
	var expires int64
	err = db.QueryRowContext(ctx, `SELECT sessions.id,sessions.revoked_at,sessions.expires_at,sessions.last_used_at,device_invites.id,device_invites.device_id,COALESCE(device_invites.name,''),device_invites.ended_at
		FROM sessions JOIN device_invites ON device_invites.id=sessions.invite_id
		WHERE sessions.token_hash=? AND sessions.kind='guest'`, SessionHash(token)).
		Scan(&g.SessionID, &revoked, &expires, &lastUsed, &g.InviteID, &g.DeviceID, &g.Name, &ended)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, open
	}
	if err != nil {
		return nil, err
	}
	now := Now()
	if expires <= now {
		return nil, open
	}
	if ended.Valid || revoked.Valid {
		return nil, ExpiredOrUsed(http.StatusGone, "Invite")
	}
	if lastUsed.Int64 < now-300 {
		if _, err := db.ExecContext(ctx, "UPDATE sessions SET last_used_at=? WHERE id=?", now, g.SessionID); err != nil {
			return nil, err
		}
	}
	// The trail keeps the name the guest was invited under, and no address: a
	// guest has none.
	if call := From(ctx); call != nil {
		call.Trailed, call.SessionID, call.ActorType, call.ActorName = true, g.SessionID, "guest", g.Name
	}
	return &g, nil
}

// The rules below are written once as SQL over core.Expr, so the same rule
// is a caller's own, bound to their id, and a correlated one that reads it off
// a member's row, as resolving ids does.

// segmentsGiven is whether a member was given the Segment in segment.
func segmentsGiven(segment, user Expr) Expr {
	return TableOf(segment, " IN (SELECT segment_id FROM segment_memberships WHERE user_id=", user, ")")
}

// assigned is the Devices assigned to a member, as a condition on the Device
// in table.
func assigned(table string, user Expr) Expr {
	return TableOf(table, ".id IN (SELECT device_id FROM device_memberships WHERE user_id=", user, ")")
}

// invited is the Devices a member has an open invite to: shared with them by
// somebody connected to it, until that host leaves or the invite is removed.
func invited(table string, user Expr) Expr {
	return TableOf(table, ".id IN (SELECT device_id FROM device_invites WHERE user_id=", user, " AND ended_at IS NULL)")
}

// Reaches is whether a member reaches the Device in table. One rule for
// every role: a Device in a Segment they were given, or one assigned to them
// on its own. Both add; a Policy decides what is done on a Device, never who
// reaches it. Nothing given is nothing reached. Two are reached by their owner alone,
// whatever their role: a session, by whoever issued its code, until it is
// installed; and a personal Device, which is in no Segment, for good. invites
// false is reach without the Devices shared by an open invite: what a member
// reaches for good.
func Reaches(table string, user Expr, invites bool) Expr {
	owned := table + ".id IN (SELECT device_connections.device_id FROM device_connections WHERE device_connections.protocol = 'daemon' AND device_connections.installed = 0) OR " + table + ".segment_id IS NULL"
	own := TableOf("((NOT (", owned, ") AND (", segmentsGiven(Raw(table+".segment_id"), user),
		"\n    OR ", assigned(table, user), "))\n    OR ((", owned, ") AND ", table, ".owner_id=", user, "))")
	if !invites {
		return own
	}
	return TableOf("(", own, " OR ", invited(table, user), ")")
}

// SeesSegment is, below admin, whether a member is shown the Segment in
// table: one they were given, or the Segment of a Device they reach. Its
// subquery reads devices, so user is never a column of that table.
func SeesSegment(table string, user Expr) Expr {
	return TableOf("(", segmentsGiven(Raw(table+".id"), user), "\n    OR ", table,
		".id IN (SELECT devices.segment_id FROM devices WHERE ", Reaches("devices", user, true), "))")
}

// SeesPolicy is, below admin, whether a member is shown the Policy in table:
// every one to an Operator and a Power User, who name one on a code; to a
// Limited member, the one on a Device they reach. Its subquery reads devices,
// so user is never a column of that table.
func SeesPolicy(table string, user Expr) Expr {
	return TableOf("(\n      EXISTS (SELECT 1 FROM users WHERE users.id=", user, " AND users.role IN ('operator','power'))\n      OR ",
		table, ".id IN (SELECT devices.policy_id FROM devices WHERE ", Reaches("devices", user, true), "))")
}

// Reachable is the Devices c reaches, as a condition to add to a WHERE.
func (c *Caller) Reachable(table string, invites bool) Expr {
	return TableOf(" AND ", Reaches(table, Bound(c.UserID), invites))
}

// DeviceFrom is the devices table with what is worked out about each row:
// its daemon's columns, from its daemon connection, the one it may have;
// whether every connection holds its Policy; and whether it is a session
// rather than an install, or a Jump Server. A subquery has no name of its
// own, so it takes the table's, and the same rules read either one.
// device_connections is read twice, so its daemon row is named.
const DeviceFrom = `(SELECT devices.*, daemon.id AS daemon_id, daemon.hostname, COALESCE(daemon.os, 'other') AS os, daemon.os_version,
	COALESCE(daemon.arch, '') AS arch, daemon.desktop, daemon.vsdaemon_version, daemon.public_key, COALESCE(daemon.installed, 0) AS installed,
	COALESCE(daemon.run_as, 'user') AS run_as, daemon.local_ips,
	COALESCE((SELECT MIN(COALESCE(device_connections.policy_hash = policies.hash, 0)) FROM device_connections
		WHERE device_connections.device_id = devices.id), 0) AS compliant,
	COALESCE(daemon.installed = 0, 0) AS session,
	COALESCE(daemon.installed = 1 AND COALESCE(policies.jump_server, 'off') = 'allow', 0) AS jump_server,
	(SELECT json_group_array(json_object('id', ordered.id, 'name', ordered.name, 'protocol', ordered.protocol,
		'address', ordered.address, 'port', ordered.port, 'path', ordered.path, 'jump_server_id', ordered.jump_server_id,
		'online_since', ordered.online_since, 'offline_since', ordered.offline_since, 'last_accessed_at', ordered.last_accessed_at))
		FROM (SELECT device_connections.* FROM device_connections WHERE device_connections.device_id = devices.id
			ORDER BY device_connections.protocol <> 'daemon', device_connections.created_at, device_connections.id) AS ordered) AS connections
	FROM devices LEFT JOIN device_connections AS daemon ON daemon.device_id = devices.id AND daemon.protocol = 'daemon'
	LEFT JOIN policies ON policies.id = devices.policy_id) AS devices`

// DeviceCols are a Device's columns as its routes answer them. connections
// is a JSON array, the daemon first and the rest as they were added
// (Arrays reads it).
const DeviceCols = "id,name,connections,hostname,os,os_version,arch,desktop,vsdaemon_version,public_key,installed,run_as,policy_id,compliant,owner_id,segment_id,group_id,person_notes,agent_notes,local_ips,created_at"

// NamedCols are a Group's or a Segment's columns.
const NamedCols = "id,name,description,created_at,updated_at"

// SegmentsLetIn is, below admin, the Segments c was given, as a condition on
// col, a column holding a Segment's id.
func (c *Caller) SegmentsLetIn(col string) Expr {
	return segmentsGiven(Raw(col), Bound(c.UserID))
}

// InSegment is whether c may put a Device or a code in a Segment: below
// admin, only one they were given. An Owner or an Admin puts one in any.
func (c *Caller) InSegment(ctx context.Context, db Querier, segmentID string) (bool, error) {
	if c.Role.Rank() >= Admin.Rank() {
		return true, nil
	}
	return Exists(ctx, db, "SELECT 1 FROM segment_memberships WHERE user_id=? AND segment_id=?", c.UserID, segmentID)
}

// SeenPolicies is the Policies a Limited member is shown, as a subquery of
// their ids: the one on any Device they reach. An Operator and up is shown
// every one, and gets nil.
func (c *Caller) SeenPolicies() *Expr {
	if c.Role.Rank() >= Operator.Rank() {
		return nil
	}
	e := TableOf("SELECT policies.id FROM policies WHERE ", SeesPolicy("policies", Bound(c.UserID)))
	return &e
}

// MayAssign is whether c may set a Policy on a Device: a Power User's, and
// only one of their Assignable Policies.
func (c *Caller) MayAssign(ctx context.Context, db Querier, policyID string) error {
	if err := c.Need(Power); err != nil {
		return err
	}
	return c.MayName(ctx, db, policyID)
}

// MayChange is whether c may move a Device, or a session at Install, from
// one Policy to another: both have to be among their Assignable Policies, so
// nobody takes a Device off a Policy they could not have put it on.
func (c *Caller) MayChange(ctx context.Context, db Querier, from, to string) error {
	if from != "" && from != to {
		if err := c.MayName(ctx, db, from); err != nil {
			return err
		}
	}
	return c.MayName(ctx, db, to)
}

// MayName is whether c may name a Policy on the code a Device joins with, at
// Install or on a Device: one of their Assignable Policies, whatever their role.
// One they are not shown is not there to them.
func (c *Caller) MayName(ctx context.Context, db Querier, policyID string) error {
	if seen := c.SeenPolicies(); seen != nil {
		shown, err := Exists(ctx, db, "SELECT 1 FROM policies WHERE id=? AND id IN ("+seen.SQL+")", append([]any{policyID}, seen.Args...)...)
		if err != nil {
			return err
		}
		if !shown {
			return NotFound("Policy")
		}
	}
	allowed, err := Exists(ctx, db, "SELECT 1 FROM policy_memberships WHERE user_id=? AND policy_id=?", c.UserID, policyID)
	if err != nil || allowed {
		return err
	}
	return NotGiven("policy_id", "policy_ids")
}

// Reached is the Device c reaches by id, as its routes answer it, or 404.
// invites false leaves out the Devices shared with c by an open invite. The
// trail records the call as about it.
func (c *Caller) Reached(ctx context.Context, db Querier, deviceID string, invites bool) (*Row, error) {
	r := c.Reachable("devices", invites)
	m, err := One(ctx, db, "SELECT "+prefixed("devices", DeviceCols)+" FROM "+DeviceFrom+" WHERE devices.id=?"+r.SQL,
		append([]any{deviceID}, r.Args...)...)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, NotFound("Device")
	}
	Arrays(m, "connections")
	if call := From(ctx); call != nil {
		call.Trailed = true
		call.DeviceID = deviceID
	}
	return m, nil
}

// DeviceNamed is a Device as an agent names it: by name or by id,
// everywhere device appears.
func (c *Caller) DeviceNamed(ctx context.Context, db Querier, what string) (*Row, error) {
	if strings.HasPrefix(what, "mch_") {
		return c.Reached(ctx, db, what, true)
	}
	r := c.Reachable("devices", true)
	hit, err := One(ctx, db, "SELECT devices.id FROM devices WHERE devices.name=?"+r.SQL,
		append([]any{what}, r.Args...)...)
	if err != nil {
		return nil, err
	}
	if hit == nil {
		return nil, NotFound("Device")
	}
	id, _ := hit.String("id")
	return c.Reached(ctx, db, id, true)
}

// Standing is which of these Sessions may still hold a channel on a Device:
// the connect gate's answer given again, without the request. The Session is
// live and not revoked, and a way in still taken; its member is there, enabled
// and inside their time frame; and what they were given, or an open invite,
// reaches the Device. A guest's Connection
// stands on its invite alone, while that is open and for this Device. The
// hub asks for every channel open on a Device after every write that could
// end or narrow access, and when StandsUntil comes, and closes the channels
// of the Sessions not answered.
func Standing(ctx context.Context, db *sql.DB, deviceID string, sessionIDs []string) ([]string, error) {
	reach := Reaches("devices", Raw("sessions.user_id"), true)
	now := time.Now().Unix()
	inside := Framed("users", now)
	list, err := json.Marshal(sessionIDs)
	if err != nil {
		return nil, err
	}
	args := append([]any{deviceID}, inside.Args...)
	args = append(args, string(list), now)
	args = append(args, reach.Args...)
	members, err := Rows(ctx, db, `SELECT sessions.id,sessions.via,`+SettingSQL("sign_in")+` AS sign_in FROM sessions
		JOIN devices ON devices.id=?
		JOIN users ON users.id=sessions.user_id AND users.disabled_at IS NULL AND `+inside.SQL+`
		WHERE sessions.id IN (SELECT value FROM json_each(?)) AND sessions.revoked_at IS NULL AND sessions.expires_at>? AND `+reach.SQL, args...)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range members {
		id, _ := r.String("id")
		via, _ := r.String("via")
		signIn, _ := r.String("sign_in")
		if Takes(SignInOf(signIn).Ways(), via) {
			out = append(out, id)
		}
	}
	// A guest stands while their invite to this Device is open: no
	// membership, no sign-in, and no other Device.
	guests, err := Rows(ctx, db, `SELECT sessions.id FROM sessions
		JOIN device_invites ON device_invites.id=sessions.invite_id AND device_invites.device_id=? AND device_invites.ended_at IS NULL
		JOIN devices ON devices.id=device_invites.device_id
		WHERE sessions.id IN (SELECT value FROM json_each(?)) AND sessions.kind='guest' AND sessions.revoked_at IS NULL AND sessions.expires_at>?`,
		deviceID, string(list), now)
	if err != nil {
		return nil, err
	}
	for _, r := range guests {
		id, _ := r.String("id")
		out = append(out, id)
	}
	return out, nil
}

// StandsUntil is when the first of these Sessions stops standing with
// nothing written to say so: its own expiry, or the end of its member's time
// frame, in unix seconds. Zero is none of them.
func StandsUntil(ctx context.Context, db *sql.DB, sessionIDs []string) (int64, error) {
	if len(sessionIDs) == 0 {
		return 0, nil
	}
	list, err := json.Marshal(sessionIDs)
	if err != nil {
		return 0, err
	}
	var until sql.NullInt64
	err = db.QueryRowContext(ctx, `SELECT MIN(MIN(sessions.expires_at,COALESCE(users.active_until,sessions.expires_at))) FROM sessions
		LEFT JOIN users ON users.id=sessions.user_id WHERE sessions.id IN (SELECT value FROM json_each(?))`, string(list)).Scan(&until)
	return until.Int64, err
}

// SharedBy is who shared the Device in table with c, on a Device c
// reaches only through an open invite: its host, as "Name <email>", or the
// address alone where the host has no name of their own. NULL on every
// Device c reaches for good.
func (c *Caller) SharedBy(table string) Expr {
	own := Reaches(table, Bound(c.UserID), false)
	return TableOf("(CASE WHEN ", own, ` THEN NULL ELSE (
		SELECT CASE WHEN `+UserNameSQL+`='' THEN users.email ELSE `+UserNameSQL+`||' <'||users.email||'>' END
		  FROM device_invites JOIN users ON users.id=device_invites.invited_by_id
		 WHERE device_invites.device_id=`+table+".id AND device_invites.user_id=", Bound(c.UserID),
		" AND device_invites.ended_at IS NULL ORDER BY device_invites.created_at LIMIT 1) END)")
}

// MemberReaches is whether the member in the table member reaches the Device
// in table, invites included.
func MemberReaches(table string) Expr {
	return Reaches(table, Raw("users.id"), true)
}

// ReachesForGood is whether c reaches a Device without an invite: a member
// who reaches it only by one does not invite in turn, nor change its record.
func (c *Caller) ReachesForGood(ctx context.Context, db Querier, deviceID string) (bool, error) {
	r := c.Reachable("devices", false)
	return Exists(ctx, db, "SELECT 1 FROM devices WHERE devices.id=?"+r.SQL, append([]any{deviceID}, r.Args...)...)
}

// Online is whether a Device is reachable now, worked out from its two
// timestamps: the newer wins, and a tie is online, since a Device restarting
// for an update closes and connects in the same second. Each is written when
// it happens, so nothing goes stale.
func Online(onlineSince, offlineSince sql.NullInt64) bool {
	return onlineSince.Valid && onlineSince.Int64 >= offlineSince.Int64
}

const (
	// RetentionFirst is the days of activity kept when the settings are made,
	// and RetentionMost the most they may keep.
	RetentionFirst = 3
	RetentionMost  = 3650
)
