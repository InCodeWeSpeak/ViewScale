// Settings: the installation's settings, kept one row per key in the
// settings table, each value as text. A key is one panel of the web app's,
// and settings that depend on each other are one key, a JSON value, so no
// rule spans two keys. What every key holds, what it is with no row, and the
// range it is kept to are in SettingKeys and the types below and nowhere
// else: reading the settings, writing them and checking a write all go
// through them, since the database checks none of them.

package common

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// SettingKind is what a setting holds.
type SettingKind int

const (
	// SettingNumber is a whole number from 0 to Most, kept in decimal.
	SettingNumber SettingKind = iota
	// SettingObject is a JSON object, checked as a whole by its route.
	SettingObject
	// SettingText is text; empty is none, and none is no row.
	SettingText
)

// SettingKey is one setting.
type SettingKey struct {
	Key  string
	Kind SettingKind
	// Default is the value with no row, as kept; "" for a text setting is
	// none.
	Default string
	// Most is a number's highest, and Field its API name in a refusal.
	Most  int64
	Field string
	// Panel is whether /api/settings answers and changes it; the
	// instructions are /api/instructions'.
	Panel bool
	// Owner is whether only the owner changes it: how the app server is
	// signed into, since an admin who could point it at a provider of their
	// own could sign in as the owner.
	Owner bool
}

// SettingKeys are every setting there is, the panels in the order the web
// app shows them.
var SettingKeys = []SettingKey{
	// The ways in that open a Session, any of them on at once: a password,
	// single sign-on through the installation's own OpenID Connect provider,
	// and an identity-aware proxy in front of the app server. The client
	// secret is sealed with a key derived from the app server's own,
	// server.key, before it is written, and never read back out.
	{Key: "sign_in", Kind: SettingObject, Panel: true, Owner: true,
		Default: `{"password":{"enabled":true},"sso":{"enabled":false,"issuer":"","client_id":""},` +
			`"iap":{"enabled":false,"header":"","keys_url":"","issuer":"","audience":"","email_claim":"email"}}`},
	// What a password sign-in has to get past, the same for everybody.
	// Single sign-on leaves 2FA to its provider.
	{Key: "two_factor", Kind: SettingObject, Panel: true, Owner: true, Default: `{"method":"off"}`},
	// The mail server 2FA codes are sent through, read as each one goes. With
	// no host they are written to the log, and two_factor is never email. The
	// owner's, since whoever names the server reads every code. Its password
	// is sealed as sign_in's secret is, and never read back out.
	{Key: "mail", Kind: SettingObject, Panel: true, Owner: true, Default: `{"host":"","port":587,"user":"","from":""}`},
	// Whether a member may install a Device of their own, and how many
	// installed ones each may have, 0 for no most: a session or a Jump Device
	// counts toward nothing. Lowering either archives nothing; it stops new
	// ones.
	{Key: "personal_devices", Kind: SettingObject, Panel: true, Default: `{"enabled":true,"limit":5}`, Most: 10000, Field: "personal_devices.limit"},
	// Days an installed Device may be offline before it is archived; 0
	// archives none. A Jump Device and a session are never archived by it.
	{Key: "archive_inactive_days", Kind: SettingNumber, Panel: true, Default: "0", Most: RetentionMost, Field: "archive_inactive_days"},
	// Days the activity trail, signed-out Connections and archived Devices
	// are kept; 0 keeps everything.
	{Key: "retention_days", Kind: SettingNumber, Panel: true, Default: strconv.Itoa(RetentionFirst), Most: RetentionMost, Field: "retention_days"},
	// The organization's standing instructions, before every Segment's,
	// Policy's, Group's and Device's own.
	{Key: "person_instruction", Kind: SettingText},
	{Key: "agent_instruction", Kind: SettingText},
}

// PasswordSetting is signing in with a password, inside sign_in.
type PasswordSetting struct {
	Enabled bool `json:"enabled"`
}

// SSOSetting is the single sign-on provider, inside sign_in. Its provider
// is kept while it is off, for later.
type SSOSetting struct {
	Enabled  bool   `json:"enabled"`
	Issuer   string `json:"issuer"`
	ClientID string `json:"client_id"`
	// ClientSecret is sealed, and never answered.
	ClientSecret string `json:"client_secret,omitempty"`
}

