// Members: is /api/members: who is in, and with which role, and each
// member's own account under their record: /api/members/me is the caller's.

package routes

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// Members is the members.
type Members struct {
	DB     *sql.DB
	Cfg    common.Config
	Hub    *common.Hub
	Limits *common.Limits
}

// Register adds the routes. me stands for the caller's own id wherever a
// member's is taken.
func (m *Members) Register(handle common.Handle) {
	handle("/api/me", m.me)
	handle("/api/members", m.members)
	handle("/api/members/{user}", m.member)
	handle("/api/members/{user}/totp", m.totp)
	handle("/api/members/{user}/totp/verify", m.verifyTOTP)
	handle("/api/members/{user}/sessions", m.signOut)
	for _, g := range grants {
		handle("/api/members/{user}/"+g.path+"/{id}", m.grant(g))
	}
}

// grant is one kind of record a member is given: Segments or Devices, each
// a row of its own table.
type grant struct {
	data.Grant
	// path is its part of the address, filter the members list's parameter
	// for those given one, and thing what one record is called.
	path, filter, thing string
}

// grants are every kind, and each adds: every Device in a Segment given, and
// each Device assigned on its own. Taking one away closes what that member
// has open that it let in, at once.
var grants = []grant{
	{data.GrantSegments, "segments", "segment_id", "Segment"},
	{data.GrantDevices, "devices", "device_id", "Device"},
	{data.GrantPolicies, "policies", "policy_id", "Policy"},
}

// ownFields are what a person changes on their own account and nobody
// else's: their password. An Admin sets somebody else's password apart, in
// setPassword, and a name is an Admin's, in rename.
var ownFields = []string{"password"}

// self is the browser Session of the person whose account the path names,
// which has to be their own. A single sign-on one changes nothing: the
// provider holds the account.
func (m *Members) self(r *http.Request) (*common.Session, error) {
	s, err := common.Person(r.Context(), m.DB, r)
	if err != nil {
		return nil, err
	}
	if id := r.PathValue("user"); id != "me" && id != s.UserID {
		return nil, common.ErrNotYours
	}
	return s, common.OwnAccount(s)
}

// target is the member the path names, me read as the caller.
func target(r *http.Request, c *common.Caller) string {
	if id := r.PathValue("user"); id != "me" {
		return id
	}
	return c.UserID
}

// roles are the roles a member can be given; the owner's is transferred.
var roles = []common.Role{common.Limited, common.Operator, common.Power, common.Admin}

// framedRoles are the roles an access time frame is for. An Admin and the
// Owner run the app server and are never shut out of it on a date.
var framedRoles = []common.Role{common.Limited, common.Operator, common.Power}

// newFields are whether a member is given every Segment, and every Policy,
// made from now on (data.GiveMember).
var newFields = []string{"new_segments", "new_policies"}

var membersEmail = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

func roleOf(v any, def common.Role) (common.Role, error) {
	if v == nil {
		return def, nil
	}
	s, _ := v.(string)
	if !slices.Contains(roles, common.Role(s)) {
		return "", common.MustBe("role", common.OneOf("limited", "operator", "power", "admin"))
	}
	return common.Role(s), nil
}

func (m *Members) members(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		// Who an invite to a Device could name, for whoever may invite onto
		// it, any role.
		if q := r.URL.Query(); q.Has("invitable_to") {
			c, deviceID, err := inviteHost(ctx, m.DB, r, q.Get("invitable_to"))
			if err != nil {
				return err
			}
			q.Del("invitable_to")
			return common.ListAnswer(ctx, w, withQuery(r, q), m.DB, data.MembersInvitable(deviceID, common.ViewerOf(c)))
		}
		c, err := common.Require(ctx, m.DB, r, common.Limited)
		if err != nil {
			return err
		}
		// Every role sees itself; below Operator, nobody else.
		var scope []common.Expr
		if c.Role.Rank() < common.Operator.Rank() {
			scope = append(scope, common.TableOf("users.id=", common.Bound(c.UserID)))
		}
		// Those given a record: the filters are on what each row lists, not
		// a column of it.
		q := r.URL.Query()
		for _, g := range grants {
			if q.Has(g.filter) {
				scope = append(scope, data.GrantGiven(g.Grant, q.Get(g.filter)))
				q.Del(g.filter)
			}
		}
		return common.ListAnswer(ctx, w, withQuery(r, q), m.DB, data.MembersList(common.ViewerOf(c), scope))
	case http.MethodPost:
		return m.add(w, r)
	}
	if _, err := common.Require(ctx, m.DB, r, common.Admin); err != nil {
		return err
	}
	return common.NotAllowed()
}

