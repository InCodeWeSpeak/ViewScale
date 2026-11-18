package main

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

// totpCode is RFC 6238 as an authenticator app works it out: SHA-1, six digits,
// thirty seconds, this many steps from now.
func totpCode(secret string, steps int64) (string, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha1.New, key)
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(time.Now().Unix()/30+steps)))
	sum := mac.Sum(nil)
	at := sum[len(sum)-1] & 0x0f
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[at:at+4])&0x7fffffff%1_000_000), nil
}

// signedIn is whether an answer holds a Session.
func signedIn(a answer) bool {
	return a.body["session_id"] != nil || strings.Contains(strings.Join(a.header.Values("Set-Cookie"), ";"), "vs_session=")
}

// signInSuite is a password and TOTP, on a member of its own, added with a
// password as an Admin adds anybody, and taken away again. Three sign-in calls
// and the one before them are every one an address gets in a minute, so nothing
// here tries a wrong code: the app server's tests do that.
//
// 2FA is one method for everybody, and a person's own TOTP counts only while
// it is TOTP, so two_factor is TOTP for the length of the suite and put back
// after. Where the way in is single sign-on there is no password to try.
func signInSuite(s *session, suite string) {
	address := "smoke-2fa-" + lower(10) + "@example.com"
	password := random()
	var userID, secret, step, was string
	nobody := caller{who: "nobody"}
	defer func() {
		if was != "" && was != "totp" {
			if _, err := s.want(204, "PATCH", "/api/settings/two_factor", map[string]any{"value": map[string]any{"method": was}}); err != nil {
				fmt.Println("FAIL cleanup   putting two_factor back to "+was+" --", err)
			}
		}
		if userID == "" {
			return
		}
		if _, err := s.want(204, "DELETE", "/api/members/"+userID, nil); err != nil {
			fmt.Println("FAIL cleanup   removing the sign-in member --", err)
		}
		if _, err := sql("DELETE FROM users WHERE id=" + quote(userID)); err != nil {
			fmt.Println("FAIL cleanup   deleting the sign-in account --", err)
		}
	}()

	check(suite, "a member is added with a password and a name, and adds TOTP", func() error {
		settings, err := settingsRow(s)
		if err != nil {
			return err
		}
		signIn, _ := settings["sign_in"].(map[string]any)
		twoFactor, _ := settings["two_factor"].(map[string]any)
		if signIn["method"] != "password" {
			return skip(fmt.Sprintf("sign_in.method is %v, not password", signIn["method"]))
		}
		was, _ = twoFactor["method"].(string)
		if was == "" {
			return fmt.Errorf("two_factor reads %v", settings["two_factor"])
		}
		made, err := s.want(201, "POST", "/api/members", map[string]any{"email": address, "role": "limited", "password": password,
			"first_name": "Smoke", "last_name": "Two Factor"})
		if err != nil {
			return err
		}
		if _, said := made["delivered"]; said {
			return fmt.Errorf("the member reads %v", made)
		}
		if made["first_name"] != "Smoke" || made["last_name"] != "Two Factor" {
			return fmt.Errorf("the member is named %v %v", made["first_name"], made["last_name"])
		}
		for _, gone := range []string{"name", "email_codes"} {
			if _, held := made[gone]; held {
				return fmt.Errorf("the member still reads %s: %v", gone, made)
			}
		}
		userID, _ = made["user_id"].(string)
		id, token := "ses_smoke2fa"+lower(10), random()
		now := time.Now().Unix()
		if _, err := sql(fmt.Sprintf(`INSERT INTO sessions (id,user_id,kind,via,token_hash,user_agent,created_at,last_used_at,expires_at)
			VALUES (%s,%s,'person',COALESCE((SELECT json_extract(settings.value,'$.method') FROM settings WHERE settings.key='sign_in'),'password'),%s,'smoke',%d,%d,%d)`,
			quote(id), quote(userID), quote(hash(token)), now, now, now+3600)); err != nil {
			return err
		}
		s.remember(id)
		theirs := caller{who: "2fa", cookie: "vs_session=" + token}
		// Their own TOTP is refused until the settings ask for it.
		if was != "totp" {
			refused, err := theirs.do("POST", "/api/members/me/totp", map[string]any{})
			if err != nil {
				return err
			}
			if refused.status != 409 || refused.said() != "TOTP requires two_factor.method totp." {
				return fmt.Errorf("TOTP with two_factor.method %s answered %d: %.200s", was, refused.status, refused.raw)
			}
			if _, err := s.want(204, "PATCH", "/api/settings/two_factor", map[string]any{"value": map[string]any{"method": "totp"}}); err != nil {
				return err
			}
		}
		// The name is theirs to change, both halves as one.
		if _, err := theirs.want(204, "PATCH", "/api/members/me", map[string]any{"first_name": "Smoke", "last_name": "2FA"}); err != nil {
			return err
		}
		setup, err := theirs.do("POST", "/api/members/me/totp", map[string]any{})
		if err != nil {
			return err
		}
		secret, _ = setup.body["secret"].(string)
		if setup.status != 200 || secret == "" || !strings.HasPrefix(fmt.Sprint(setup.body["qr"]), "data:image/svg+xml;base64,") {
			return fmt.Errorf("setup answered %d: %.200s", setup.status, setup.raw)
		}
		// One step back, which leaves the step now for the sign-in.
		code, err := totpCode(secret, -1)
		if err != nil {
			return err
		}
		saved, err := theirs.do("POST", "/api/members/me/totp/verify", map[string]any{"code": code})
		if err != nil {
			return err
		}
		if saved.status != 204 {
			return fmt.Errorf("confirming answered %d: %s", saved.status, saved.said())
		}
		return nil
	})

	check(suite, "a password alone opens no Session where TOTP is held", func() error {
		if secret == "" {
			return skip("no member with TOTP")
		}
		a, err := nobody.do("POST", "/api/sessions", map[string]any{"email": address, "password": password})
		if err != nil {
			return err
		}
		step, _ = a.body["step"].(string)
		if a.status != 200 || a.body["next"] != "totp" || step == "" || signedIn(a) {
			return fmt.Errorf("answered %d: %.200s", a.status, a.raw)
		}
		return nil
	})

	check(suite, "a right code with no step of its own is refused", func() error {
		if secret == "" {
			return skip("no member with TOTP")
		}
		code, err := totpCode(secret, 0)
		if err != nil {
			return err
		}
		a, err := nobody.do("POST", "/api/sessions", map[string]any{"step": random(), "code": code})
		if err != nil {
			return err
		}
		if a.status != 401 || a.said() != "Invalid email or password." || signedIn(a) {
			return fmt.Errorf("answered %d: %.200s", a.status, a.raw)
		}
		return nil
	})

	check(suite, "a password and TOTP sign in", func() error {
		if step == "" {
			return errors.New("no step to finish")
		}
		code, err := totpCode(secret, 0)
		if err != nil {
			return err
		}
		a, err := nobody.do("POST", "/api/sessions", map[string]any{"step": step, "code": code})
		if err != nil {
			return err
		}
		if a.status != 200 || !signedIn(a) {
			return fmt.Errorf("answered %d: %.200s", a.status, a.raw)
		}
		id, _ := a.body["session_id"].(string)
		s.remember(id)
		_, rest, _ := strings.Cut(strings.Join(a.header.Values("Set-Cookie"), ";"), "vs_session=")
		token, _, _ := strings.Cut(rest, ";")
		me, err := caller{who: "2fa", cookie: "vs_session=" + token}.do("GET", "/api/me", nil)
		if err != nil {
			return err
		}
		if row := me.body; me.status != 200 || row["email"] != address || row["totp"] != true || row["first_name"] != "Smoke" || row["last_name"] != "2FA" {
			return fmt.Errorf("me answered %d: %.200s", me.status, me.raw)
		}
		return nil
	})
}
