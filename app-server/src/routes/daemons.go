// Daemon: is /api/daemon: what a Device's daemon calls to join and
// to stay connected, named for the caller rather than for the Device it
// becomes. Both sit outside the session check: the daemon has no cookie and,
// at join, no id.

package routes

import (
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// Daemon is /api/daemon.
type Daemon struct {
	DB     *sql.DB
	Hub    *common.Hub
	Limits *common.Limits
	// ServerPublicKey is the public half of the key this app server signs
	// its releases with, which a Device is given as it joins and as it
	// connects, and keeps: it takes an update only from a manifest this key
	// signed.
	ServerPublicKey string
}

// Register adds the routes.
func (d *Daemon) Register(handle common.Handle) {
	handle("/api/daemon", func(w http.ResponseWriter, r *http.Request) error {
		if r.Method != http.MethodPost {
			return daemonNoRoute
		}
		return d.join(w, r)
	})
	handle("/api/daemon/{device}/connect", func(w http.ResponseWriter, r *http.Request) error {
		if r.Method != http.MethodGet {
			return daemonNoRoute
		}
		return d.socket(w, r)
	})
}

var daemonNoRoute = common.NotFound("Endpoint")

var notACode = common.NotFound("Join code")

// join is the only unauthenticated write. The code is the credential.
func (d *Daemon) join(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c := common.From(ctx)
	if err := d.Limits.JoinIP.Take(c.IP); err != nil {
		return err
	}
	b, err := common.ParseBody(c.Body)
	if err != nil {
		return err
	}
	// The code as typed, or the number it is.
	typed := ""
	if n, number := b["code"].(json.Number); number {
		typed = n.String()
	} else if typed, err = b.MustText("code", 40); err != nil {
		return err
	}
	// With or without its dashes. What is not a code is not looked up, and
	// is refused as one not found is.
	code, isCode := common.JoinCode(typed)
	var j *data.DaemonCode
	if isCode {
		if j, err = data.DaemonCodeOf(ctx, d.DB, code); err != nil {
			return err
		}
	}
	found := j != nil
	// From here a refusal is in the trail.
	c.Trailed = found
	// A temporary code is deleted the moment it is redeemed, by a join it
	// refuses too, or a refusal would be a way to test codes without joining.
	// The delete is what redeems it: of two joins at once, one finds it gone.
	// So is a permanent code made for one install, which alone expires.
	once := found && (j.Kind == "temporary" || j.Expires != never)
	if once {
		redeemed, err := data.DaemonCodeRedeem(ctx, d.DB, code)
		if err != nil {
			return err
		}
		if !redeemed {
			return notACode
		}
	}
	if !found || (once && j.Expires <= common.Now()) {
		return notACode
	}
	// The code's kind decides what joining is, never the daemon: a temporary
	// code only ever starts a session, and a permanent one only ever
	// installs. Checked here as well as by the daemon, so no build of it gets
	// round it.
	session := j.Kind == "temporary"
	if session && b["installed"] == true {
		return common.Requires("A temporary code", "installed false")
	}
	if !session && b["installed"] != true {
		return common.Requires("A permanent code", "installed true")
	}

	// A session is its issuer's, and starts nothing once they are no longer
	// let in: disabled, outside their time frame, or Limited, which issues no
	// code.
	if session {
		role, f, member, err := data.DaemonIssuer(ctx, d.DB, j.Issuer.String)
		if err != nil {
			return err
		}
		if !member || role == common.Limited || f.Outside(common.Now()) != "" {
			return notACode
		}
	}

	os, _ := b["os"].(string)
	if os != "windows" && os != "linux" {
		return common.MustBe("os", common.OneOf("windows", "linux"))
	}
	// The Device joins the Segment the code names, on the Policy it names:
	// every code names both. A session is in them too.
	// Named after its computer, and a name is unique among the live Devices:
	// a taken one joins as the first free "<name> (1)".
	hostname, err := b.MustText("hostname", 120)
	if err != nil {
		return err
	}
	taken, err := data.DaemonNamesTaken(ctx, d.DB, hostname)
	if err != nil {
		return err
	}
	name := hostname
	for i := 1; taken[name]; i++ {
		name = fmt.Sprintf("%s (%d)", hostname, i)
	}

	text := func(f string, max int, required bool) (any, error) {
		v, present, err := b.Text(f, max, required)
		if err != nil || (!present && v == "") {
			return nil, err
		}
		return v, nil
	}
	osVersion, err := text("osVersion", 80, false)
	if err != nil {
		return err
	}
	arch, err := text("arch", 40, true)
	if err != nil {
		return err
	}
	version, err := text("vsmachineVersion", 40, false)
	if err != nil {
		return err
	}
	publicKey, err := text("publicKey", 500, true)
	if err != nil {
		return err
	}
	runAs := "user"
	if b["runAs"] == "system" {
		runAs = "system"
	}
	id := common.NewID("mch")
	installed := 1
	if session {
		installed = 0
	}
	// A session is its issuer's: nobody else reaches it until it is installed.
	// An install is nobody's, in the code's Segment.
	var owner any
	var segment any = j.Segment.String
	if session && j.Issuer.Valid {
		owner = j.Issuer.String
	}
	if err := data.DaemonDeviceCreate(ctx, d.DB, data.DaemonDeviceNew{
		ID: id, Name: name, Hostname: hostname, OS: os, OSVersion: osVersion, Arch: arch, Version: version, PublicKey: publicKey,
		Installed: installed, RunAs: runAs, PolicyID: j.Policy, OwnerID: owner, SegmentID: segment,
		CreatedAt: common.Now(), PublicIP: c.IP, JoinCode: code,
	}); err != nil {
		return err
	}
	// Recorded as the request it is, by the Device that sent it.
	c.Trailed, c.ActorType = true, "system"
	return common.JSON(w, http.StatusOK, struct {
		DeviceID        string `json:"deviceId"`
		ServerPublicKey string `json:"serverPublicKey,omitempty"`
	}{id, d.ServerPublicKey})
}

// connectDomain is what a connect's signature is for, and nothing else:
// signed in front of the Device's id and the time, so no other signature its
// key makes can be taken for one. Written twice, here and in
// vsmachine/src/device/app_server.go.
const connectDomain = "viewscale-connect-1"

// connectSkew is how far a connect's time may be from the app server's.
const connectSkew = 300

// socket is the Device's one connection, signed before it is opened: the
// Device's id and the time, with the key it enrolled, so nothing is opened
// for anybody who only knows the id.
func (d *Daemon) socket(w http.ResponseWriter, r *http.Request) error {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return common.ErrUpgrade
	}
	ctx := r.Context()
	deviceID := r.PathValue("device")
	m, err := data.DaemonDeviceOf(ctx, d.DB, deviceID)
	if err != nil {
		return err
	}
	// Deleted is answered before the signature, as an id never issued is, so
	// nothing tells the two apart. Archived is told only once the signature
	// holds: its socket is taken and closed with 4410.
	if m == nil {
		return common.NotFoundAs(http.StatusGone, "Device")
	}
	at := r.Header.Get("X-Device-Time")
	if !signedBy(m.PublicKey, connectDomain+"\n"+m.ID+"\n"+at, r.Header.Get("X-Device-Signature")) {
		return common.ErrSignature
	}
	t, err := strconv.ParseInt(at, 10, 64)
	if err != nil || strings.ContainsAny(at, "+-") || abs(time.Now().Unix()-t) > connectSkew {
		return common.ErrClock
	}
	// What the computer says it is, which is recorded as the socket is taken.
	var facts map[string]any
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(r.Header.Get("X-Device-Facts"), "="))
	if err != nil || json.Unmarshal(raw, &facts) != nil || facts == nil {
		return common.Required("hostname, os and arch")
	}
	common.From(ctx).Unrecorded = true
	// The release this app server runs, which the Device compares with its own
	// and updates to when they differ.
	if common.Version != "" {
		w.Header().Set("X-ViewScale-Version", common.Version)
	}
	// The key its releases are signed with, for a Device that joined before
	// it was given one at joining. One that holds a key keeps it.
	if d.ServerPublicKey != "" {
		w.Header().Set("X-ViewScale-Server-Public-Key", d.ServerPublicKey)
	}
	return d.Hub.ConnectDaemon(w, r, common.Connect{DeviceID: m.ID, IP: common.From(ctx).IP, Facts: facts, Archived: m.Archived.Valid})
}

// signedBy is whether the Device's enrolled key signed message.
func signedBy(publicKey, message, signature string) bool {
	key, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(publicKey, "="))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(signature, "="))
	if err != nil {
		return false
	}
	return ed25519.Verify(key, []byte(message), sig)
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}