// add is an email, a role, never owner, and a password, and optionally a name.
// The membership and the account exist from this moment, with nothing to
// accept and nothing sent: whoever adds somebody tells them the password.
func (m *Members) add(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, m.DB, r, common.Admin)
	if err != nil {
		return err
	}
	b, err := common.ParseBody(common.From(ctx).Body, "email", "role", "password", "first_name", "last_name")
	if err != nil {
		return err
	}
	address, err := b.MustText("email", 200)
	if err != nil {
		return err
	}
	address = strings.ToLower(address)
	if !membersEmail.MatchString(address) {
		return common.MustBe("email", "a valid email address")
	}
	role, err := roleOf(b["role"], common.Operator)
	if err != nil {
		return err
	}

	// A password only where people sign in with one: through single sign-on
	// or a proxy alone, the provider holds it.
	password, err := b.OptText("password", common.PasswordLongest)
	if err != nil {
		return err
	}
	byPassword := c.Settings.SignInSetting.Password.Enabled
	if byPassword && password == "" {
		return common.Required("password")
	}
	if !byPassword && password != "" {
		return common.Requires("password", "sign_in.password.enabled")
	}
	first, err := b.OptText("first_name", 60)
	if err != nil {
		return err
	}
	last, err := b.OptText("last_name", 60)
	if err != nil {
		return err
	}

	// An account is a member, so an address with one is a member already.
	taken, err := data.MembersTaken(ctx, m.DB, address)
	if err != nil {
		return err
	}
	if taken {
		return common.AlreadyExists("Member")
	}
	var hash string
	if password != "" {
		if err := m.Limits.Hashing.Take(""); err != nil {
			return err
		}
		if hash, err = common.HashPassword(password); err != nil {
			return err
		}
	}
	userID := common.NewID("usr")
	// A new member is given every Segment there is, and every one made
	// later, by the data layer; a Limited member is given none, and reaches
	// the Devices assigned to them.
	given := 1
	if role == common.Limited {
		given = 0
	}
	if err := data.MembersAdd(ctx, m.DB, data.MembersNew{UserID: userID, Address: address, FirstName: first, LastName: last, PasswordHash: hash,
		Role: role, AddedBy: c.UserID, Given: given}); err != nil {
		return err
	}
	row, err := data.MembersRow(ctx, m.DB, userID)
	if err != nil {
		return err
	}
	return common.JSON(w, http.StatusCreated, row)
}

