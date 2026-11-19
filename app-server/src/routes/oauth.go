// Oauth: is /api/mcp/oauth: how an agent gets a token. Standard OAuth 2.1,
// registration included, so a client that has never been configured here can
// name itself and connect without anyone editing a list. This is the
// direction where the app server is the authorization server; single sign-on
// is the other, where it is the client asking a provider who somebody is.

package routes

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

const (
	codeLife  = 300
	tokenLife = 3600
	// clientLife is how long a registration is kept, in seconds: it is used
	// only while an app is being connected.
	clientLife = 600
)

// Oauth is /api/mcp/oauth.
type Oauth struct {
	DB     *sql.DB
	Hub    *common.Hub
	Limits *common.Limits
}

var oauthNoRoute = common.NotFound("Endpoint")

// Register adds the routes.
func (o *Oauth) Register(handle common.Handle) {
	post := func(h func(http.ResponseWriter, *http.Request) error) func(http.ResponseWriter, *http.Request) error {
		return func(w http.ResponseWriter, r *http.Request) error {
			if r.Method != http.MethodPost {
				return oauthNoRoute
			}
			return h(w, r)
		}
	}
	handle("/api/mcp/oauth/register", post(o.register))
	handle("/api/mcp/oauth/token", post(o.token))
	handle("/api/mcp/oauth/revoke", post(o.revoke))
	handle("/api/mcp/oauth/jwks", func(w http.ResponseWriter, r *http.Request) error {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			return common.NotAllowed()
		}
		return common.JSON(w, http.StatusOK, map[string]any{"keys": []any{}})
	})
	handle("/api/mcp/oauth/authorize", func(w http.ResponseWriter, r *http.Request) error {
		switch r.Method {
		case http.MethodGet:
			return o.consent(w, r)
		case http.MethodPost:
			return o.approve(w, r)
		}
		return oauthNoRoute
	})
}

// Discovery is what a client reads before it registers. The issuer and the
// resource are /api/mcp, and their metadata is only at the root addresses RFC
// 8414 and 9728 build for them: /.well-known/<name>/api/mcp. A refused call
// names the resource's (RFC 9728). A proxy in front lets /api/mcp and
// /.well-known through and can keep the rest behind its own sign-in.
// The address is built from the app server's own, so a person on a deployment of
// their own is not handed somebody else's app server.
func (o *Oauth) Discovery(w http.ResponseWriter, r *http.Request, what string) error {
	at := common.Reached(r)
	issuer := at + "/api/mcp"
	switch what {
	case "oauth-authorization-server", "openid-configuration":
		doc := map[string]any{
			"issuer":                                issuer,
			"authorization_endpoint":                issuer + "/oauth/authorize",
			"token_endpoint":                        issuer + "/oauth/token",
			"registration_endpoint":                 issuer + "/oauth/register",
			"revocation_endpoint":                   issuer + "/oauth/revoke",
			"scopes_supported":                      common.Scopes,
			"response_types_supported":              []string{"code"},
			"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
			"code_challenge_methods_supported":      []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"client_secret_post", "none"},
		}
		// A client that falls back to OpenID reads it only with the fields
		// OpenID Connect Discovery requires. No ID token is issued, so the
		// key set is empty.
		if what == "openid-configuration" {
			doc["jwks_uri"] = issuer + "/oauth/jwks"
			doc["subject_types_supported"] = []string{"public"}
			doc["id_token_signing_alg_values_supported"] = []string{"RS256"}
		}
		return common.JSON(w, http.StatusOK, doc)
	case "oauth-protected-resource":
		return common.JSON(w, http.StatusOK, map[string]any{
			"resource":                 issuer,
			"authorization_servers":    []string{issuer},
			"scopes_supported":         common.Scopes,
			"bearer_methods_supported": []string{"header"},
		})
	}
	return oauthNoRoute
}

// RootDiscovery is the root /.well-known addresses with /api/mcp inserted
// after the name, as RFC 8414 and 9728 build them for an issuer and a resource
// at /api/mcp.
func (o *Oauth) RootDiscovery(w http.ResponseWriter, r *http.Request) error {
	parts := common.From(r.Context()).Parts[1:]
	if len(parts) == 3 && parts[1] == "api" && parts[2] == "mcp" {
		return o.Discovery(w, r, parts[0])
	}
	return oauthNoRoute
}

