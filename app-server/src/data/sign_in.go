// Sign-in's statements: the accounts and identities every way in ends at, the
// step between a password and a Session, and whether a sign-in lands.

package data

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// SignInUserID is the account an address names, and whether there is one.
func SignInUserID(ctx context.Context, db *sql.DB, address string) (string, bool, error) {
	var id string
	err := db.QueryRowContext(ctx, "SELECT id FROM users WHERE email=?", address).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return id, err == nil, err
}

// TwoFactor is what a person holds and what the settings ask of them. The
// secrets are still sealed.
type TwoFactor struct {
	UserID, Address string
	Secret, Pending string
	Used            int64
	Required        string
}

var twoFactorRead = `SELECT users.id,users.email,users.totp_secret,users.totp_pending,users.totp_used_step,` + common.SettingSQL("two_factor") + `
	FROM users WHERE `

func twoFactorOf(row *sql.Row) (*TwoFactor, error) {
	var f TwoFactor
	var secret, pending sql.NullString
	var used sql.NullInt64
	err := row.Scan(&f.UserID, &f.Address, &secret, &pending, &used, &f.Required)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	f.Secret, f.Pending, f.Used = secret.String, pending.String, used.Int64
	f.Required = common.TwoFactorSettingOf(f.Required).Required()
	return &f, nil
}

// TwoFactorOf is the person's, or nil.
func TwoFactorOf(ctx context.Context, db *sql.DB, userID string) (*TwoFactor, error) {
	return twoFactorOf(db.QueryRowContext(ctx, twoFactorRead+"users.id=?", userID))
}

// SignInSetStep starts a step on the person's row, replacing the one there:
// no code live, no setup open, and its tries from nothing.
func SignInSetStep(ctx context.Context, db *sql.DB, userID, stepHash string, expires int64) error {
	_, err := db.ExecContext(ctx, `UPDATE users SET step_hash=?,step_expires_at=?,code_hash=NULL,code_expires_at=NULL,code_tries=0,totp_pending=NULL
		WHERE id=?`, stepHash, expires, userID)
	return err
}

// SignInStepOf is the person a step token is live for, or nil.
func SignInStepOf(ctx context.Context, db *sql.DB, stepHash string, now int64) (*TwoFactor, error) {
	return twoFactorOf(db.QueryRowContext(ctx, twoFactorRead+"users.step_hash=? AND users.step_expires_at>?", stepHash, now))
}

// SignInCountTry counts one try at a step, and the answer is whether the step
// is live and had a try left. Every try is counted before it is checked, so
// however many arrive at once no more than tries of them are ever compared.
func SignInCountTry(ctx context.Context, db *sql.DB, stepHash string, now int64, tries int) (bool, error) {
	res, err := db.ExecContext(ctx, "UPDATE users SET code_tries=code_tries+1 WHERE step_hash=? AND step_expires_at>? AND code_tries<?", stepHash, now, tries)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n != 0, nil
}

// SignInExpireStep clears a step that has used its tries.
func SignInExpireStep(ctx context.Context, db *sql.DB, stepHash string, tries int) error {
	_, err := db.ExecContext(ctx, `UPDATE users SET step_hash=NULL,step_expires_at=NULL,code_hash=NULL,code_expires_at=NULL,totp_pending=NULL
		WHERE step_hash=? AND code_tries>=?`, stepHash, tries)
	return err
}

