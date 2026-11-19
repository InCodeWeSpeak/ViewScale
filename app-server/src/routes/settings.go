// Settings: is /api/settings: the settings of this installation, and making
// them at first start.

package routes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// Settings is /api/settings.
type Settings struct {
	DB   *sql.DB
	Cfg  common.Config
	Hub  *common.Hub
	Mail common.MailSender
}

// Register adds the routes: the settings as a list, each key changed on its
// own, and a test message sent through mail.
func (s *Settings) Register(handle common.Handle) {
	handle("/api/settings", s.settings)
	handle("/api/settings/{key}", s.change)
	handle("/api/settings/mail/test", s.mailTest)
}

// settings is the settings, any member's to read, a key and its value for
// each, with the fixed ceiling on retention beside them. ?key= narrows them
// to one.
func (s *Settings) settings(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, s.DB, r, common.Limited)
	if err != nil {
		return err
	}
	if r.Method != http.MethodGet {
		return common.NotAllowed()
	}
	if _, err := common.Resolving(r); err != nil {
		return err
	}
	q := r.URL.Query()
	for p := range q {
		if !slices.Contains([]string{"key", "resolve", "page", "limit"}, p) {
			return common.Unknown("parameter", p)
		}
	}
	all := c.Settings.Answered()
	if q.Has("key") {
		all = slices.DeleteFunc(all, func(x map[string]any) bool { return x["key"] != q.Get("key") })
	}
	if all == nil {
		all = []map[string]any{}
	}
	return common.JSON(w, http.StatusOK, map[string]any{"settings": all, "total": len(all), "page": 0, "size": len(all),
		"retention_limit": common.RetentionMost})
}

// noMail is the refusal of email codes with no server to send them, and of
// taking the server away while they are asked for.
var noMail = common.Requires("two_factor.method email", "mail.host")

// change is one key, { "value" }, checked as a whole and alone, but for
// two_factor email and mail's host, which are kept from disagreeing.
// sign_in, two_factor and mail are the owner's.
func (s *Settings) change(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	k := common.SettingOf(r.PathValue("key"))
	min := common.Admin
	if k != nil && k.Owner {
		min = common.Owner
	}
	c, err := common.Require(ctx, s.DB, r, min)
	if err != nil {
		return err
	}
	if r.Method != http.MethodPatch {
		return common.NotAllowed()
	}
	if k == nil || !k.Panel {
		return common.NotFound("Setting")
	}
	b, err := common.ParseBody(common.From(ctx).Body)
	if err != nil {
		return err
	}
	if len(b) != 1 || !b.Has("value") {
		return common.Required("value")
	}
	v := b["value"]
	switch k.Key {
	case "sign_in":
		return s.signIn(w, r, c, v)
	case "mail":
		return s.mail(w, r, c, v)
	case "two_factor":
		if err := originCheck(r); err != nil {
			return err
		}
		f, err := fieldsOf(v, k.Key, "{ method }", "method")
		if err != nil {
			return err
		}
		var t common.TwoFactorSetting
		t.Method, _ = f["method"].(string)
		if !slices.Contains(common.TwoFactors, t.Method) {
			return common.MustBe("two_factor.method", common.OneOf(common.TwoFactors...))
		}
		if t.Method == common.TwoFactorEmail && c.Settings.Mail.Host == "" {
			return noMail
		}
		v = t
	case "personal_devices":
		f, err := fieldsOf(v, k.Key, "{ enabled, limit }", "enabled", "limit")
		if err != nil {
			return err
		}
		var p common.PersonalDevicesSetting
		if p.Enabled, err = switchOf(f, "enabled"); err != nil {
			return err
		}
		if p.Limit, err = common.SettingNumberOf(k, f["limit"]); err != nil {
			return err
		}
		v = p
	}
	if err := data.SettingsSet(ctx, s.DB, k.Key, v); err != nil {
		return err
	}
	return common.Empty(w)
}

