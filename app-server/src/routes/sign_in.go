// Auth: is signing in: a password, then whatever 2FA asks, or single sign-on
// or an identity-aware proxy, which skip 2FA because the provider handles it.
// Nothing is signed in until the last step: no Session and no cookie exist
// before it, and between steps the browser holds a step token and nothing
// else.

package routes

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// Auth is signing in.
type Auth struct {
	DB     *sql.DB
	Cfg    common.Config
	Limits *common.Limits
	Mail   common.MailSender
	Log    *slog.Logger
}

// Register adds the routes. A method a route does not take is no route.
func (a *Auth) Register(handle common.Handle) {
	handle("/api/sign-in", routesOnly("GET", a.providers))
	handle("/api/sign-in/sso", routesOnly("GET", a.startOIDC))
	handle("/api/sign-in/sso/callback", routesOnly("GET", a.callback))
	handle("/api/sign-in/iap", routesOnly("POST", a.withIAP))
}

// newSession is a POST to /api/sessions: a password, or, with step set, what
// the sign-in that password started asks for next. A body that cannot be read
// goes to the password, which refuses it.
func (a *Auth) newSession(w http.ResponseWriter, r *http.Request) error {
	body := common.From(r.Context()).Body
	if b, err := common.ParseObject(body); err == nil && b.Has("step") {
		b, err := common.ParseBody(body, "step", "factor", "code")
		if err != nil {
			return err
		}
		return a.nextStep(w, r, b)
	}
	return a.withPassword(w, r)
}

var authNoRoute = common.NotFound("Endpoint")

func routesOnly(method string, h func(http.ResponseWriter, *http.Request) error) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		if r.Method != method {
			return authNoRoute
		}
		return h(w, r)
	}
}

// declined is the one answer to a sign-in that is not proven, whatever the
// reason, so no address can be told apart by why it was refused.
var declined = common.ErrDeclined