// ResourceMetadata is where a client that was refused reads how to sign in.
func ResourceMetadata(r *http.Request) string {
	return common.Reached(r) + "/.well-known/oauth-protected-resource/api/mcp"
}

// resourceHere is nil when resource is the agent endpoint on this app server.
// Anything else is not something a token here is for.
func (o *Oauth) resourceHere(r *http.Request, resource string) error {
	if resource != common.Reached(r)+"/api/mcp" {
		return common.NotFound("resource")
	}
	return nil
}

type client struct {
	id, name, secret string
	redirects        []string
}

var redirectShape = regexp.MustCompile(`^https:|^http://(127\.0\.0\.1|localhost)`)

// register is a client that was never configured naming itself and its
// redirect URIs: at most ten, of at most 2 KB each. Anybody may register, so
// registering is limited per address.
func (o *Oauth) register(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c := common.From(ctx)
	if err := o.Limits.RegisterIP.Take(c.IP); err != nil {
		return err
	}
	b, err := common.ParseBody(c.Body)
	if err != nil {
		return err
	}
	raw, _ := b["redirect_uris"].([]any)
	if len(raw) > 10 {
		return common.Exceeds("redirect_uris", "10 entries")
	}
	refused := common.MustBe("redirect_uris", "https or loopback URLs")
	uris := make([]string, 0, len(raw))
	for _, v := range raw {
		u, ok := v.(string)
		if ok && len(u) > 2048 {
			return common.Exceeds("redirect_uris", "2 KB an entry")
		}
		parsed, err := url.Parse(u)
		if !ok || !redirectShape.MatchString(u) || err != nil || parsed.Host == "" {
			return refused
		}
		uris = append(uris, u)
	}
	if len(uris) == 0 {
		return refused
	}
	name, err := b.OptText("client_name", 120)
	if err != nil {
		return err
	}
	if name == "" && b["client_name"] == nil {
		name = "An agent"
	}
	id, secret := common.NewID("cli"), common.Secret(24)
	// Needed only while the app is being connected: afterwards the Session
	// carries the access. So it goes ten minutes after it is made, swept as
	// each new one arrives, and an app connecting again registers again.
	if err := data.OAuthSweepClients(ctx, o.DB, common.Now()-clientLife); err != nil {
		return err
	}
	stored, _ := json.Marshal(uris)
	if err := data.OAuthAddClient(ctx, o.DB, id, name, string(stored), secret); err != nil {
		return err
	}
	return common.JSON(w, http.StatusCreated, map[string]any{
		"client_id": id, "client_name": name, "redirect_uris": uris, "client_secret": secret, "token_endpoint_auth_method": "client_secret_post",
	})
}

// registered is whether a redirect is one the client registered. Exactly,
// except on the device's own loopback, where the port may differ: a native
// program listens on whatever port is free when it signs in (RFC 8252, 7.3).
// The scheme, the host and the path still have to be the same.
func registered(c *client, asked string) bool {
	if slices.Contains(c.redirects, asked) {
		return true
	}
	want, err := url.Parse(asked)
	if err != nil || want.Scheme != "http" {
		return false
	}
	if h := want.Hostname(); h != "127.0.0.1" && h != "localhost" && h != "::1" {
		return false
	}
	return slices.ContainsFunc(c.redirects, func(r string) bool {
		had, err := url.Parse(r)
		return err == nil && had.Scheme == want.Scheme && had.Hostname() == want.Hostname() && had.Path == want.Path
	})
}

// clientOf is a registered client, or nil: one past its ten minutes is gone
// whether or not the sweep has reached it yet.
func (o *Oauth) clientOf(r *http.Request, id string) (*client, error) {
	if id == "" {
		return nil, nil
	}
	row, err := data.OAuthClientByID(r.Context(), o.DB, id, common.Now()-clientLife)
	if row == nil || err != nil {
		return nil, err
	}
	c := client{id: row.ID, name: row.Name, secret: row.Secret}
	return &c, json.Unmarshal([]byte(row.Redirects), &c.redirects)
}