// member is changing or removing one. A password is the person's own; a
// name is an Admin's, their own included; anything else is over the
// membership, and needs an Admin over that member, never the member themself.
func (m *Members) member(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	b, err := common.ParseBody(common.From(ctx).Body, append([]string{"password", "current_password", "first_name", "last_name", "role", "disabled", "active_from", "active_until"}, newFields...)...)
	if err != nil {
		return err
	}
	// A password on somebody else's account is an Admin setting it for them.
	if id := r.PathValue("user"); r.Method == http.MethodPatch && b.Has("password") && id != "me" {
		if s, err := common.Person(ctx, m.DB, r); err == nil && s.UserID != id {
			return m.setPassword(w, r, b, id)
		}
	}
	if r.Method == http.MethodPatch && (b.Has("first_name") || b.Has("last_name")) {
		return m.rename(w, r, b)
	}
	if r.Method == http.MethodPatch && slices.ContainsFunc(ownFields, b.Has) {
		return m.own(w, r, b)
	}
	c, err := common.Require(ctx, m.DB, r, common.Admin)
	if err != nil {
		return err
	}
	if r.Method != http.MethodPatch && r.Method != http.MethodDelete {
		return common.NotAllowed()
	}
	userID := target(r, c)
	role, found, err := data.MembersRole(ctx, m.DB, userID)
	if err != nil {
		return err
	}
	if !found {
		return common.NotFound("Member")
	}
	// Ownership moves as a change of role, sent on its own.
	if r.Method == http.MethodPatch && b["role"] == string(common.Owner) {
		return m.transfer(w, r, c, b, userID)
	}
	// The owner cannot be disabled, removed, or have their role changed. What
	// they are given is nobody's to change but by rank, below.
	onlyNew := r.Method == http.MethodPatch && len(b) > 0
	for k := range b {
		onlyNew = onlyNew && slices.Contains(newFields, k)
	}
	if role == common.Owner && !onlyNew {
		return common.CannotChange("the owner", "except by transfer")
	}
	// An Admin's own new_segments and new_policies are theirs to set, as
	// their own Segments and Policies are; nothing else of their own is.
	if r.Method == http.MethodPatch && userID == c.UserID && !onlyNew {
		return common.CannotChange("your own membership", "here")
	}
	// Nobody may reach past their own rank.
	if role.Rank() > c.Role.Rank() {
		return common.ErrNotYours
	}
	if r.Method == http.MethodDelete {
		return m.remove(w, r, c, userID)
	}
	return m.change(w, r, c, b, userID, role)
}

// change is exactly one decision: a role, disabled, a time frame (either end
// or both), or whether new Segments are given. Each has its own line in
// the trail, and a request carrying two could not be read back.
func (m *Members) change(w http.ResponseWriter, r *http.Request, c *common.Caller, b common.Body, userID string, had common.Role) error {
	ctx := r.Context()
	hasRole, hasDisabled := b.Has("role"), b.Has("disabled")
	hasFrame := b.Has("active_from") || b.Has("active_until")
	hasNew := slices.ContainsFunc(newFields, b.Has)
	n := 0
	for _, v := range []bool{hasRole, hasDisabled, hasFrame, hasNew} {
		if v {
			n++
		}
	}
	if n != 1 {
		return common.ExactlyOne("role", "disabled", "active_from and active_until", "new_segments or new_policies")
	}
	var err error
	switch {
	// A new role reaches what is already open at once. What they were
	// given stays: every role reaches by the same rule.
	case hasRole:
		role, rerr := roleOf(b["role"], "")
		if rerr != nil || b["role"] == nil {
			return common.MustBe("role", common.OneOf("limited", "operator", "power", "admin"))
		}
		// A promotion to Admin takes any time frame away: an Admin has none.
		err = data.MembersSetRole(ctx, m.DB, userID, role, !slices.Contains(framedRoles, role))

	// Only what comes later: the Segments there are now are given or taken
	// one by one.
	case hasNew:
		var p common.Patch
		for _, k := range newFields {
			if !b.Has(k) {
				continue
			}
			v, ok := b[k].(bool)
			if !ok {
				return common.MustBe(k, "a boolean")
			}
			p.Put(k, map[bool]int{true: 1, false: 0}[v])
		}
		err = data.MembersSetNew(ctx, m.DB, userID, p)

	// Outside the frame every request is refused and nothing is revoked: the
	// same Connections work again once it comes round.
	case hasFrame:
		if !slices.Contains(framedRoles, had) {
			return common.Requires("active_from and active_until", "a role below admin")
		}
		var f common.Frame
		if f, err = data.MembersFrame(ctx, m.DB, userID); err != nil {
			return err
		}
		from, until := f.From, f.Until
		if b.Has("active_from") {
			if from, err = frameEnd(b, "active_from"); err != nil {
				return err
			}
		}
		if b.Has("active_until") {
			if until, err = frameEnd(b, "active_until"); err != nil {
				return err
			}
		}
		if from.Valid && until.Valid && until.Int64 <= from.Int64 {
			return common.MustBe("active_until", "after active_from")
		}
		err = data.MembersSetFrame(ctx, m.DB, userID, from, until)

	// A disabled membership ends the member's Sessions, browsers, agents and
	// API keys alike.
	default:
		var at any
		if b["disabled"] == true {
			at = common.Now()
		}
		if err := data.MembersSetDisabled(ctx, m.DB, userID, at); err != nil {
			return err
		}
		if at != nil {
			err = data.MembersEndSessions(ctx, m.DB, userID)
		}
	}
	if err != nil {
		return err
	}
	// Whatever narrowed reaches what is open now, and a new time frame's end
	// is counted from now.
	m.Hub.Settle(ctx)
	return common.Empty(w)
}