// decline is declined, with the real reason in the app server's log alone:
// who, by address where it is known, and why.
func (a *Auth) decline(reason, address string) error {
	a.Log.Info("sign-in declined", "reason", reason, "email", address)
	return declined
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// withPassword is the first step, the only one that says who this is. A wrong
// password and an unknown address are the one refusal, and take the same time.
func (a *Auth) withPassword(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c := common.From(ctx)
	if err := a.originCheck(r); err != nil {
		return err
	}
	b, err := common.ParseBody(c.Body, "email", "password")
	if err != nil {
		return err
	}
	// What was typed never reaches the trail.
	c.Body = ""
	address, err := b.MustText("email", 200)
	if err != nil {
		return err
	}
	address = strings.ToLower(address)
	password, err := b.MustText("password", common.PasswordLongest)
	if err != nil {
		return err
	}
	if err := a.Limits.CodeIP.Take(common.Network(c.IP)); err != nil {
		return err
	}
	if err := a.Limits.CodeEmail.Take(address); err != nil {
		return err
	}
	if err := a.Limits.Hashing.Take(""); err != nil {
		return err
	}
	if err := common.SweepSignIn(ctx, a.DB); err != nil {
		return err
	}
	stored, err := data.SignInPasswordHash(ctx, a.DB, address)
	if err != nil {
		return err
	}
	userID, found, err := data.SignInUserID(ctx, a.DB, address)
	if err != nil {
		return err
	}
	if !common.PasswordMatches(stored, password) {
		switch {
		case !found:
			return a.decline("unknown address", address)
		case stored == "":
			return a.decline("no password set", address)
		}
		return a.decline("wrong password", address)
	}
	if !found {
		return a.decline("unknown address", address)
	}
	// Refused now rather than after a code: nobody is sent one for a sign-in
	// that cannot land.
	if err := a.admit(ctx, userID, "password"); err != nil {
		return err
	}
	f, err := data.TwoFactorOf(ctx, a.DB, userID)
	if err != nil {
		return err
	}
	next := stepFor(f)
	if next == stepDone {
		return a.landing(w, r, userID, "password", false)
	}
	token := common.Secret(32)
	if err := data.SignInSetStep(ctx, a.DB, userID, hash(token), common.Now()+stepLife); err != nil {
		return err
	}
	return a.ask(w, r, f, token, next)
}

// ---------------------------------------------------------------- The steps

// What a sign-in asks for after its password, as the page is told.
const (
	stepTOTP  = "totp"
	stepEmail = "email"
	stepSetup = "setup"
	stepDone  = ""
)

const (
	// stepLife is how long a step token lasts, and an emailed code, in seconds.
	stepLife = 600
	// codeTries is how many tries one step gets, right or wrong, before it is
	// spent, whichever code they were at.
	codeTries = 5
)

// stepFor is the one place the order is written, from the settings' one
// method: TOTP, set up first by whoever has none; an emailed code; or nothing.
// It is asked again at each step, so a browser cannot walk to one this person
// is not at.
func stepFor(f *data.TwoFactor) string {
	switch f.Required {
	case common.TwoFactorTOTP:
		if f.Secret != "" {
			return stepTOTP
		}
		return stepSetup
	case common.TwoFactorEmail:
		return stepEmail
	}
	return stepDone
}

// stepAnswer is a sign-in that has not ended: the token to come back with, and
// what to come back with beside it; Secret and QR are a setup's.
type stepAnswer struct {
	Step   string `json:"step"`
	Next   string `json:"next"`
	Secret string `json:"secret,omitempty"`
	QR     string `json:"qr,omitempty"`
}

// ask answers with step next, doing what asking for it takes.
func (a *Auth) ask(w http.ResponseWriter, r *http.Request, f *data.TwoFactor, token, next string) error {
	ans := stepAnswer{Step: token, Next: next}
	switch next {
	case stepEmail:
		if err := a.sendCode(r, f); err != nil {
			return err
		}
	case stepSetup:
		setup, err := beginTOTP(r.Context(), a.DB, a.Cfg.SealKey, f)
		if err != nil {
			return err
		}
		ans.Secret, ans.QR = setup.Secret, setup.QR
	}
	return common.JSON(w, http.StatusOK, ans)
}

// nextStep is every step after the password: a code, or factor email at the
// email step, which sends another. The token is the only proof of the password, so it
// is what everything here hangs on, and a Session is only opened at the end.
func (a *Auth) nextStep(w http.ResponseWriter, r *http.Request, b common.Body) error {
	ctx := r.Context()
	c := common.From(ctx)
	if err := a.originCheck(r); err != nil {
		return err
	}
	c.Body = ""
	token, err := b.MustText("step", 100)
	if err != nil {
		return err
	}
	if err := a.Limits.CodeIP.Take(common.Network(c.IP)); err != nil {
		return err
	}
	stepHash := hash(token)
	f, err := data.SignInStepOf(ctx, a.DB, stepHash, common.Now())
	if err != nil {
		return err
	}
	if f == nil {
		return a.decline("step unknown or expired", "")
	}
	if err := a.Limits.CodeEmail.Take(f.Address); err != nil {
		return err
	}
	if err := a.admit(ctx, f.UserID, "password"); err != nil {
		return err
	}
	at := stepFor(f)
	// Nothing is asked of them any longer: 2FA was reset or turned off while
	// this step was open.
	if at == stepDone {
		return a.finish(w, r, f, stepHash)
	}
	factor, err := b.OptText("factor", 20)
	if err != nil {
		return err
	}
	if factor != "" {
		return a.takeFactor(w, r, f, token, at, factor)
	}
	typed, err := b.MustText("code", 40)
	if err != nil {
		return err
	}
	counted, err := data.SignInCountTry(ctx, a.DB, stepHash, common.Now(), codeTries)
	if err != nil {
		return err
	}
	if !counted {
		return a.decline("step out of tries", f.Address)
	}
	proved, err := a.proves(ctx, f, at, nonDigits.ReplaceAllString(typed, ""))
	if err != nil {
		return err
	}
	if !proved {
		// The last wrong try spends the step: the password has to be given again.
		if err := data.SignInExpireStep(ctx, a.DB, stepHash, codeTries); err != nil {
			return err
		}
		return a.decline("wrong "+at+" code", f.Address)
	}
	return a.finish(w, r, f, stepHash)
}

// Only the digits count: a code is written 123-456, and pasted with spaces.
var nonDigits = regexp.MustCompile(`\D`)

// takeFactor is another emailed code at the email step, which replaces the one
// before. Anything else is declined.
func (a *Auth) takeFactor(w http.ResponseWriter, r *http.Request, f *data.TwoFactor, token, at, factor string) error {
	if factor == stepEmail && at == stepEmail {
		return a.ask(w, r, f, token, stepEmail)
	}
	return a.decline("factor "+factor+" not offered at "+at, f.Address)
}

// proves is whether code is what this person's step takes, spending what it
// proves: their TOTP, the TOTP being set up, or the emailed code.
func (a *Auth) proves(ctx context.Context, f *data.TwoFactor, at, code string) (bool, error) {
	now := common.Now()
	if at == stepEmail {
		return data.SignInSpendCode(ctx, a.DB, f.UserID, codeHash(f.Address, code), now)
	}
	if f.Secret != "" {
		plain, err := common.Unseal(a.Cfg.SealKey, f.Secret)
		if err != nil {
			return false, err
		}
		if step, ok := common.TOTPMatch(plain, code, now, f.Used); ok {
			return data.UserUseTOTP(ctx, a.DB, f.UserID, step)
		}
	} else if f.Pending != "" {
		plain, err := common.Unseal(a.Cfg.SealKey, f.Pending)
		if err != nil {
			return false, err
		}
		if step, ok := common.TOTPMatch(plain, code, now, 0); ok {
			return data.UserSaveTOTP(ctx, a.DB, f.UserID, f.Pending, step)
		}
	}
	return false, nil
}

// finish is the last step: the token spent, and only then a Session.
func (a *Auth) finish(w http.ResponseWriter, r *http.Request, f *data.TwoFactor, stepHash string) error {
	ended, err := data.SignInEndStep(r.Context(), a.DB, stepHash)
	if err != nil {
		return err
	}
	if !ended {
		return a.decline("step already used", f.Address)
	}
	return a.landing(w, r, f.UserID, "password", false)
}

// codeHash is a code hashed with the address it was sent to, so it opens that
// account and no other.
func codeHash(address, code string) string { return hash(address + ":" + code) }

// sendCode emails a code. Six digits, written 123-456 so a person reads it in
// two halves. One live code per person: asking again replaces the one before.
func (a *Auth) sendCode(r *http.Request, f *data.TwoFactor) error {
	ctx := r.Context()
	// The address counted only once the caller is, so one caller sending a new
	// address each time is stopped at its own limit.
	if err := a.Limits.LinkIP.Take(common.Network(common.From(ctx).IP)); err != nil {
		return err
	}
	if err := a.Limits.LinkEmail.Take(f.Address); err != nil {
		return err
	}
	code := common.Digits(6)
	if err := data.SignInSetCode(ctx, a.DB, f.UserID, codeHash(f.Address, code), common.Now()+stepLife); err != nil {
		return err
	}
	body := fmt.Sprintf("Your code is %s-%s.\n\nIt lasts ten minutes and works once.\n", code[:3], code[3:])
	// Sent without the answer waiting: a mail server takes seconds. Through
	// the mail setting as it is when the code goes.
	go func(ctx context.Context) {
		through, err := common.MailOpened(ctx, a.DB, a.Cfg.SealKey)
		if err == nil {
			err = a.Mail.Send(ctx, through, f.Address, "Your ViewScale sign-in code", body)
		}
		if err != nil {
			// Not the caller's to act on, but the log says why.
			a.Log.Error("mail not sent", "err", err)
		}
	}(context.WithoutCancel(ctx))
	return nil
}

// originCheck refuses a POST another site sent. A request with no Origin is
// no browser's form, and there is nothing to forge.
func (a *Auth) originCheck(r *http.Request) error {
	if o := r.Header.Get("Origin"); o != "" && o != common.Reached(r) {
		return common.ErrCrossOrigin
	}
	return nil
}

// --------------------------------------------------------- Where they land

// admit is whether userID may land by a way in: a member who is not disabled,
// by a way in that is taken. A member outside their frame opens no Session, and
// the refusal says when it ended or when it starts.
func (a *Auth) admit(ctx context.Context, userID, via string) error {
	s, err := data.SignInMember(ctx, a.DB, userID)
	if err != nil {
		return err
	}
	// What the person is told stands as it is; the log says which it was,
	// and who, by address and name.
	refused := func(reason string, err error) error {
		address, name, _ := data.SignInPerson(ctx, a.DB, userID)
		a.Log.Info("sign-in declined", "reason", reason, "email", address, "name", name, "via", via)
		return err
	}
	if s == nil {
		return refused("disabled, or no member", common.ErrNotMember)
	}
	if !common.Takes(s.SignIn, via) {
		return refused("way in not taken", common.AccountIs("not allowed to sign in by "+via))
	}
	if out := s.Frame.Outside(common.Now()); out != "" {
		return refused("outside time frame", common.AccountIs(out))
	}
	return nil
}

// landing opens a Session for userID, once admit says so.
func (a *Auth) landing(w http.ResponseWriter, r *http.Request, userID, via string, redirect bool) error {
	ctx := r.Context()
	if err := a.admit(ctx, userID, via); err != nil {
		return err
	}
	id, token, err := common.SessionOpen(ctx, a.DB, r, userID, "person", via)
	if err != nil {
		return err
	}
	if err := data.SignInMarkLogin(ctx, a.DB, userID, common.Now()); err != nil {
		return err
	}
	// The sign-in is on the trail as the person it signed in.
	address, name, err := data.SignInPerson(ctx, a.DB, userID)
	if err != nil {
		return err
	}
	c := common.From(ctx)
	c.Trailed, c.SessionID, c.ActorType, c.ActorEmail, c.ActorName = true, id, "user", address, name
	if c.ActorName == "" {
		c.ActorName = address
	}

	w.Header().Add("Set-Cookie", common.Cookie(token))
	if redirect {
		w.Header().Set("Location", common.Reached(r)+"/")
		w.WriteHeader(http.StatusFound)
		return nil
	}
	return common.JSON(w, http.StatusOK, struct {
		SessionID string `json:"session_id"`
	}{id})
}

// providers is what the sign-in page should draw. Public, and never asked
// with an address: the answer is the same for every address, so none can be
// told apart by it.
func (a *Auth) providers(w http.ResponseWriter, r *http.Request) error {
	if err := common.Known(r.URL); err != nil {
		return err
	}
	s, err := data.ProviderSettingsOf(r.Context(), a.DB)
	if err != nil {
		return err
	}
	return common.JSON(w, http.StatusOK, struct {
		Password bool `json:"password"`
		SSO      bool `json:"sso"`
		IAP      bool `json:"iap"`
	}{
		Password: common.Takes(s.SignIn, common.SignInPassword),
		SSO:      common.Takes(s.SignIn, common.SignInSSO) && s.Issuer != "" && s.Client != "",
		IAP:      common.Takes(s.SignIn, common.SignInIAP) && s.IAP.Configured(),
	})
}

// withIAP is a POST: the identity-aware proxy in front of the app server
// vouching for whoever sent it, by the JWT it signed and put in the header
// the settings name, as Cloudflare Access puts Cf-Access-Jwt-Assertion and
// Google IAP x-goog-iap-jwt-assertion on every request. As with single
// sign-on, the person has to be a member already, and 2FA is the proxy's.
func (a *Auth) withIAP(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if err := a.originCheck(r); err != nil {
		return err
	}
	// The keys may be fetched for whoever asks: counted.
	if err := a.Limits.LinkIP.Take(common.Network(common.From(ctx).IP)); err != nil {
		return err
	}
	s, err := data.ProviderSettingsOf(ctx, a.DB)
	if err != nil {
		return err
	}
	iap := s.IAP
	if !common.Takes(s.SignIn, common.SignInIAP) || !iap.Configured() {
		return common.NotFound("Sign-in provider")
	}
	token := strings.TrimSpace(r.Header.Get(iap.Header))
	if token == "" {
		return common.Failed(http.StatusUnauthorized, "IAP", iap.Header+" header missing")
	}
	cl, err := common.VerifyJWT(ctx, common.Outbound(), token,
		common.JWTWant{KeysURL: iap.KeysURL, Issuer: iap.Issuer, Audience: iap.Audience}, time.Now())
	if err != nil {
		return common.Failed(http.StatusUnauthorized, "IAP", err.Error())
	}
	address, _ := cl[iap.EmailClaim].(string)
	address = strings.ToLower(strings.TrimSpace(address))
	if address == "" {
		return common.Failed(http.StatusUnauthorized, "IAP", "token has no "+iap.EmailClaim+" claim")
	}
	if err := common.SweepSignIn(ctx, a.DB); err != nil {
		return err
	}
	// Known by the proxy's own id for the person, or by the address where it
	// gives none.
	sub, _ := cl["sub"].(string)
	if sub == "" {
		sub = address
	}
	userID, err := a.member(ctx, iap.Issuer+"|"+sub, address)
	if err != nil {
		return err
	}
	return a.landing(w, r, userID, common.SignInIAP, false)
}

// provider is where single sign-on sends a person and where its tokens come
// from.
type routesProvider struct {
	authorize, token, id, secret string
	// issuer is what its tokens have to say they are.
	issuer string
}

// providerOf is the way in named: sso is the OpenID Connect provider in the
// settings, with the client registered there, and the only one there is. nil
// when it is not offered.
func (a *Auth) providerOf(ctx context.Context, name string) (*routesProvider, error) {
	if name != "sso" {
		return nil, nil
	}
	sso, err := data.ProviderSettingsOf(ctx, a.DB)
	if err != nil {
		return nil, err
	}
	if sso.Issuer == "" || sso.Client == "" || !common.Takes(sso.SignIn, "sso") {
		return nil, nil
	}
	d, err := common.Discover(ctx, common.Outbound(), sso.Issuer)
	if err != nil {
		return nil, err
	}
	p := &routesProvider{authorize: d.AuthorizationEndpoint, token: d.TokenEndpoint, id: sso.Client, issuer: d.Issuer}
	if sso.Sealed != "" {
		if p.secret, err = common.Unseal(a.Cfg.SealKey, sso.Sealed); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// startOIDC sends a person to the provider named.
func (a *Auth) startOIDC(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	name := "sso"
	// The single sign-on provider is fetched for whoever asks: counted.
	if name == "sso" {
		if err := a.Limits.LinkIP.Take(common.Network(common.From(ctx).IP)); err != nil {
			return err
		}
	}
	p, err := a.providerOf(ctx, name)
	if err != nil {
		return err
	}
	if p == nil {
		return common.NotFound("Sign-in provider")
	}
	state := common.Secret(16)
	// PKCE beside the client secret, and in place of one for a client that
	// has none.
	verifier := common.Secret(32)
	u, err := url.Parse(p.authorize)
	if err != nil {
		return err
	}
	q := u.Query()
	q.Set("client_id", p.id)
	q.Set("redirect_uri", a.callbackURL(r))
	q.Set("response_type", "code")
	q.Set("scope", "openid email profile")
	q.Set("state", state)
	q.Set("code_challenge", hash(verifier))
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	// The anti-forgery value and the verifier, in their own short-lived
	// cookie.
	w.Header().Set("Location", u.String())
	w.Header().Set("Set-Cookie", "vs_oidc="+url.PathEscape(name+":"+state+":"+verifier)+"; Path=/api/sign-in/sso; HttpOnly; Secure; SameSite=Lax; Max-Age=600")
	w.WriteHeader(http.StatusFound)
	return nil
}

func (a *Auth) callbackURL(r *http.Request) string {
	return common.Reached(r) + "/api/sign-in/sso/callback"
}

// claims are what an ID token says.
type claims struct {
	Iss           string `json:"iss"`
	Aud           any    `json:"aud"`
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"`
}

func (c claims) audiences() []string {
	switch v := c.Aud.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, a := range v {
			if s, ok := a.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

var unverifiable = common.Failed(http.StatusBadRequest, "Sign-in", "state could not be verified")

func (a *Auth) callback(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	kept := ""
	if c, err := r.Cookie("vs_oidc"); err == nil {
		kept, _ = url.PathUnescape(c.Value)
	}
	held := strings.Split(kept, ":")
	for len(held) < 3 {
		held = append(held, "")
	}
	name, state, verifier := held[0], held[1], held[2]
	if state == "" || r.URL.Query().Get("state") != state {
		return unverifiable
	}
	if name == "sso" {
		if err := a.Limits.LinkIP.Take(common.Network(common.From(ctx).IP)); err != nil {
			return err
		}
	}
	p, err := a.providerOf(ctx, name)
	if err != nil {
		return err
	}
	if p == nil {
		return unverifiable
	}
	if err := common.SweepSignIn(ctx, a.DB); err != nil {
		return err
	}

	form := url.Values{
		"code":          {r.URL.Query().Get("code")},
		"client_id":     {p.id},
		"redirect_uri":  {a.callbackURL(r)},
		"grant_type":    {"authorization_code"},
		"code_verifier": {verifier},
	}
	if p.secret != "" {
		form.Set("client_secret", p.secret)
	}
	ans, err := common.Outbound().PostForm(ctx, p.token, form)
	if err != nil {
		return common.NoResponse("Sign-in provider")
	}
	idToken, _ := ans.Data["id_token"].(string)
	if !ans.OK || idToken == "" {
		return common.Refused(http.StatusUnauthorized, "Sign-in provider", "")
	}

	// The claims are read from a token this app server just fetched over TLS from
	// the provider's own endpoint, against a code only it was given.
	var cl claims
	parts := strings.Split(idToken, ".")
	if len(parts) < 2 {
		return common.Failed(http.StatusUnauthorized, "Sign-in", "the provider's answer was unreadable")
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil || json.Unmarshal(payload, &cl) != nil || cl.Sub == "" || cl.Email == "" {
		return common.Failed(http.StatusUnauthorized, "Sign-in", "the provider's answer was unreadable")
	}
	if cl.EmailVerified == false {
		return common.Failed(http.StatusUnauthorized, "Sign-in", "the provider has not verified the email")
	}
	if cl.Iss != p.issuer || !slices.Contains(cl.audiences(), p.id) {
		return common.Failed(http.StatusUnauthorized, "Sign-in", "the token is not from this provider")
	}

	userID, err := a.member(ctx, p.issuer+"|"+cl.Sub, strings.ToLower(cl.Email))
	if err != nil {
		return err
	}
	w.Header().Add("Set-Cookie", "vs_oidc=; Path=/api/sign-in/sso; HttpOnly; Secure; SameSite=Lax; Max-Age=0")
	return a.landing(w, r, userID, name, true)
}

// member is somebody single sign-on or the proxy vouches for, who has to be a
// member already. The provider can name any address, so it opens no account.
func (a *Auth) member(ctx context.Context, uid, address string) (string, error) {
	userID, known, err := data.SignInIdentityUser(ctx, a.DB, uid)
	if known || err != nil {
		return userID, err
	}
	userID, f, found, err := data.ProviderMember(ctx, a.DB, address)
	if err != nil {
		return "", err
	}
	if !found {
		return "", common.ErrNotMember
	}
	if out := f.Outside(common.Now()); out != "" {
		return "", common.AccountIs(out)
	}
	return userID, data.SignInAddIdentity(ctx, a.DB, userID, uid)
}
