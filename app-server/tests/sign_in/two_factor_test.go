package routes_test

import (
	"database/sql"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// withMail is what an app server with a mail server takes.
var withMail = []string{"-smtp-host", "mail.example", "-smtp-from", "viewscale@example.com"}

const person = "p@example.com"

// sealed is an app server with a member who has the password.
func sealed(t *testing.T, args ...string) (http.Handler, *sql.DB, *letters) {
	t.Helper()
	h, db, mail := appServer(t, args...)
	member(t, db, person)
	return h, db, mail
}

// setting is two_factor's method, written straight in.
func setting(t *testing.T, db *sql.DB, method string) {
	t.Helper()
	if _, err := db.Exec("INSERT OR REPLACE INTO settings (key,value) VALUES ('two_factor',?)", `{"method":"`+method+`"}`); err != nil {
		t.Fatal(err)
	}
}

// totp gives the person a TOTP secret, sealed as a setup leaves it, and
// leaves TOTP what the settings ask, which adding one's own needs.
func totp(t *testing.T, h http.Handler, db *sql.DB) string {
	t.Helper()
	// Set up through the API, on a Session of its own, so what is stored is
	// what the app server stored.
	setting(t, db, "totp")
	jar := session(t, db, person)
	setup := call(h, "POST", "/api/members/me/totp", map[string]any{}, "Cookie", jar)
	secret, _ := setup.body["secret"].(string)
	if setup.status != 200 || secret == "" {
		t.Fatalf("setup: %d %v", setup.status, setup.body)
	}
	if a := call(h, "POST", "/api/members/me/totp/verify", map[string]any{"code": code(secret, -1)}, "Cookie", jar); a.status != 204 {
		t.Fatalf("confirming: %d %v", a.status, a.body)
	}
	if _, err := db.Exec("DELETE FROM sessions"); err != nil {
		t.Fatal(err)
	}
	return secret
}

// session is a Session written straight in, as a cookie.
func session(t *testing.T, db *sql.DB, address string) string {
	t.Helper()
	token := common.Secret(16)
	now := time.Now().Unix()
	if _, err := db.Exec(`INSERT INTO sessions (id,user_id,kind,via,token_hash,created_at,expires_at)
		SELECT ?,id,'person','password',?,?,? FROM users WHERE email=?`, common.NewID("ses"), common.SessionHash(token), now, now+3600, address); err != nil {
		t.Fatal(err)
	}
	return common.CookieName + "=" + token
}

// code is the code of secret this many steps from now.
func code(secret string, steps int64) string {
	return common.TOTPCode(secret, common.TOTPStep(time.Now().Unix())+steps)
}

func sessions(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM sessions").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// notIn fails if a answered with a Session or a cookie, or one was written.
func notIn(t *testing.T, db *sql.DB, a routesAnswer) {
	t.Helper()
	if cookie(a) != "" || a.body["session_id"] != nil || sessions(t, db) != 0 {
		t.Fatalf("signed in too soon: %d %v, %d Sessions", a.status, a.body, sessions(t, db))
	}
}

// in fails unless a is the last step: a Session and its cookie.
func in(t *testing.T, h http.Handler, a routesAnswer) {
	t.Helper()
	if a.status != 200 || a.body["session_id"] == nil || cookie(a) == "" {
		t.Fatalf("not signed in: %d %v", a.status, a.body)
	}
	if me := myRow(h, "", "Cookie", cookie(a)); me.status != 200 || me.body["email"] != person {
		t.Fatalf("me: %d %v", me.status, me.body)
	}
}

// start is the password step, answering a step.
func start(t *testing.T, h http.Handler, db *sql.DB, next string) (string, routesAnswer) {
	t.Helper()
	a := call(h, "POST", "/api/sessions", map[string]any{"email": person, "password": password})
	if a.status != 200 || a.body["next"] != next {
		t.Fatalf("the password: %d %v, want %s", a.status, a.body, next)
	}
	notIn(t, db, a)
	step, _ := a.body["step"].(string)
	if len(step) < 40 {
		t.Fatalf("step %q", step)
	}
	return step, a
}

func step(h http.Handler, token string, fields map[string]any) routesAnswer {
	body := map[string]any{"step": token}
	for k, v := range fields {
		body[k] = v
	}
	return call(h, "POST", "/api/sessions", body)
}

// TOTP, and they have it: asked for a code, and only that.
func TestStepTOTP(t *testing.T) {
	h, db, mail := sealed(t, withMail...)
	secret := totp(t, h, db)
	token, a := start(t, h, db, "totp")
	if _, there := a.body["email"]; there {
		t.Fatalf("an emailed code offered: %v", a.body)
	}
	for _, factor := range []string{"email", "totp"} {
		if a := step(h, token, map[string]any{"factor": factor}); a.status != 401 {
			t.Fatalf("factor %s taken: %d %v", factor, a.status, a.body)
		}
	}
	in(t, h, step(h, token, map[string]any{"code": code(secret, 0)}))
	time.Sleep(50 * time.Millisecond)
	mail.mu.Lock()
	defer mail.mu.Unlock()
	if len(mail.sent) != 0 {
		t.Fatal("mail went out")
	}
}

// A person's own TOTP counts only while the settings ask for TOTP: with 2FA
// off the password is enough, and with email it is the emailed code, which
// their TOTP is no way round.
func TestOwnTOTPOnlyWhereAsked(t *testing.T) {
	t.Run("off", func(t *testing.T) {
		h, db, _ := sealed(t)
		totp(t, h, db)
		setting(t, db, "off")
		in(t, h, call(h, "POST", "/api/sessions", map[string]any{"email": person, "password": password}))
	})
	t.Run("email", func(t *testing.T) {
		h, db, mail := sealed(t)
		secret := totp(t, h, db)
		setting(t, db, "email")
		token, _ := start(t, h, db, "email")
		sent := mail.code(t, person)
		if a := step(h, token, map[string]any{"code": code(secret, 0)}); a.status != 401 {
			t.Fatalf("a TOTP code at the email step: %d %v", a.status, a.body)
		}
		in(t, h, step(h, token, map[string]any{"code": sent}))
	})
}

// Email: an emailed code, whatever they hold, and another on asking.
func TestStepEmail(t *testing.T) {
	h, db, mail := sealed(t)
	setting(t, db, "email")
	token, a := start(t, h, db, "email")
	if _, there := a.body["email"]; there {
		t.Fatalf("the answer still says email: %v", a.body)
	}
	sent := mail.code(t, person)
	if a := step(h, token, map[string]any{"code": "000000"}); a.status != 401 || a.body["error"] != "Invalid email or password." {
		t.Fatalf("a wrong code: %d %v", a.status, a.body)
	}
	if a := step(h, token, map[string]any{"factor": "totp"}); a.status != 401 {
		t.Fatalf("factor totp at the email step: %d %v", a.status, a.body)
	}
	in(t, h, step(h, token, map[string]any{"code": sent[:3] + "-" + sent[3:]}))
}

// An emailed code asked for again replaces the one before.
func TestStepEmailAgain(t *testing.T) {
	h, db, mail := sealed(t)
	setting(t, db, "email")
	token, _ := start(t, h, db, "email")
	first := mail.code(t, person)
	again := step(h, token, map[string]any{"factor": "email"})
	if again.status != 200 || again.body["next"] != "email" || again.body["step"] != token {
		t.Fatalf("%d %v", again.status, again.body)
	}
	notIn(t, db, again)
	second := mail.code(t, person)
	if first != second {
		if a := step(h, token, map[string]any{"code": first}); a.status != 401 {
			t.Fatalf("the code before: %d %v", a.status, a.body)
		}
	}
	in(t, h, step(h, token, map[string]any{"code": second}))
}

// TOTP, and they have none: set up now, and the first code saves it.
func TestStepSetup(t *testing.T) {
	h, db, _ := sealed(t)
	setting(t, db, "totp")
	token, a := start(t, h, db, "setup")
	secret, _ := a.body["secret"].(string)
	qr, _ := a.body["qr"].(string)
	if secret == "" || !strings.HasPrefix(qr, "data:image/svg+xml;base64,") {
		t.Fatalf("%v", a.body)
	}
	var saved sql.NullString
	var pending string
	db.QueryRow("SELECT totp_secret,totp_pending FROM users WHERE email=?", person).Scan(&saved, &pending)
	if saved.Valid || pending == "" || strings.Contains(pending, secret) {
		t.Fatalf("kept %v, pending %q", saved, pending)
	}
	first := code(secret, 0)
	in(t, h, step(h, token, map[string]any{"code": first}))
	db.QueryRow("SELECT totp_secret FROM users WHERE email=?", person).Scan(&saved)
	if !saved.Valid || strings.Contains(saved.String, secret) {
		t.Fatalf("kept %v", saved)
	}
	// The next sign-in asks for it, and the code that saved it is spent.
	if _, err := db.Exec("DELETE FROM sessions"); err != nil {
		t.Fatal(err)
	}
	token, _ = start(t, h, db, "totp")
	if a := step(h, token, map[string]any{"code": first}); a.status != 401 {
		t.Fatalf("the code that saved it: %d %v", a.status, a.body)
	}
}

// A wrong code saves nothing, and no emailed code stands in for setting up.
func TestStepSetupWrongCode(t *testing.T) {
	h, db, _ := sealed(t, withMail...)
	setting(t, db, "totp")
	token, _ := start(t, h, db, "setup")
	if a := step(h, token, map[string]any{"factor": "email"}); a.status != 401 {
		t.Fatalf("an emailed code in place of setting up: %d %v", a.status, a.body)
	}
	wrong := step(h, token, map[string]any{"code": "000000"})
	if wrong.status != 401 {
		t.Fatalf("%d %v", wrong.status, wrong.body)
	}
	notIn(t, db, wrong)
	var saved sql.NullString
	db.QueryRow("SELECT totp_secret FROM users WHERE email=?", person).Scan(&saved)
	if saved.Valid {
		t.Fatal("a wrong code saved it")
	}
}

// Off: signed in by the password.
func TestStepNone(t *testing.T) {
	h, db, _ := sealed(t)
	in(t, h, call(h, "POST", "/api/sessions", map[string]any{"email": person, "password": password}))
	if n := sessions(t, db); n != 1 {
		t.Fatalf("%d Sessions", n)
	}
}

// Single sign-on skips it all, whatever is required and whatever they hold.
func TestSSOSkipsTwoFactor(t *testing.T) {
	h, db, _ := sealed(t)
	totp(t, h, db)
	if _, err := db.Exec(`INSERT OR REPLACE INTO settings (key,value) VALUES ('sign_in','{"method":"sso","sso":{"issuer":"https://sso.example","client_id":"client"}}')`); err != nil {
		t.Fatal(err)
	}
	if a := ssoSignIn(h, person); a.status != 302 || cookie(a) == "" {
		t.Fatalf("%d %v", a.status, a.body)
	}
}

// A Session is not to be had by any later step without the password.
func TestNoStepWithoutThePassword(t *testing.T) {
	h, db, _ := sealed(t)
	secret := totp(t, h, db)
	for name, body := range map[string]map[string]any{
		"an invented token, a right code": {"step": common.Secret(32), "code": code(secret, 0)},
		"an invented token, a factor":     {"step": common.Secret(32), "factor": "email"},
	} {
		if a := call(h, "POST", "/api/sessions", body); a.status != 401 || a.body["error"] != "Invalid email or password." {
			t.Fatalf("%s: %d %v", name, a.status, a.body)
		}
	}
	// An address and a right code are no password.
	if a := call(h, "POST", "/api/sessions", map[string]any{"email": person, "code": code(secret, 0)}); a.status != 400 || a.body["error"] != "password is required." {
		t.Fatalf("a code alone: %d %v", a.status, a.body)
	}
	if a := call(h, "POST", "/api/sessions", map[string]any{"step": ""}); a.status != 400 {
		t.Fatalf("an empty token: %d %v", a.status, a.body)
	}
	notIn(t, db, routesAnswer{body: map[string]any{}})
}

// What is stored is the token's hash: reading the row gets nobody in.
func TestStepIsKeptHashed(t *testing.T) {
	h, db, _ := sealed(t)
	secret := totp(t, h, db)
	token, _ := start(t, h, db, "totp")
	var stored string
	var expires int64
	db.QueryRow("SELECT step_hash,step_expires_at FROM users WHERE email=?", person).Scan(&stored, &expires)
	if stored == "" || stored == token {
		t.Fatalf("stored %q", stored)
	}
	if left := expires - time.Now().Unix(); left < 590 || left > 600 {
		t.Fatalf("%d seconds", left)
	}
	if a := step(h, stored, map[string]any{"code": code(secret, 0)}); a.status != 401 {
		t.Fatalf("the stored hash as a token: %d %v", a.status, a.body)
	}
}

func TestStepExpires(t *testing.T) {
	h, db, _ := sealed(t)
	secret := totp(t, h, db)
	token, _ := start(t, h, db, "totp")
	if _, err := db.Exec("UPDATE users SET step_expires_at=? WHERE email=?", time.Now().Unix()-1, person); err != nil {
		t.Fatal(err)
	}
	a := step(h, token, map[string]any{"code": code(secret, 0)})
	if a.status != 401 {
		t.Fatalf("%d %v", a.status, a.body)
	}
	notIn(t, db, a)
}

// A step is good for one sign-in.
func TestStepIsSpent(t *testing.T) {
	h, db, _ := sealed(t)
	secret := totp(t, h, db)
	token, _ := start(t, h, db, "totp")
	in(t, h, step(h, token, map[string]any{"code": code(secret, 0)}))
	if a := step(h, token, map[string]any{"code": code(secret, 1)}); a.status != 401 {
		t.Fatalf("%d %v", a.status, a.body)
	}
	if n := sessions(t, db); n != 1 {
		t.Fatalf("%d Sessions", n)
	}
}

func TestUsedCodeIsRefused(t *testing.T) {
	h, db, _ := sealed(t)
	secret := totp(t, h, db)
	used := code(secret, 0)
	token, _ := start(t, h, db, "totp")
	in(t, h, step(h, token, map[string]any{"code": used}))
	if _, err := db.Exec("DELETE FROM sessions"); err != nil {
		t.Fatal(err)
	}
	token, _ = start(t, h, db, "totp")
	a := step(h, token, map[string]any{"code": used})
	if a.status != 401 || a.body["error"] != "Invalid email or password." {
		t.Fatalf("%d %v", a.status, a.body)
	}
	notIn(t, db, a)
}

func TestDrift(t *testing.T) {
	for _, c := range []struct {
		name  string
		steps int64
		lands bool
	}{{"one behind", -1, true}, {"one ahead", 1, true}, {"two behind", -2, false}, {"two ahead", 2, false}} {
		t.Run(c.name, func(t *testing.T) {
			h, db, _ := sealed(t)
			secret := totp(t, h, db)
			// Whatever setting up used, this code's step is free.
			if _, err := db.Exec("UPDATE users SET totp_used_step=NULL WHERE email=?", person); err != nil {
				t.Fatal(err)
			}
			token, _ := start(t, h, db, "totp")
			a := step(h, token, map[string]any{"code": code(secret, c.steps)})
			if c.lands {
				in(t, h, a)
			} else if a.status != 401 {
				t.Fatalf("%d %v", a.status, a.body)
			}
		})
	}
}

// The fifth wrong code spends the step, TOTP or emailed: the right one after it
// is declined, and the password has to be given again.
func TestFifthWrongCodeSpendsTheStep(t *testing.T) {
	check := func(t *testing.T, h http.Handler, db *sql.DB, token, right string) {
		t.Helper()
		// Four tries already made: the sign-in limit stops a fifth inside a
		// minute before the count does.
		if _, err := db.Exec("UPDATE users SET code_tries=4 WHERE email=?", person); err != nil {
			t.Fatal(err)
		}
		if a := step(h, token, map[string]any{"code": "000000"}); a.status != 401 {
			t.Fatalf("the fifth: %d %v", a.status, a.body)
		}
		var stepHash, codeHash sql.NullString
		db.QueryRow("SELECT step_hash,code_hash FROM users WHERE email=?", person).Scan(&stepHash, &codeHash)
		if stepHash.Valid || codeHash.Valid {
			t.Fatalf("not spent: %v %v", stepHash, codeHash)
		}
		a := step(h, token, map[string]any{"code": right})
		if a.status != 401 {
			t.Fatalf("the right code after five: %d %v", a.status, a.body)
		}
		notIn(t, db, a)
	}
	t.Run("totp", func(t *testing.T) {
		h, db, _ := sealed(t)
		secret := totp(t, h, db)
		token, _ := start(t, h, db, "totp")
		check(t, h, db, token, code(secret, 0))
	})
	t.Run("email", func(t *testing.T) {
		h, db, mail := sealed(t)
		setting(t, db, "email")
		token, _ := start(t, h, db, "email")
		check(t, h, db, token, mail.code(t, person))
	})
}

// The fifth try still counts when it is right, and asking for another code
// buys no more of them.
func TestTriesSurviveANewCode(t *testing.T) {
	h, db, mail := sealed(t)
	setting(t, db, "email")
	token, _ := start(t, h, db, "email")
	mail.code(t, person)
	if _, err := db.Exec("UPDATE users SET code_tries=4 WHERE email=?", person); err != nil {
		t.Fatal(err)
	}
	if a := step(h, token, map[string]any{"factor": "email"}); a.status != 200 {
		t.Fatalf("%d %v", a.status, a.body)
	}
	var tries int
	db.QueryRow("SELECT code_tries FROM users WHERE email=?", person).Scan(&tries)
	if tries != 4 {
		t.Fatalf("%d tries", tries)
	}
	in(t, h, step(h, token, map[string]any{"code": mail.code(t, person)}))
}

// A person the sign-in cannot land on is refused at the password, and sent
// nothing.
func TestDisabledGetsNoStep(t *testing.T) {
	h, db, mail := sealed(t)
	setting(t, db, "email")
	if _, err := db.Exec("UPDATE users SET disabled_at=1 WHERE email=?", person); err != nil {
		t.Fatal(err)
	}
	a := call(h, "POST", "/api/sessions", map[string]any{"email": person, "password": password})
	if a.status != 403 || a.body["step"] != nil {
		t.Fatalf("%d %v", a.status, a.body)
	}
	time.Sleep(50 * time.Millisecond)
	mail.mu.Lock()
	defer mail.mu.Unlock()
	if len(mail.sent) != 0 {
		t.Fatal("mail went out")
	}
}

// A reset person is asked at their next sign-in what the settings ask.
func TestResetPromptsAtNextSignIn(t *testing.T) {
	h, db, _ := sealed(t)
	totp(t, h, db)
	setting(t, db, "totp")
	owner := session(t, db, "owner@example.com")
	mine := session(t, db, person)
	var id string
	db.QueryRow("SELECT id FROM users WHERE email=?", person).Scan(&id)
	if a := call(h, "DELETE", "/api/members/"+id+"/totp", nil, "Cookie", owner); a.status != 204 {
		t.Fatalf("%d %v", a.status, a.body)
	}
	if me := myRow(h, "", "Cookie", mine); me.status != 200 || me.body["totp"] != false {
		t.Fatalf("their Session: %d %v", me.status, me.body)
	}
	if _, err := db.Exec("DELETE FROM sessions"); err != nil {
		t.Fatal(err)
	}
	start(t, h, db, "setup")
}

// Your own TOTP is added only while the settings ask for TOTP, and taken
// off whenever.
func TestOwnTOTP(t *testing.T) {
	h, db, _ := sealed(t, withMail...)
	jar := session(t, db, person)
	me := myRow(h, "", "Cookie", jar)
	if me.body["totp"] != false {
		t.Fatalf("me: %v", me.body)
	}
	if _, there := me.body["email_codes"]; there {
		t.Fatalf("me still has email_codes: %v", me.body)
	}
	for _, method := range []string{"off", "email"} {
		setting(t, db, method)
		if a := call(h, "POST", "/api/members/me/totp", map[string]any{}, "Cookie", jar); a.status != 409 || a.body["error"] != "TOTP requires two_factor.method totp." {
			t.Fatalf("%s: %d %v", method, a.status, a.body)
		}
	}
	setting(t, db, "totp")
	if a := call(h, "POST", "/api/members/me/totp/verify", map[string]any{"code": "123456"}, "Cookie", jar); a.status != 409 {
		t.Fatalf("a code with no secret: %d %v", a.status, a.body)
	}
	setup := call(h, "POST", "/api/members/me/totp", map[string]any{}, "Cookie", jar)
	secret, _ := setup.body["secret"].(string)
	if setup.status != 200 || secret == "" || !strings.HasPrefix(setup.body["qr"].(string), "data:image/svg+xml;base64,") {
		t.Fatalf("%d %v", setup.status, setup.body)
	}
	if a := call(h, "POST", "/api/members/me/totp/verify", map[string]any{"code": "000000"}, "Cookie", jar); a.status != 400 || a.body["error"] != "code does not match the TOTP secret." {
		t.Fatalf("a wrong code: %d %v", a.status, a.body)
	}
	if me := myRow(h, "", "Cookie", jar); me.body["totp"] != false {
		t.Fatalf("a wrong code saved it: %v", me.body)
	}
	if a := call(h, "POST", "/api/members/me/totp/verify", map[string]any{"code": code(secret, 0)}, "Cookie", jar); a.status != 204 {
		t.Fatalf("%d %v", a.status, a.body)
	}
	if me := myRow(h, "", "Cookie", jar); me.body["totp"] != true {
		t.Fatalf("me: %v", me.body)
	}
	if a := call(h, "POST", "/api/members/me/totp", map[string]any{}, "Cookie", jar); a.status != 409 || a.body["error"] != "TOTP is already enabled." {
		t.Fatalf("a second: %d %v", a.status, a.body)
	}
	// Taken off while TOTP is what the settings ask: the next sign-in sets it
	// up again.
	if a := call(h, "DELETE", "/api/members/me/totp", nil, "Cookie", jar); a.status != 204 {
		t.Fatalf("removing: %d %v", a.status, a.body)
	}
	if me := myRow(h, "", "Cookie", jar); me.body["totp"] != false {
		t.Fatalf("me: %v", me.body)
	}
	if a := call(h, "POST", "/api/members/me/totp", map[string]any{}); a.status != 401 {
		t.Fatalf("signed out: %d %v", a.status, a.body)
	}
}

// Single sign-on is trusted with what the member reaches, not their account.
func TestOwnTwoFactorNotOverSSO(t *testing.T) {
	h, db, _ := sealed(t)
	setting(t, db, "totp")
	jar := session(t, db, person)
	if _, err := db.Exec("UPDATE sessions SET via='sso'"); err != nil {
		t.Fatal(err)
	}
	if a := call(h, "POST", "/api/members/me/totp", map[string]any{}, "Cookie", jar); a.status != 403 {
		t.Fatalf("%d %v", a.status, a.body)
	}
	if a := call(h, "PATCH", "/api/members/me", map[string]any{"first_name": "P", "last_name": ""}, "Cookie", jar); a.status != 403 {
		t.Fatalf("%d %v", a.status, a.body)
	}
}

// Your own TOTP comes off whatever the settings ask; where they ask for TOTP,
// the next sign-in sets it up again.
func TestRemovingOwnTOTP(t *testing.T) {
	for _, c := range []struct{ method, next string }{{"totp", "setup"}, {"email", "email"}, {"off", ""}} {
		t.Run(c.method, func(t *testing.T) {
			h, db, _ := sealed(t, withMail...)
			totp(t, h, db)
			setting(t, db, c.method)
			if a := call(h, "DELETE", "/api/members/me/totp", nil, "Cookie", session(t, db, person)); a.status != 204 {
				t.Fatalf("%d %v", a.status, a.body)
			}
			if _, err := db.Exec("DELETE FROM sessions"); err != nil {
				t.Fatal(err)
			}
			if c.next == "" {
				in(t, h, call(h, "POST", "/api/sessions", map[string]any{"email": person, "password": password}))
				return
			}
			start(t, h, db, c.next)
		})
	}
}

// Adding a member sends nothing, and the password given is the way in.
func TestAddingAMemberSendsNoMail(t *testing.T) {
	h, db, mail := appServer(t, withMail...)
	owner := session(t, db, "owner@example.com")
	a := call(h, "POST", "/api/members", map[string]any{"email": person, "role": "operator", "password": password}, "Cookie", owner)
	if a.status != 201 || a.body["delivered"] != nil {
		t.Fatalf("%d %v", a.status, a.body)
	}
	time.Sleep(50 * time.Millisecond)
	mail.mu.Lock()
	sent := len(mail.sent)
	mail.mu.Unlock()
	if sent != 0 {
		t.Fatal("mail went out")
	}
	in(t, h, call(h, "POST", "/api/sessions", map[string]any{"email": person, "password": password}))
}

// A member removed is gone with their account: adding them back is a new
// account, with the new password.
func TestAddingBackAMemberRemoved(t *testing.T) {
	h, db, _ := appServer(t)
	member(t, db, person)
	owner := session(t, db, "owner@example.com")
	var id string
	db.QueryRow("SELECT id FROM users WHERE email=?", person).Scan(&id)
	if a := call(h, "DELETE", "/api/members/"+id, nil, "Cookie", owner); a.status != 204 {
		t.Fatalf("%d %v", a.status, a.body)
	}
	if n := accounts(t, db); n != 1 {
		t.Fatalf("%d accounts left", n)
	}
	if a := call(h, "POST", "/api/members", map[string]any{"email": person, "password": "another long password"}, "Cookie", owner); a.status != 201 || a.body["user_id"] == id {
		t.Fatalf("%d %v", a.status, a.body)
	}
	in(t, h, call(h, "POST", "/api/sessions", map[string]any{"email": person, "password": "another long password"}))
}
