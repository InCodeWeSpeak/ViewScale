// Guests: is /api/guests: everything a guest calls, by their invite. A guest
// link's secret is traded for a guest Connection at join; with it, the guest
// reads their invite and its Device, and opens a channel to that one Device.
// A guest's Connection is refused everywhere else in /api: Require never
// reads it.

package routes

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// Guests is a guest's routes.
type Guests struct {
	DB      *sql.DB
	Hub     *common.Hub
	Limits  *common.Limits
	Connect *Connect
}

// Register adds the routes.
func (g *Guests) Register(handle common.Handle) {
	handle("GET /api/guests/{invite}", g.read)
	handle("POST /api/guests/{invite}/join", g.join)
	handle("GET /api/guests/{invite}/connect", g.channel)
}

// guest is the guest Connection r carries, when it is the path's invite's.
// Any other invite is not there to them.
func (g *Guests) guest(r *http.Request) (*common.Guest, error) {
	guest, err := common.RequireGuest(r.Context(), g.DB, r)
	if err != nil {
		return nil, err
	}
	if guest.InviteID != r.PathValue("invite") {
		return nil, common.NotFound("Invite")
	}
	return guest, nil
}

// read is the guest's invite and its Device, as join answers them.
func (g *Guests) read(w http.ResponseWriter, r *http.Request) error {
	if err := common.Known(r.URL); err != nil {
		return err
	}
	guest, err := g.guest(r)
	if err != nil {
		return err
	}
	return g.drawn(w, r, guest.InviteID, guest.DeviceID, guest.Name)
}

// channel is a guest's one channel to their invite's Device, opened on their
// Connection whatever member's sign-in the same browser holds, read without
// reach: a guest has no membership to reach anything with. An ended invite is
// refused before anything is opened. A guest is the name they were invited
// under, said to be a guest, with no address, and their invite stands in for
// an account.
func (g *Guests) channel(w http.ResponseWriter, r *http.Request) error {
	viewerKey, err := channelAsked(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	guest, err := g.guest(r)
	if err != nil {
		return err
	}
	m, err := data.GuestConnectDevice(ctx, g.DB, guest.DeviceID)
	if err == nil && m == nil {
		err = common.NotFound("Device")
	}
	if err == nil {
		common.From(ctx).DeviceID = guest.DeviceID
	}
	return g.Connect.open(w, r, m, err, "browser", viewerKey, func(open *common.Open) {
		open.UserID, open.Session, open.Who = guest.InviteID, guest.SessionID, guest.Name+" (guest)"
	})
}

// join is a guest link's secret, exchanged for a guest Connection, once: the
// link is /guests/<device>/<invite>/<token>, and its page hands the token
// here.
// The first browser to open it claims it; opened again there while the
// invite is open, its Connection is the one it already has, and opened
// anywhere else it is 410. The Connection ends with the invite, and reaches
// the Connect channel of that one Device and nothing else. The answer is what
// the guest's Connect page draws. The token is withheld from the trail by
// name. A guest is a person to the Device.
func (g *Guests) join(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c := common.From(ctx)
	// Another site cannot hand this browser a Connection of its choosing, as
	// it cannot sign it in.
	if o := r.Header.Get("Origin"); o != "" && o != common.Reached(r) {
		return common.ErrCrossOrigin
	}
	// The join check's limiter, counted apart: guessing at join codes does
	// not use up an address's guest links, nor the other way round.
	if err := g.Limits.JoinIP.Take("guest:" + common.Network(c.IP)); err != nil {
		return err
	}
	b, err := common.ParseBody(c.Body, "token")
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
	inv, err := data.GuestInviteOf(ctx, g.DB, common.SessionHash(token))
	if err != nil {
		return err
	}
	if inv == nil || inv.ID != r.PathValue("invite") {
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
			id, err := data.GuestSessionID(ctx, g.DB, common.SessionHash(v), inv.ID, common.Now())
			if err != nil {
				return err
			}
			if id != "" {
				c.SessionID = id
				return g.drawn(w, r, inv.ID, inv.DeviceID, inv.Name)
			}
		}
	}
	// Claimed in the same statement that checks it, so two openings at once
	// cannot both have it.
	claimed, err := data.GuestInviteClaim(ctx, g.DB, inv.ID, common.Now())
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
	if err := data.GuestSessionCreate(ctx, g.DB, data.GuestSessionNew{
		ID: id, TokenHash: common.SessionHash(held), IP: c.IP, UserAgent: agent,
		CreatedAt: now, ExpiresAt: now + common.Days*86400, InviteID: inv.ID,
	}); err != nil {
		return err
	}
	c.SessionID = id
	w.Header().Add("Set-Cookie", common.GuestCookie(held))
	return g.drawn(w, r, inv.ID, inv.DeviceID, inv.Name)
}

// drawn is what a guest's Connect page draws itself with: the guest's name and
// invite, the Device as the guest reads it, and the person levels of its
// Policy, which are a guest's.
func (g *Guests) drawn(w http.ResponseWriter, r *http.Request, inviteID, deviceID, name string) error {
	ctx := r.Context()
	m, policy, err := guestDevice(ctx, g.DB, deviceID)
	if err != nil {
		return err
	}
	if m == nil {
		return common.ExpiredOrUsed(http.StatusGone, "Invite")
	}
	m.Set("policy", policy)
	return common.JSON(w, http.StatusOK, map[string]any{
		"invite": map[string]string{"id": inviteID, "name": name},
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