// fieldsOf is value as an object holding exactly fields, but those listed
// after a "?", which it may leave out; anything else is a 400 giving shape.
func fieldsOf(value any, key, shape string, fields ...string) (map[string]any, error) {
	bad := common.MustBe(key, shape)
	f, ok := value.(map[string]any)
	if !ok {
		return nil, bad
	}
	optional := false
	n := 0
	for _, field := range fields {
		if field == "?" {
			optional = true
			continue
		}
		if _, there := f[field]; there {
			n++
		} else if !optional {
			return nil, bad
		}
	}
	if n != len(f) {
		return nil, bad
	}
	return f, nil
}

// switchOf is field of f, which is true or false.
func switchOf(f map[string]any, field string) (bool, error) {
	on, ok := f[field].(bool)
	if !ok {
		return false, common.MustBe(field, "a boolean")
	}
	return on, nil
}

// textOf is field of f, text or null, at most most characters.
func textOf(f map[string]any, field string, most int) (string, error) {
	switch v := f[field].(type) {
	case nil:
		return "", nil
	case string:
		v = strings.TrimSpace(v)
		if common.Length(v) > most {
			return "", common.Exceeds(field, fmt.Sprintf("%d characters", most))
		}
		return v, nil
	}
	return "", common.MustBe(field, "a string")
}

// signIn is the one way in that opens a Session, a password or single
// sign-on, and the single sign-on provider, as one value; single sign-on
// needs its provider. The secret is sealed before it is written and never
// answered back; blank keeps the one there. Every Session opened the other
// way is signed out, the owner's making the change among them.
func (s *Settings) signIn(w http.ResponseWriter, r *http.Request, c *common.Caller, value any) error {
	ctx := r.Context()
	if err := originCheck(r); err != nil {
		return err
	}
	const shape = "{ method, sso: { issuer, client_id, client_secret } }"
	f, err := fieldsOf(value, "sign_in", shape, "method", "sso")
	if err != nil {
		return err
	}
	sso, err := fieldsOf(f["sso"], "sign_in", shape, "issuer", "client_id", "?", "client_secret")
	if err != nil {
		return err
	}
	was := c.Settings.SignInSetting
	next := was
	next.Method, _ = f["method"].(string)
	if next.Method != common.SignInPassword && next.Method != common.SignInSSO {
		return common.MustBe("sign_in.method", common.OneOf(common.SignInPassword, common.SignInSSO))
	}
	asked, err := textOf(sso, "issuer", 400)
	if err != nil {
		return err
	}
	if asked != was.SSO.Issuer {
		if asked != "" && !strings.HasPrefix(asked, "https://") {
			return common.MustBe("sign_in.sso.issuer", "an https URL")
		}
		// Stored as the provider says it, which is what its tokens will carry.
		next.SSO.Issuer = ""
		if asked != "" {
			d, err := common.Discover(ctx, common.Outbound(), asked)
			if err != nil {
				return err
			}
			next.SSO.Issuer = d.Issuer
		}
	}
	if next.SSO.ClientID, err = textOf(sso, "client_id", 400); err != nil {
		return err
	}
	secret, err := textOf(sso, "client_secret", 2000)
	if err != nil {
		return err
	}
	if secret != "" {
		if next.SSO.ClientSecret, err = common.Seal(s.Cfg.SealKey, secret); err != nil {
			return err
		}
	}
	if next.Method == common.SignInSSO && (next.SSO.Issuer == "" || next.SSO.ClientID == "") {
		return common.Requires("sign_in.method sso", "sign_in.sso.issuer and sign_in.sso.client_id")
	}
	ways := next.Ways()
	moved := next.SSO.Issuer != was.SSO.Issuer || next.SSO.ClientID != was.SSO.ClientID
	if c.Session.Via == "sso" && moved {
		return common.CannotChange("sign_in.sso", "from a Session it signed in")
	}
	if err := data.SettingsSet(ctx, s.DB, "sign_in", next); err != nil {
		return err
	}
	if err := data.SettingsEndSignedOut(ctx, s.DB, ways, moved); err != nil {
		return err
	}
	s.Hub.Settle(ctx)
	return common.Empty(w)
}

// mailHost is a host name or an IP address, as a mail server is named.
var mailHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)