// transfer moves ownership to another member, the owner's to do, sent on its
// own: they become the owner and the owner an admin, in one write. Only to an
// active member.
func (m *Members) transfer(w http.ResponseWriter, r *http.Request, c *common.Caller, b common.Body, to string) error {
	ctx := r.Context()
	if err := c.Need(common.Owner); err != nil {
		return err
	}
	if len(b) != 1 {
		return common.ExactlyOne("role", "the other fields")
	}
	if err := originCheck(r); err != nil {
		return err
	}
	if to == c.UserID {
		return common.CannotChange("role", "to owner on yourself")
	}
	member, err := data.MembersIsActive(ctx, m.DB, to)
	if err != nil {
		return err
	}
	if !member {
		return common.NotFound("Member")
	}
	if err := data.MembersTransfer(ctx, m.DB, c.UserID, to); err != nil {
		return err
	}
	m.Hub.Settle(ctx)
	return common.Empty(w)
}

// frameEnd is one end of a time frame as sent: unix seconds, or null for
// none.
func frameEnd(b common.Body, field string) (sql.NullInt64, error) {
	v := b[field]
	if v == nil {
		return sql.NullInt64{}, nil
	}
	n, ok := v.(json.Number)
	i, err := n.Int64()
	if !ok || err != nil || i < 0 {
		return sql.NullInt64{}, common.MustBe(field, "a Unix timestamp in seconds or null")
	}
	return sql.NullInt64{Int64: i, Valid: true}, nil
}

// remove takes a member out. Their own Devices are deleted with them, and
// the codes that would have seated more are cancelled: a Device nobody may
// use any longer is one to stop holding a place for, and each online is told
// it is gone at once. Their Sessions go with the membership, and the channels
// they hold.
func (m *Members) remove(w http.ResponseWriter, r *http.Request, c *common.Caller, userID string) error {
	if err := data.MembersRemove(r.Context(), m.DB, userID); err != nil {
		return err
	}
	m.Hub.Settle(r.Context())
	return common.Empty(w)
}

// account is what /api/me carries beside the member: their 2FA,
// which Session this request arrived on (so a Connections list can mark this
// browser), and how it was opened (so a single sign-on one can leave the
// account's own controls off the screen).
func (m *Members) account(ctx context.Context, row *common.Row, s *common.Session) error {
	f, err := m.twoFactor(ctx, s)
	if err != nil {
		return err
	}
	row.Set("session_id", s.ID)
	row.Set("via", s.Via)
	row.Set("totp", f.Secret != "")
	// The settings' 2FA, so the Profile shows only what it asks.
	row.Set("two_factor", f.Required)
	return nil
}