// IAPSetting is the identity-aware proxy in front of the app server, inside
// sign_in: it puts a JWT it signed in Header on every request, checked
// against the keys at KeysURL, Issuer and Audience, and the address is the
// claim EmailClaim names.
type IAPSetting struct {
	Enabled    bool   `json:"enabled"`
	Header     string `json:"header"`
	KeysURL    string `json:"keys_url"`
	Issuer     string `json:"issuer"`
	Audience   string `json:"audience"`
	EmailClaim string `json:"email_claim"`
}

// Configured is whether there is a proxy to check a token against.
func (s IAPSetting) Configured() bool {
	return s.Header != "" && s.KeysURL != "" && s.Issuer != "" && s.Audience != ""
}

// SignInSetting is sign_in.
type SignInSetting struct {
	Password PasswordSetting `json:"password"`
	SSO      SSOSetting      `json:"sso"`
	IAP      IAPSetting      `json:"iap"`
}

// Ways is the ways in that are on, space-separated, as a Session's via names
// each.
func (s SignInSetting) Ways() string {
	var ways []string
	for _, w := range []struct {
		on  bool
		via string
	}{{s.Password.Enabled, SignInPassword}, {s.SSO.Enabled, SignInSSO}, {s.IAP.Enabled, SignInIAP}} {
		if w.on {
			ways = append(ways, w.via)
		}
	}
	return strings.Join(ways, " ")
}

// The ways in sign_in names, as a Session's via names each.
const (
	SignInPassword = "password"
	SignInSSO      = "sso"
	SignInIAP      = "iap"
)

// TwoFactorSetting is two_factor.
type TwoFactorSetting struct {
	Method string `json:"method"`
}

// Required is what a password sign-in has to get past: off, or the method.
func (t TwoFactorSetting) Required() string {
	if t.Method == "" {
		return TwoFactorOff
	}
	return t.Method
}

// MailSetting is mail.
type MailSetting struct {
	// Host is the mail server; empty writes mail to the log.
	Host string `json:"host"`
	// Port 465 is TLS from the start, any other STARTTLS when offered.
	Port int64  `json:"port"`
	User string `json:"user"`
	// Password is sealed as kept, and never answered. It goes with User:
	// none without one.
	Password string `json:"password,omitempty"`
	// From is the address mail comes from, required with a host.
	From string `json:"from"`
}

// MailOf is mail as kept.
func MailOf(raw string) MailSetting { return settingObject[MailSetting]("mail", raw) }

// PersonalDevicesSetting is personal_devices.
type PersonalDevicesSetting struct {
	Enabled bool  `json:"enabled"`
	Limit   int64 `json:"limit"`
}

// settingObject is raw, kept for key, read over its default: a field it
// leaves out, or a value that is no JSON, reads as the default's.
func settingObject[T any](key, raw string) T {
	var v T
	json.Unmarshal([]byte(SettingOf(key).Default), &v)
	if raw != "" {
		read := v
		if json.Unmarshal([]byte(raw), &read) == nil {
			v = read
		}
	}
	return v
}

// SignInOf is sign_in as kept.
func SignInOf(raw string) SignInSetting { return settingObject[SignInSetting]("sign_in", raw) }

// TwoFactorSettingOf is two_factor as kept.
func TwoFactorSettingOf(raw string) TwoFactorSetting {
	return settingObject[TwoFactorSetting]("two_factor", raw)
}

// SettingOf is the setting named key, or nil.
func SettingOf(key string) *SettingKey {
	for i := range SettingKeys {
		if SettingKeys[i].Key == key {
			return &SettingKeys[i]
		}
	}
	return nil
}

// SettingNumberOf is v, as sent for a number setting or a number inside one,
// k naming it: a whole number from 0 to k.Most, or a 400 saying so.
func SettingNumberOf(k *SettingKey, v any) (int64, error) {
	n := Whole(v, -1)
	if n < 0 || n > k.Most {
		return 0, MustBe(k.Field, Between(0, k.Most))
	}
	return n, nil
}

// SettingValue is v, as sent for the setting key, as it is kept: its text, or
// nil for none, which is no row. A value the setting does not hold is a 400
// saying what it holds. An object is checked by its route, and kept as the
// JSON it writes.
func SettingValue(key string, v any) (any, error) {
	k := SettingOf(key)
	if k == nil {
		return nil, fmt.Errorf("no setting %s", key)
	}
	switch k.Kind {
	case SettingNumber:
		n, err := SettingNumberOf(k, v)
		if err != nil {
			return nil, err
		}
		return strconv.FormatInt(n, 10), nil
	case SettingObject:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		return string(b), nil
	}
	switch s := v.(type) {
	case nil:
		return nil, nil
	case string:
		if s == "" {
			return nil, nil
		}
		return s, nil
	}
	return nil, MustBe(key, "a string")
}

