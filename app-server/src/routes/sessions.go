// Connections: is /api/sessions: who is signed in, which the web app calls
// Connections. A POST there is signing in.

package routes

import (
	"database/sql"
	"net/http"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// Connections is the Connections.
type Connections struct {
	DB  *sql.DB
	Hub *common.Hub
	// SignIn is what a POST goes to.
	SignIn answerer
}

// Register adds the routes.
func (c *Connections) Register(handle common.Handle) {
	handle("/api/sessions", c.sessions)
	handle("/api/sessions/current", c.current)
	handle("/api/sessions/{id}", c.revoke)
}

func (c *Connections) sessions(w http.ResponseWriter, r *http.Request) error {
	switch r.Method {
	case http.MethodGet:
		return c.list(w, r)
	case http.MethodPost:
		// A body naming a kind makes an API key; any other is signing in.
		body := common.From(r.Context()).Body
		if b, err := common.ParseObject(body); err == nil && b.Has("kind") {
			b, err := common.ParseBody(body, "kind", "name")
			if err != nil {
				return err
			}
			return c.key(w, r, b)
		}
		return c.SignIn(w, r)
	}
	return common.NotAllowed()
}

// keyLife is ten years: a key ends when somebody revokes it, not on a date.
const keyLife = 10 * 365 * 86400

// key is { kind: "api_key", name }: a key for a program that calls this API,
// such as a ticket system, a script or an automation. It is a Session that
// acts as the member who made it, their role and their Segments, until it is
// revoked, and is listed and revoked as any Connection is. Each member makes
// their own, whatever their role, from a browser: a key or an agent's token
// never makes another, so one that is stolen cannot outlast itself. The key is
// answered once, here; only its hash is kept.
func (c *Connections) key(w http.ResponseWriter, r *http.Request, b common.Body) error {
	ctx := r.Context()
	caller, err := common.Require(ctx, c.DB, r, common.Limited)
	if err != nil {
		return err
	}
	if caller.Token != nil || caller.Session.Kind != "person" {
		return common.Requires("API keys", "a browser Session")
	}
	if b["kind"] != "api_key" {
		return common.MustBe("kind", "api_key")
	}
	name, err := b.MustText("name", 120)
	if err != nil {
		return err
	}
	key := "vsk_" + common.Secret(32)
	made := common.NewID("ses")
	now := common.Now()
	if err := data.SessionKeyAdd(ctx, c.DB, data.SessionKey{ID: made, UserID: caller.UserID, Via: caller.Session.Via,
		Hash: common.SessionHash(key), Name: name, Scopes: strings.Join(common.Scopes, " "), Now: now, Expires: now + keyLife}); err != nil {
		return err
	}
	return common.JSON(w, http.StatusCreated, struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Key  string `json:"key"`
	}{made, name, key})
}

// list is the Connections, every role's to read as far as it may: every
// member's for an admin and the owner, and your own for anybody else.
// ?user_id= narrows it as any column does, me being your own.
func (c *Connections) list(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	caller, err := common.Require(ctx, c.DB, r, common.Limited)
	if err != nil {
		return err
	}
	if err := common.SweepSessions(ctx, c.DB, caller.Settings.RetentionDays); err != nil {
		return err
	}
	return common.ListAnswer(ctx, w, r, c.DB, data.SessionList(common.ViewerOf(caller), caller.Role.Rank() < common.Admin.Rank()))
}

// current is signing this browser out: its Session ends, and no others: another
// browser, an agent and an API key carry on.
func (c *Connections) current(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if _, err := common.Person(ctx, c.DB, r); err != nil {
		return err
	}
	if r.Method != http.MethodDelete {
		return common.NotAllowed()
	}
	hash, err := common.Hash(r)
	if err != nil {
		return err
	}
	if err := data.UserEndBrowserSession(ctx, c.DB, hash); err != nil {
		return err
	}
	c.Hub.Settle(ctx)
	w.Header().Add("Set-Cookie", common.ClearCookie(common.CookieName))
	return common.Empty(w)
}

// revoke ends one. A Limited member revokes their own too: it is their
// account.
func (c *Connections) revoke(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodDelete {
		return common.NotAllowed()
	}
	ctx := r.Context()
	caller, err := common.Require(ctx, c.DB, r, common.Limited)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	owner, role, found, err := data.SessionOwner(ctx, c.DB, id)
	if err != nil {
		return err
	}
	if !found {
		return common.NotFound("Session")
	}
	// Your own, or, for an admin or the owner, anybody's but the owner's.
	// Nobody but the owner signs out the owner: a rogue admin could
	// otherwise keep the owner signed out for good.
	if owner != caller.UserID {
		if caller.Role.Rank() < common.Admin.Rank() {
			return common.ErrNotYours
		}
		if role == string(common.Owner) {
			return common.ErrNotYours
		}
	}
	if err := data.SessionEnd(ctx, c.DB, id); err != nil {
		return err
	}
	c.Hub.Settle(ctx)
	return common.Empty(w)
}