// own is the caller's own password, with the one it replaces, and nothing
// else beside it.
func (m *Members) own(w http.ResponseWriter, r *http.Request, b common.Body) error {
	s, err := m.self(r)
	if err != nil {
		return err
	}
	for k := range b {
		if k != "password" && k != "current_password" {
			return common.ExactlyOne("first_name and last_name", "password")
		}
	}
	if err := m.changePassword(r, s, b); err != nil {
		return err
	}
	return common.Empty(w)
}

// rename is a member's name, first and last together: an Admin's to change,
// on any member up to their own rank and on themselves, as managing members
// is. Nobody below Admin changes a name, their own included. Optional: blank
// clears it, and the address stands in.
func (m *Members) rename(w http.ResponseWriter, r *http.Request, b common.Body) error {
	ctx := r.Context()
	c, err := common.Require(ctx, m.DB, r, common.Admin)
	if err != nil {
		return err
	}
	for k := range b {
		if k != "first_name" && k != "last_name" {
			return common.ExactlyOne("first_name and last_name", "password")
		}
	}
	userID := target(r, c)
	role, found, err := data.MembersRole(ctx, m.DB, userID)
	if err != nil {
		return err
	}
	if !found {
		return common.NotFound("Member")
	}
	if role.Rank() > c.Role.Rank() {
		return common.ErrNotYours
	}
	first, err := b.OptText("first_name", 60)
	if err != nil {
		return err
	}
	last, err := b.OptText("last_name", 60)
	if err != nil {
		return err
	}
	if err := data.UserSetName(ctx, m.DB, userID, first, last); err != nil {
		return err
	}
	return common.Empty(w)
}

// totp is a member's TOTP: a new secret to add, the person's own and only
// while the settings ask for TOTP, and taking it off. Taken off, their own or
// anybody's by an Admin or the Owner, nothing else changes: their Sessions
// stand, and the next sign-in sets it up again where the settings ask.
func (m *Members) totp(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	switch r.Method {
	case http.MethodPost:
		s, err := m.self(r)
		if err != nil {
			return err
		}
		// Nothing is read from the body, but it is still one.
		if _, err := common.ParseBody(common.From(ctx).Body); err != nil {
			return err
		}
		f, err := m.twoFactor(ctx, s)
		if err != nil {
			return err
		}
		if f.Required != common.TwoFactorTOTP {
			return common.Requires("TOTP", "two_factor.method totp")
		}
		if f.Secret != "" {
			return common.InState("TOTP", "already enabled")
		}
		setup, err := beginTOTP(ctx, m.DB, m.Cfg.SealKey, f)
		if err != nil {
			return err
		}
		return common.JSON(w, http.StatusOK, setup)

	case http.MethodDelete:
		c, err := common.Require(ctx, m.DB, r, common.Limited)
		if err != nil {
			return err
		}
		userID := target(r, c)
		if userID != c.UserID {
			if err := c.Need(common.Admin); err != nil {
				return err
			}
			if _, found, err := data.MembersRole(ctx, m.DB, userID); err != nil || !found {
				return cmp.Or(err, common.NotFound("Member"))
			}
			if err := data.MembersResetTwoFactor(ctx, m.DB, userID); err != nil {
				return err
			}
			return common.Empty(w)
		}
		s, err := m.self(r)
		if err != nil {
			return err
		}
		if err := data.UserClearTOTP(ctx, m.DB, s.UserID); err != nil {
			return err
		}
		return common.Empty(w)
	}
	if _, err := common.Person(ctx, m.DB, r); err != nil {
		return err
	}
	return common.NotAllowed()
}