// SettingSQL is the setting key as an expression a statement reads, its
// default where it has no row, and a number as a number. An object is its
// JSON, for the code that reads it to take apart.
func SettingSQL(key string) string {
	k := SettingOf(key)
	if k == nil {
		panic("no setting " + key)
	}
	read := "(SELECT settings.value FROM settings WHERE settings.key='" + key + "')"
	if k.Default != "" {
		read = "COALESCE(" + read + ",'" + k.Default + "')"
	}
	if k.Kind == SettingNumber {
		read = "CAST(" + read + " AS INTEGER)"
	}
	return read
}

// SettingRead is the text kept for the setting key, not valid where it has
// none: for the settings not in Settings, the instructions.
func SettingRead(ctx context.Context, q Querier, key string) (sql.NullString, error) {
	var v sql.NullString
	err := q.QueryRowContext(ctx, "SELECT settings.value FROM settings WHERE settings.key=?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return sql.NullString{}, nil
	}
	return v, err
}

// LoadSettings is the settings as they stand, each without a row its default.
func LoadSettings(ctx context.Context, q Querier) (*Settings, error) {
	rows, err := q.QueryContext(ctx, "SELECT settings.key,settings.value FROM settings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	kept := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		kept[key] = value
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	number := func(key string) int64 {
		n, err := strconv.ParseInt(kept[key], 10, 64)
		if _, there := kept[key]; !there || err != nil {
			n, _ = strconv.ParseInt(SettingOf(key).Default, 10, 64)
		}
		return n
	}
	none := func(v string) sql.NullString { return sql.NullString{String: v, Valid: v != ""} }
	signIn := SignInOf(kept["sign_in"])
	twoFactor := TwoFactorSettingOf(kept["two_factor"])
	mail := MailOf(kept["mail"])
	personal := settingObject[PersonalDevicesSetting]("personal_devices", kept["personal_devices"])
	return &Settings{
		PersonalDevices: personal.Enabled, PersonalLimit: personal.Limit,
		RetentionDays: number("retention_days"), ArchiveInactiveDays: number("archive_inactive_days"),
		SignIn: signIn.Ways(), TwoFactor: twoFactor.Required(),
		SSOIssuer: none(signIn.SSO.Issuer), SSOClientID: none(signIn.SSO.ClientID),
		SignInSetting: signIn, TwoFactorSetting: twoFactor, Mail: mail,
	}, nil
}

// Answered is the settings as their route answers them, a key and its value
// for each panel: all but the sealed secrets, and not the instructions, which
// /api/instructions answers. Of mail's password, only whether there is one.
func (s *Settings) Answered() []map[string]any {
	none := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}
	in := s.SignInSetting
	values := map[string]any{
		"sign_in": map[string]any{
			"password": map[string]any{"enabled": in.Password.Enabled},
			"sso":      map[string]any{"enabled": in.SSO.Enabled, "issuer": none(in.SSO.Issuer), "client_id": none(in.SSO.ClientID)},
			"iap": map[string]any{"enabled": in.IAP.Enabled, "header": none(in.IAP.Header), "keys_url": none(in.IAP.KeysURL),
				"issuer": none(in.IAP.Issuer), "audience": none(in.IAP.Audience), "email_claim": in.IAP.EmailClaim}},
		"two_factor": TwoFactorSetting{Method: s.TwoFactor},
		"mail": map[string]any{"host": none(s.Mail.Host), "port": s.Mail.Port, "user": none(s.Mail.User),
			"password_set": s.Mail.Password != "", "from": none(s.Mail.From)},
		"personal_devices":      PersonalDevicesSetting{Enabled: s.PersonalDevices, Limit: s.PersonalLimit},
		"archive_inactive_days": s.ArchiveInactiveDays,
		"retention_days":        s.RetentionDays,
	}
	var out []map[string]any
	for _, k := range SettingKeys {
		if k.Panel {
			out = append(out, map[string]any{"key": k.Key, "value": values[k.Key]})
		}
	}
	return out
}