// pkce is PKCE, and only S256: a code taken on its way back to the client is
// worth nothing without the verifier that client alone holds. Asked for on
// the consent screen and again on the answer, which can be posted directly.
func pkce(v url.Values) error {
	if v.Get("code_challenge") == "" || v.Get("code_challenge_method") != "S256" {
		return common.ErrChallengeMethod
	}
	return nil
}

var scopeSeparator = regexp.MustCompile(`[\s,]+`)

// asked are the scopes a client asked for: devices:read when it names none.
func asked(v url.Values) ([]string, error) {
	raw := "devices:read"
	if v.Has("scope") {
		raw = v.Get("scope")
	}
	want := slices.DeleteFunc(scopeSeparator.Split(raw, -1), func(s string) bool { return s == "" })
	for _, s := range want {
		if !slices.Contains(common.Scopes, s) {
			return nil, common.Unknown("scope", s)
		}
	}
	return want, nil
}

// component is s escaped as JavaScript's encodeURIComponent would, for an
// address written into a query.
func component(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

// scopeWords are what each scope lets a client do, as the consent screen
// says it.
var scopeWords = map[string]string{
	"devices:read":    "See Devices",
	"devices:run":     "Use Devices",
	"settings:manage": "Manage settings",
}

// consent is the consent screen: which client is asking, and what for.
func (o *Oauth) consent(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	p := r.URL.Query()
	c, err := o.clientOf(r, p.Get("client_id"))
	if err != nil {
		return err
	}
	if c == nil {
		return common.NotFound("client_id")
	}
	redirect := p.Get("redirect_uri")
	if !registered(c, redirect) {
		return common.ErrRedirectURI
	}
	if err := pkce(p); err != nil {
		return err
	}
	scopes, err := asked(p)
	if err != nil {
		return err
	}
	// An agent's client names the endpoint it was given.
	resource := p.Get("resource")
	if resource != "" {
		if err := o.resourceHere(r, resource); err != nil {
			return err
		}
	}

	// Not signed in: send them to sign in and back to this consent screen,
	// rather than dead-ending the connector on an error it cannot act on.
	s, err := common.Person(ctx, o.DB, r)
	if errors.Is(err, common.ErrSignIn) {
		// The path is written out rather than read off the request, so a
		// doubled slash in front cannot make it another host's address.
		back := "/api/mcp/oauth/authorize"
		if r.URL.RawQuery != "" {
			back += "?" + r.URL.RawQuery
		}
		w.Header().Set("Location", common.Web+"/login?next="+component(back))
		w.WriteHeader(http.StatusFound)
		return nil
	}
	if err != nil {
		return err
	}
	frame, _, member, err := data.OAuthMember(ctx, o.DB, s.UserID)
	if err != nil {
		return err
	}
	if !member {
		return page(w, "Not connected", esc(common.ErrNotMember.Error()), http.StatusForbidden)
	}
	if out := frame.Outside(common.Now()); out != "" {
		return page(w, "Not connected", esc(common.AccountIs(out).Error()), http.StatusForbidden)
	}

	hidden := func(n, v string) string {
		return `<input type="hidden" name="` + n + `" value="` + esc(v) + `">`
	}
	fact := func(label, value string) string {
		return `<div class="r"><span class="m">` + label + `</span><span class="row right">` + value + `</span></div>`
	}
	words := make([]string, len(scopes))
	for i, s := range scopes {
		words[i] = scopeWords[s]
	}
	site := ""
	if u, err := url.Parse(redirect); err == nil {
		site = u.Host
	}
	resourceField := ""
	if resource != "" {
		resourceField = hidden("resource", resource)
	}
	return shell(w, "Connect "+c.name, `<form class="card" method="post" action="/api/mcp/oauth/authorize">
<h2>Connect `+esc(c.name)+`</h2>
<div class="rows">`+fact("Access", esc(strings.Join(words, ", ")))+fact("Site", esc(site))+`</div>
`+hidden("client_id", c.id)+hidden("redirect_uri", redirect)+hidden("scope", strings.Join(scopes, " "))+`
`+hidden("state", p.Get("state"))+hidden("code_challenge", p.Get("code_challenge"))+`
`+hidden("code_challenge_method", p.Get("code_challenge_method"))+resourceField+`
<button class="btn p wide" type="submit" name="decision" value="allow">Connect</button>
<button class="btn wide" type="submit" name="decision" value="deny">Cancel</button>
</form>`, http.StatusOK)
}

// approve is the person's answer, and where the Session is made.
func (o *Oauth) approve(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	call := common.From(ctx)
	if origin := r.Header.Get("Origin"); origin != "" && origin != common.Reached(r) {
		return common.ErrCrossOrigin
	}
	f, _ := url.ParseQuery(call.Body)
	c, err := o.clientOf(r, f.Get("client_id"))
	if err != nil {
		return err
	}
	redirect := f.Get("redirect_uri")
	if c == nil || !registered(c, redirect) {
		return common.ErrRedirectURI
	}
	if err := pkce(f); err != nil {
		return err
	}
	back, err := url.Parse(redirect)
	if err != nil {
		return common.ErrRedirectURI
	}
	query := back.Query()
	if f.Get("state") != "" {
		query.Set("state", f.Get("state"))
	}
	if f.Get("decision") != "allow" {
		query.Set("error", "access_denied")
		back.RawQuery = query.Encode()
		w.Header().Set("Location", back.String())
		w.WriteHeader(http.StatusFound)
		return nil
	}

	// Lent from the person's own Session, so an agent gets in only by a way in
	// that is taken. A browser with none signs in and comes back to this
	// screen.
	if resource := f.Get("resource"); resource != "" {
		if err := o.resourceHere(r, resource); err != nil {
			return err
		}
	}
	s, err := common.Person(ctx, o.DB, r)
	if errors.Is(err, common.ErrSignIn) {
		again := url.Values{"response_type": {"code"}}
		for _, k := range []string{"client_id", "redirect_uri", "scope", "state", "code_challenge", "code_challenge_method", "resource"} {
			if f.Get(k) != "" {
				again.Set(k, f.Get(k))
			}
		}
		w.Header().Set("Location", common.Web+"/login?next="+component("/api/mcp/oauth/authorize?"+again.Encode()))
		w.WriteHeader(http.StatusFound)
		return nil
	}
	if err != nil {
		return err
	}
	frame, signIn, member, err := data.OAuthMember(ctx, o.DB, s.UserID)
	if err != nil {
		return err
	}
	if !member || !common.Takes(signIn, s.Via) {
		return common.ErrNotMember
	}
	if out := frame.Outside(common.Now()); out != "" {
		return page(w, "Not connected", esc(common.AccountIs(out).Error()), http.StatusForbidden)
	}
	scopes, err := asked(f)
	if err != nil {
		return err
	}

	// The code rides on the Session it leads to, until it is exchanged.
	code := common.Secret(24)
	open := func(q common.Querier) (string, error) {
		id, _, err := common.SessionOpen(ctx, q, r, s.UserID, "agent", s.Via)
		return id, err
	}
	if err := data.OAuthOpenGrant(ctx, o.DB, open, data.OAuthGrant{
		ClientName: c.name, ClientID: c.id, Scopes: strings.Join(scopes, " "),
		CodeHash: common.SessionHash(code), Challenge: f.Get("code_challenge"), Redirect: redirect, Life: codeLife,
	}); err != nil {
		return err
	}
	call.Trailed = true
	query.Set("code", code)
	back.RawQuery = query.Encode()
	w.Header().Set("Location", back.String())
	w.WriteHeader(http.StatusFound)
	return nil
}

// token is exchange, and refresh.
func (o *Oauth) token(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	f, _ := url.ParseQuery(common.From(ctx).Body)

	switch f.Get("grant_type") {
	case "refresh_token":
		hash := common.SessionHash(f.Get("refresh_token"))
		held, err := data.OAuthRefreshSession(ctx, o.DB, hash)
		if err != nil {
			return err
		}
		if held == nil {
			return common.ExpiredOrUsed(http.StatusBadRequest, "refresh_token")
		}
		// A token outlives nothing it was issued for: a Session revoked or
		// run out is not renewed here, so the client signs in again.
		if held.Revoked || held.Expires <= common.Now() {
			return common.CredentialEnded("Session")
		}
		return o.issue(w, r, held.ID, hash)
	case "authorization_code":
	default:
		return common.MustBe("grant_type", common.OneOf("authorization_code", "refresh_token"))
	}

	hash := common.SessionHash(f.Get("code"))
	held, err := data.OAuthCodeSession(ctx, o.DB, hash)
	if err != nil {
		return err
	}
	if held == nil {
		return common.ExpiredOrUsed(http.StatusBadRequest, "Authorization code")
	}
	// Read once: a code answered twice is not a code. Cleared by the
	// statement that proves this request is the one that spent it.
	spent, err := data.OAuthSpendCode(ctx, o.DB, held.ID, hash)
	if err != nil {
		return err
	}
	if !spent || held.Expires <= common.Now() {
		return common.ExpiredOrUsed(http.StatusBadRequest, "Authorization code")
	}
	if held.ClientID != f.Get("client_id") || held.Redirect != f.Get("redirect_uri") {
		return common.DoesNotMatch("client_id", "the code's client")
	}
	sum := sha256.Sum256([]byte(f.Get("code_verifier")))
	if held.Challenge == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != held.Challenge {
		return common.DoesNotMatch("code_verifier", "code_challenge")
	}
	return o.issue(w, r, held.ID, "")
}

// issue is a new pair for the Session, replacing the one before: an agent
// holds one pair at a time. On a refresh, only the request still holding the
// old refresh token gets the new pair.
func (o *Oauth) issue(w http.ResponseWriter, r *http.Request, sessionID, spending string) error {
	ctx := r.Context()
	accessToken, refresh := common.Secret(32), common.Secret(32)
	set, err := data.OAuthSetTokens(ctx, o.DB, sessionID, common.SessionHash(accessToken), common.SessionHash(refresh), common.Now()+tokenLife, spending)
	if err != nil {
		return err
	}
	if !set {
		return common.ExpiredOrUsed(http.StatusBadRequest, "refresh_token")
	}
	scopes, err := data.OAuthScopes(ctx, o.DB, sessionID)
	if err != nil {
		return err
	}
	return common.JSON(w, http.StatusOK, map[string]any{
		"access_token": accessToken, "refresh_token": refresh, "token_type": "Bearer", "expires_in": tokenLife, "scope": scopes,
	})
}

// revoke is a client giving its sign-in up (RFC 7009). Either of its tokens
// names the Session, and the Session is what ends, so the other token stops
// with it. Only a client's tokens: an API key is ended where it was made.
// Answered 200 whatever was sent, as the RFC asks, so a token that names
// nothing tells the caller nothing.
func (o *Oauth) revoke(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	f, _ := url.ParseQuery(common.From(ctx).Body)
	if t := f.Get("token"); t != "" {
		hash := common.SessionHash(t)
		id, found, err := data.OAuthLiveSession(ctx, o.DB, hash)
		if err != nil {
			return err
		}
		if found {
			if err := data.OAuthEndSession(ctx, o.DB, id); err != nil {
				return err
			}
			o.Hub.Settle(ctx)
		}
	}
	w.WriteHeader(http.StatusOK)
	return nil
}

// page is a page for the person at the consent screen, saying one thing.
func page(w http.ResponseWriter, title, said string, status int) error {
	return shell(w, title, `<div class="card"><h2>`+esc(title)+`</h2><p class="hint">`+said+`</p></div>`, status)
}

const (
	mark = `<svg viewBox="0 0 24 24" fill="none"><rect x="1.5" y="1.5" width="21" height="21" rx="5.5" stroke-width="1.6"/><path d="M7.4 8.2L12 16.2L16.6 8.2" stroke-width="2.1"/></svg>`
	icon = `data:image/svg+xml,<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="%234cc2ff"><rect x="1.5" y="1.5" width="21" height="21" rx="5.5" stroke-width="1.6"/><path d="M7.4 8.2L12 16.2L16.6 8.2" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round"/></svg>`
)

// shell is the consent screen's pages, drawn as the sign-in page is: the
// mark, then one card, in the web app's own stylesheet.
func shell(w http.ResponseWriter, title, body string, status int) error {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, err := fmt.Fprintf(w, `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>%s — ViewScale</title>
<link rel="icon" href='%s'>
<link rel="stylesheet" href="/web/css/common.css">
</head>
<body>
<div class="pub">
  <div class="brand">%s<span>ViewScale</span></div>
  %s
</div>
</body>
</html>`, esc(title), icon, mark, body)
	return err
}

// esc is text as HTML: & < > and the double quote, in attributes too.
func esc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}