// SignInEndStep clears a step by the statement that ends it, and the answer is
// whether it did.
func SignInEndStep(ctx context.Context, db *sql.DB, stepHash string) (bool, error) {
	res, err := db.ExecContext(ctx, `UPDATE users SET step_hash=NULL,step_expires_at=NULL,code_hash=NULL,code_expires_at=NULL,code_tries=0,totp_pending=NULL
		WHERE step_hash=?`, stepHash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n != 0, nil
}

// SignInSetCode keeps a person's one live code, replacing the one there. Its
// tries stay the step's: asking again buys no more of them.
func SignInSetCode(ctx context.Context, db *sql.DB, userID, codeHash string, expires int64) error {
	_, err := db.ExecContext(ctx, "UPDATE users SET code_hash=?,code_expires_at=? WHERE id=?", codeHash, expires, userID)
	return err
}

// SignInSpendCode clears a code by the statement that proves it: only the
// right code, still live, clears it, and the answer is whether it did.
func SignInSpendCode(ctx context.Context, db *sql.DB, userID, codeHash string, now int64) (bool, error) {
	res, err := db.ExecContext(ctx, "UPDATE users SET code_hash=NULL,code_expires_at=NULL WHERE id=? AND code_hash=? AND code_expires_at>?",
		userID, codeHash, now)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n != 0, nil
}

// SignInIdentityUser is the account the single sign-on identity uid
// (issuer|sub) belongs to, and whether there is one.
func SignInIdentityUser(ctx context.Context, db *sql.DB, uid string) (string, bool, error) {
	var userID string
	err := db.QueryRowContext(ctx, "SELECT user_id FROM identities WHERE provider_uid=?", uid).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return userID, err == nil, err
}

// SignInAddIdentity adds a single sign-on identity to an account, unless it
// is there.
func SignInAddIdentity(ctx context.Context, db *sql.DB, userID, uid string) error {
	now := common.Now()
	_, err := db.ExecContext(ctx, "INSERT OR IGNORE INTO identities (id,user_id,provider_uid,created_at,last_used_at) VALUES (?,?,?,?,?)",
		common.NewID("idn"), userID, uid, now, now)
	return err
}

// SignInLanding is the ways in taken, and the member's time frame.
type SignInLanding struct {
	SignIn string
	Frame  common.Frame
}

// SignInMember is what a sign-in lands by, when the person is a member who is
// not disabled, or nil.
func SignInMember(ctx context.Context, db *sql.DB, userID string) (*SignInLanding, error) {
	var s SignInLanding
	err := db.QueryRowContext(ctx, `SELECT `+common.SettingSQL("sign_in")+`,users.active_from,users.active_until FROM users
		WHERE users.id=? AND users.disabled_at IS NULL`, userID).Scan(&s.SignIn, &s.Frame.From, &s.Frame.Until)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.SignIn = common.SignInOf(s.SignIn).Ways()
	return &s, nil
}

// SignInMarkLogin records when an account last signed in.
func SignInMarkLogin(ctx context.Context, db *sql.DB, userID string, now int64) error {
	_, err := db.ExecContext(ctx, "UPDATE users SET last_login_at=? WHERE id=?", now, userID)
	return err
}

// SignInPerson is an account's address and name, "" for a name not set.
func SignInPerson(ctx context.Context, db *sql.DB, userID string) (string, string, error) {
	var address, name string
	if err := db.QueryRowContext(ctx, "SELECT users.email,"+common.UserNameSQL+" FROM users WHERE users.id=?", userID).Scan(&address, &name); err != nil {
		return "", "", err
	}
	return address, name, nil
}

// SignInPasswordHash is the password hash of the account at address, empty
// where there is no such account or it has no password.
func SignInPasswordHash(ctx context.Context, db *sql.DB, address string) (string, error) {
	var hash sql.NullString
	err := db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE email=?", address).Scan(&hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	return hash.String, nil
}

// ProviderSettings are the settings as the sign-in page is drawn by them, the
// client secret still sealed.
type ProviderSettings struct {
	SignIn                 string
	Issuer, Client, Sealed string
	IAP                    common.IAPSetting
}

// ProviderSettingsOf reads them.
func ProviderSettingsOf(ctx context.Context, db *sql.DB) (*ProviderSettings, error) {
	st, err := common.LoadSettings(ctx, db)
	if err != nil {
		return nil, err
	}
	return &ProviderSettings{SignIn: st.SignIn, Issuer: st.SSOIssuer.String, Client: st.SSOClientID.String,
		Sealed: st.SignInSetting.SSO.ClientSecret, IAP: st.SignInSetting.IAP}, nil
}

// ProviderMember is the account with an address that is a member, not
// disabled, with their time frame, and whether there is one.
func ProviderMember(ctx context.Context, db *sql.DB, address string) (string, common.Frame, bool, error) {
	var userID string
	var f common.Frame
	err := db.QueryRowContext(ctx, `SELECT users.id,users.active_from,users.active_until FROM users
		WHERE users.email=? AND users.disabled_at IS NULL`, address).Scan(&userID, &f.From, &f.Until)
	if errors.Is(err, sql.ErrNoRows) {
		return "", common.Frame{}, false, nil
	}
	if err != nil {
		return "", common.Frame{}, false, err
	}
	return userID, f, true, nil
}