// verifyTOTP saves the secret shown, on a first code from it: that is what
// proves it reached an authenticator.
func (m *Members) verifyTOTP(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	s, err := m.self(r)
	if err != nil {
		return err
	}
	if r.Method != http.MethodPost {
		return common.NotAllowed()
	}
	f, err := m.twoFactor(ctx, s)
	if err != nil {
		return err
	}
	if f.Secret != "" {
		return common.InState("TOTP", "already enabled")
	}
	b, err := common.ParseBody(common.From(ctx).Body, "code")
	if err != nil {
		return err
	}
	typed, err := b.MustText("code", 40)
	if err != nil {
		return err
	}
	if f.Pending == "" {
		return common.Requires("totp/verify", "POST /api/members/me/totp first")
	}
	plain, err := common.Unseal(m.Cfg.SealKey, f.Pending)
	if err != nil {
		return err
	}
	step, ok := common.TOTPMatch(plain, nonDigits.ReplaceAllString(typed, ""), common.Now(), 0)
	if !ok {
		return common.DoesNotMatch("code", "the TOTP secret")
	}
	saved, err := data.UserSaveTOTP(ctx, m.DB, s.UserID, f.Pending, step)
	if err != nil {
		return err
	}
	if !saved {
		return common.Requires("totp/verify", "POST /api/members/me/totp first")
	}
	return common.Empty(w)
}

// signOut is signing a member out everywhere: every browser's and every
// agent's Session of theirs, and not their API keys, which are ended where
// they were made. Each reads as revoked under Connections, and its channels
// close at once. Your own, or, for an Admin or the Owner,
// anybody's up to their own rank: nobody but the owner signs out the owner,
// as a rogue admin could otherwise keep the owner signed out for good.
func (m *Members) signOut(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, m.DB, r, common.Limited)
	if err != nil {
		return err
	}
	if r.Method != http.MethodDelete {
		return common.NotAllowed()
	}
	userID := target(r, c)
	if userID != c.UserID {
		if err := c.Need(common.Admin); err != nil {
			return err
		}
		role, found, err := data.MembersRole(ctx, m.DB, userID)
		if err != nil {
			return err
		}
		if !found {
			return common.NotFound("Member")
		}
		if role.Rank() > c.Role.Rank() {
			return common.ErrNotYours
		}
	}
	if err := data.UserEndAllSessions(ctx, m.DB, userID); err != nil {
		return err
	}
	m.Hub.Settle(ctx)
	if userID == c.UserID {
		w.Header().Add("Set-Cookie", common.ClearCookie(common.CookieName))
	}
	return common.Empty(w)
}

// twoFactor is the person's 2FA as it stands.
func (m *Members) twoFactor(ctx context.Context, s *common.Session) (*data.TwoFactor, error) {
	f, err := data.TwoFactorOf(ctx, m.DB, s.UserID)
	if err != nil {
		return nil, err
	}
	if f == nil {
		return nil, common.ErrSignIn
	}
	return f, nil
}

// totpSetup is what a person is shown to add a secret to an authenticator.
type totpSetup struct {
	Secret string `json:"secret"`
	QR     string `json:"qr"`
}

// beginTOTP is a new secret, kept pending and sealed until a first code
// confirms it, for Profile and for a sign-in that has to set one up.
func beginTOTP(ctx context.Context, db *sql.DB, key []byte, f *data.TwoFactor) (*totpSetup, error) {
	secret := common.TOTPSecret()
	sealed, err := common.Seal(key, secret)
	if err != nil {
		return nil, err
	}
	if err := data.UserSetPending(ctx, db, f.UserID, sealed); err != nil {
		return nil, err
	}
	qr, err := common.QRCode(common.TOTPURI("ViewScale", f.Address, secret))
	if err != nil {
		return nil, err
	}
	return &totpSetup{secret, qr}, nil
}

