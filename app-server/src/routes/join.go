// Joincodes: is /api/join-codes: the codes a computer joins with.
//
// Joinscript: is /join.ps1 and /join.sh, the install scripts, with a
// join code written in when the query string carries one, so the line a
// person pastes is the line they can read; and /api/daemon/join-codes?code=,
// whether a code is live, for the join page. Both are a joining computer's, so
// they sit with the rest of what Devices call.

package routes

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// Joincodes is the join codes.
type Joincodes struct {
	DB *sql.DB
}

// Register adds the routes.
func (j *Joincodes) Register(handle common.Handle) {
	handle("/api/join-codes", j.codes)
	handle("/api/join-codes/{code}", j.codes)
}

// never is when a permanent code expires: the column is NOT NULL, so it is
// given a date far enough out to be a placeholder rather than a deadline.
const never = 4102444800 // 2100-01-01

func (j *Joincodes) codes(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, j.DB, r, common.Operator)
	if err != nil {
		return err
	}
	code := r.PathValue("code")
	switch {
	// A temporary code is its issuer's alone, whatever their role: nobody
	// else, an admin included, is shown it or may cancel it. Below admin, a
	// member is shown a permanent code only where it seats a Segment they are
	// let into.
	case r.Method == http.MethodGet && code == "":
		if err := data.JoinCodesSweep(ctx, j.DB, common.Now()); err != nil {
			return err
		}
		return common.ListAnswer(ctx, w, r, j.DB, data.JoinCodeList(c, c.Role.Rank() >= common.Admin.Rank()))
	case r.Method == http.MethodPost && code == "":
		return j.issue(w, r, c)
	case r.Method == http.MethodDelete && code != "":
		return j.cancel(w, r, c, code)
	}
	return common.NotAllowed()
}

// issue is a new code, naming the Segment its Devices join and the Policy
// they take, both required. A temporary code starts a session in that
// Segment, and any member may issue one. A permanent code installs, Device
// after Device, never expires, and is a Power User's. A code names where
// Devices go, never whose they are: whose a Device is, is set on the Device.
func (j *Joincodes) issue(w http.ResponseWriter, r *http.Request, c *common.Caller) error {
	ctx := r.Context()
	b, err := common.ParseBody(common.From(ctx).Body, "kind", "label", "segment_id", "policy_id")
	if err != nil {
		return err
	}
	kind := "temporary"
	if v, ok := b["kind"]; ok && v != nil {
		kind, _ = v.(string)
	}
	if kind != "temporary" && kind != "permanent" {
		return common.MustBe("kind", common.OneOf("temporary", "permanent"))
	}
	if kind == "permanent" {
		if err := c.Need(common.Power); err != nil {
			return err
		}
	}
	segment, _, err := common.Ref(ctx, j.DB, b, "segment_id", common.Optional)
	if err != nil {
		return err
	}
	if segment == nil {
		return common.Required("segment_id")
	}
	policy, _, err := common.Ref(ctx, j.DB, b, "policy_id", common.Optional)
	if err != nil {
		return err
	}
	if policy == nil {
		return common.Required("policy_id")
	}
	// The Policy is set on every Device the code seats, so below admin it is
	// one the issuer was given.
	if err := c.MayName(ctx, j.DB, *policy); err != nil {
		return err
	}
	// One the issuer is not let into is not there to them, as moving a
	// Device into it is not.
	in, err := c.InSegment(ctx, j.DB, *segment)
	if err != nil {
		return err
	}
	if !in {
		return common.NotFound("Segment")
	}

	// Six digits, single use, dead in fifteen minutes; or nine, spent by
	// nobody, meant to seat a whole fleet. The lengths keep the two apart.
	// The web app shows them in groups of three, which is what a person
	// reads back off a screen without losing their place.
	made := int64(0)
	for range 8 {
		try := common.NewJoinCode(kind == "permanent")
		clash, err := data.JoinCodeTaken(ctx, j.DB, try)
		if err != nil {
			return err
		}
		if !clash {
			made = try
			break
		}
	}
	if made == 0 {
		return common.ErrTryAgain
	}
	expires := int64(never)
	if kind == "temporary" {
		expires = common.Now() + 900
	}
	label, err := b.OptText("label", 120)
	if err != nil {
		return err
	}
	// Sent as text, it is kept trimmed, empty included; absent or null is
	// none.
	var labelV any
	if _, text := b["label"].(string); text {
		labelV = label
	}
	if err := data.JoinCodeCreate(ctx, j.DB, data.JoinCodeNew{
		Code: made, Label: labelV, SegmentID: *segment, PolicyID: *policy,
		IssuerID: c.UserID, Kind: kind, CreatedAt: common.Now(), Expires: expires,
	}); err != nil {
		return err
	}
	return common.JSON(w, http.StatusCreated, struct {
		Code      int64  `json:"code"`
		ExpiresAt int64  `json:"expires_at"`
		Kind      string `json:"kind"`
	}{made, expires, kind})
}