// mail is the server 2FA codes go through. The password is sealed before it
// is written and never answered back; blank keeps the one there, and it goes
// with the user, so none is kept without one.
func (s *Settings) mail(w http.ResponseWriter, r *http.Request, c *common.Caller, value any) error {
	ctx := r.Context()
	if err := originCheck(r); err != nil {
		return err
	}
	f, err := fieldsOf(value, "mail", "{ host, port, user, password, from }", "host", "port", "user", "from", "?", "password")
	if err != nil {
		return err
	}
	next := c.Settings.Mail
	if next.Host, err = textOf(f, "host", 253); err != nil {
		return err
	}
	if next.Host != "" && !mailHost.MatchString(next.Host) && net.ParseIP(next.Host) == nil {
		return common.MustBe("mail.host", "a host name or an IP address")
	}
	if next.Port = common.Whole(f["port"], -1); next.Port < 1 || next.Port > 65535 {
		return common.MustBe("mail.port", common.Between(1, 65535))
	}
	if next.User, err = textOf(f, "user", 320); err != nil {
		return err
	}
	password, err := textOf(f, "password", 1000)
	if err != nil {
		return err
	}
	if password != "" {
		if next.Password, err = common.Seal(s.Cfg.SealKey, password); err != nil {
			return err
		}
	}
	if next.User == "" {
		next.Password = ""
	}
	if next.From, err = textOf(f, "from", 320); err != nil {
		return err
	}
	if next.From != "" {
		if a, err := mail.ParseAddress(next.From); err != nil || a.Address != next.From {
			return common.MustBe("mail.from", "an email address")
		}
	}
	if next.Host != "" && next.From == "" {
		return common.Requires("mail.host", "mail.from")
	}
	if next.Host == "" && c.Settings.TwoFactor == common.TwoFactorEmail {
		return noMail
	}
	if err := data.SettingsSet(ctx, s.DB, "mail", next); err != nil {
		return err
	}
	return common.Empty(w)
}

// mailTest is a POST: a short message to the caller's own address through
// mail as it is saved, answered once the mail server has taken it, or with
// what the mail server said. An Admin's, as every other settings write is.
func (s *Settings) mailTest(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, s.DB, r, common.Admin)
	if err != nil {
		return err
	}
	if r.Method != http.MethodPost {
		return common.NotAllowed()
	}
	if err := originCheck(r); err != nil {
		return err
	}
	through, err := common.MailOpened(ctx, s.DB, s.Cfg.SealKey)
	if err != nil {
		return err
	}
	if through.Host == "" {
		return common.Requires("mail test", "mail.host")
	}
	to, err := data.SettingsMailTo(ctx, s.DB, c.UserID)
	if err != nil {
		return err
	}
	if err := s.Mail.Send(ctx, through, to, "ViewScale test message", "Mail is set up.\n"); err != nil {
		return common.Failed(http.StatusBadGateway, "Mail", strings.TrimRight(strings.TrimSpace(err.Error()), "."))
	}
	return common.Empty(w)
}

// originCheck refuses a write another site sent.
func originCheck(r *http.Request) error {
	if o := r.Header.Get("Origin"); o != "" && o != common.Reached(r) {
		return common.ErrCrossOrigin
	}
	return nil
}

// Bootstrap makes the owner when there is no account at all: at first start,
// and after every account is deleted to get back in. The account at email
// becomes the owner with password, and on a first start a Policy and a Segment
// to fall back to are made beside it. With any account there it does nothing,
// and neither argument is read, so neither is checked before that.
func Bootstrap(ctx context.Context, db *sql.DB, email, password string) (made bool, err error) {
	there, err := data.SettingsExist(ctx, db)
	if there || err != nil {
		return false, err
	}
	if a, err := mail.ParseAddress(email); err != nil || a.Address != email {
		return false, errors.New("ADMIN_EMAIL must be an email address.")
	}
	if password == "" {
		return false, errors.New("ADMIN_PASSWORD is required.")
	}
	// As a password set in Profile is bound, or it could never be typed.
	if common.Length(password) > common.PasswordLongest {
		return false, fmt.Errorf("ADMIN_PASSWORD must be at most %d characters.", common.PasswordLongest)
	}
	hash, err := common.HashPassword(password)
	if err != nil {
		return false, err
	}
	if err := data.SettingsCreate(ctx, db, email, hash); err != nil {
		return false, err
	}
	return true, nil
}