// changePassword sets the account's password. One already set is given again
// first, and the account's other Sessions end, agents and API keys included.
func (m *Members) changePassword(r *http.Request, s *common.Session, b common.Body) error {
	ctx := r.Context()
	// What was typed never reaches the trail.
	common.From(ctx).Body = ""
	next, err := b.MustText("password", common.PasswordLongest)
	if err != nil {
		return err
	}
	stored, err := data.UserPasswordHash(ctx, m.DB, s.UserID)
	if err != nil {
		return err
	}
	// One count covers the check and the hash after it.
	if err := m.Limits.Hashing.Take(""); err != nil {
		return err
	}
	if stored != "" {
		current, err := b.OptText("current_password", common.PasswordLongest)
		if err != nil {
			return err
		}
		if !common.PasswordMatches(stored, current) {
			return common.DoesNotMatch("current_password", "the password")
		}
	}
	hash, err := common.HashPassword(next)
	if err != nil {
		return err
	}
	if err := data.UserSetPassword(ctx, m.DB, s.UserID, s.ID, hash); err != nil {
		return err
	}
	m.Hub.Settle(ctx)
	return nil
}

// setPassword is an Admin giving another member a new password, from a
// browser and never an agent: there is no reset by email, so this is how a
// forgotten one is replaced. Up to the Admin's own rank, so never the Owner's
// but by the Owner. Every Session of theirs ends, agents and API keys included.
func (m *Members) setPassword(w http.ResponseWriter, r *http.Request, b common.Body, userID string) error {
	ctx := r.Context()
	c, err := common.Require(ctx, m.DB, r, common.Admin)
	if err != nil {
		return err
	}
	// What was typed never reaches the trail.
	common.From(ctx).Body = ""
	if len(b) != 1 {
		return common.ExactlyOne("password", "the other fields")
	}
	if !c.Settings.SignInSetting.Password.Enabled {
		return common.Requires("password", "sign_in.password.enabled")
	}
	if err := originCheck(r); err != nil {
		return err
	}
	role, found, err := data.MembersRole(ctx, m.DB, userID)
	if err != nil {
		return err
	}
	if !found {
		return common.NotFound("Member")
	}
	if role.Rank() > c.Role.Rank() {
		return common.ErrNotYours
	}
	next, err := b.MustText("password", common.PasswordLongest)
	if err != nil {
		return err
	}
	if err := m.Limits.Hashing.Take(""); err != nil {
		return err
	}
	hash, err := common.HashPassword(next)
	if err != nil {
		return err
	}
	if err := data.UserSetPassword(ctx, m.DB, userID, "", hash); err != nil {
		return err
	}
	m.Hub.Settle(ctx)
	return common.Empty(w)
}

// withQuery is r asking q instead of its own query.
func withQuery(r *http.Request, q url.Values) *http.Request {
	o := *r
	u := *r.URL
	u.RawQuery = q.Encode()
	o.URL = &u
	return &o
}

// grant is giving a member a record, or taking it away, an Admin's to do for
// any member up to their own rank: an Admin does not narrow the Owner.
func (m *Members) grant(g grant) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		c, err := common.Require(ctx, m.DB, r, common.Admin)
		if err != nil {
			return err
		}
		if r.Method != http.MethodPost && r.Method != http.MethodDelete {
			return common.NotAllowed()
		}
		userID, id := target(r, c), r.PathValue("id")
		role, found, err := data.MembersRole(ctx, m.DB, userID)
		if err != nil {
			return err
		}
		if !found {
			return common.NotFound("Member")
		}
		if role.Rank() > c.Role.Rank() {
			return common.ErrNotYours
		}
		if r.Method == http.MethodDelete {
			there, err := data.GrantExists(ctx, m.DB, g.Grant, userID, id)
			if err != nil {
				return err
			}
			if !there {
				return common.NotFound(g.thing + " membership")
			}
			if err := data.GrantRemove(ctx, m.DB, g.Grant, userID, id); err != nil {
				return err
			}
			m.Hub.Settle(ctx)
			return common.Empty(w)
		}
		if err := common.Held(ctx, m.DB, g.Records, id, g.thing); err != nil {
			return err
		}
		if err := data.GrantAdd(ctx, m.DB, g.Grant, userID, id); err != nil {
			return err
		}
		row, err := data.GrantRead(ctx, m.DB, g.Grant, userID, id)
		if err != nil {
			return err
		}
		return common.JSON(w, http.StatusCreated, row)
	}
}