// cancel takes a code away. A redeemed temporary code is gone, so cancelling
// one is a 404, and so is somebody else's: it is not there to them. So is a
// permanent one seating a Segment the member is not let into. A permanent
// one they are shown is a Power User's to cancel, as it is to issue.
func (j *Joincodes) cancel(w http.ResponseWriter, r *http.Request, c *common.Caller, typed string) error {
	ctx := r.Context()
	gone := common.NotFound("Join code")
	code, ok := common.JoinCode(typed)
	if !ok {
		return gone
	}
	held, err := data.JoinCodeOf(ctx, j.DB, code)
	if err != nil {
		return err
	}
	if held == nil {
		return gone
	}
	if held.Kind == "temporary" && held.Issuer.String != c.UserID {
		return gone
	}
	if held.Kind == "permanent" {
		in, err := c.InSegment(ctx, j.DB, held.Seat)
		if err != nil {
			return err
		}
		if !in {
			return gone
		}
		if err := c.Need(common.Power); err != nil {
			return err
		}
	}
	if err := data.JoinCodeDelete(ctx, j.DB, code); err != nil {
		return err
	}
	return common.Empty(w)
}

// Joinscript is the scripts and the check.
type Joinscript struct {
	DB     *sql.DB
	Site   *common.Site
	Limits *common.Limits
}

// Register adds the routes.
// The scripts come in the downloads folder and are served only from here,
// written in, never as the files they are.
func (j *Joinscript) Register(handle common.Handle) {
	j.Site.Move("/api/daemon/downloads/join.ps1", "/join.ps1")
	j.Site.Move("/api/daemon/downloads/join.sh", "/join.sh")
	handle("/join.ps1", j.script)
	handle("/join.sh", j.script)
	handle("/api/daemon/join-codes", j.check)
}

// script is what each script falls back to when nothing gave it a code, and
// what that becomes once one has. The code is written into the fallback
// rather than put in front as an assignment, so an environment variable
// still wins and the script reads the same either way.
type script struct {
	reads     string
	written   func(code string) string
	appServer string
	at        func(url string) string
	// asks is the script's question for a code, and askAgain the same question
	// where the code in the link was not one.
	asks, askAgain string
}

var scripts = map[string]script{
	"/join.ps1": {
		reads:     "else { $args[0] }",
		written:   func(code string) string { return "else { '" + code + "' }" },
		appServer: "else { 'https://app.view-scale.com' }",
		at:        func(url string) string { return "else { '" + url + "' }" },
		asks:      "Read-Host 'Join code (123-456, or 123-456-789)'",
		askAgain:  "Read-Host 'Code was incorrect. Enter a new one (123-456, or 123-456-789)'",
	},
	"/join.sh": {
		reads:     "${VSMACHINE_CODE:-${1:-}}",
		written:   func(code string) string { return "${VSMACHINE_CODE:-${1:-" + code + "}}" },
		appServer: "${VSMACHINE_APP_SERVER:-https://app.view-scale.com}",
		at:        func(url string) string { return "${VSMACHINE_APP_SERVER:-" + url + "}" },
		asks:      "printf 'Join code: '",
		askAgain:  "printf 'Code was incorrect. Enter a new one: '",
	},
}

func (j *Joinscript) script(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return common.NotAllowed()
	}
	path := "/" + strings.TrimPrefix(r.URL.Path, "/")
	s, ok := scripts[path]
	if !ok {
		return common.NotFound("Script")
	}
	body, err := j.Site.Read(path)
	if err != nil {
		return common.NotFound("Script")
	}
	// The app server the script was fetched from is the one the Device joins,
	// not the one written in the file: a code from dev joins dev.
	text := strings.Replace(string(body), s.appServer, s.at(common.Reached(r)), 1)
	// Written in as its digits, never looked up: a script that answered
	// differently for a live code was a way to test codes without limit.
	if typed := r.URL.Query().Get("code"); typed != "" {
		if asked, ok := common.JoinCode(typed); ok {
			text = strings.Replace(text, s.reads, s.written(strconv.FormatInt(asked, 10)), 1)
		} else {
			text = strings.Replace(text, s.asks, s.askAgain, 1)
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, err = w.Write([]byte(text))
	return err
}

// check is whether a code would be taken at the join, for the join page to
// show the script or say it would not. Counted against the join's own limit,
// so it is no faster a way to test codes than joining.
func (j *Joinscript) check(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return common.NotAllowed()
	}
	if err := common.Known(r.URL, "code"); err != nil {
		return err
	}
	if err := j.Limits.JoinIP.Take(common.Network(common.From(r.Context()).IP)); err != nil {
		return err
	}
	live := false
	if asked, ok := common.JoinCode(r.URL.Query().Get("code")); ok {
		// Counted with the join's misses, as it tests codes as a join does.
		sixDigits := asked < 1_000_000
		if sixDigits && j.Limits.JoinMiss.Spent("") {
			return common.ErrTooMany
		}
		kind, expires, found, err := data.JoinCodeExpiry(r.Context(), j.DB, asked)
		if err != nil {
			return err
		}
		if sixDigits && !found {
			_ = j.Limits.JoinMiss.Take("")
		}
		live = found && (kind != "temporary" || expires > common.Now())
	}
	return common.JSON(w, http.StatusOK, map[string]bool{"live": live})
}
