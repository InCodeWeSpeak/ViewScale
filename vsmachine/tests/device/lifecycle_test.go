package device_test

import (
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"context"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/device"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/policy"
)

// A Device connects and says what Policy it holds, once, and again only when
// that changes at the computer: there is no heartbeat.
func TestConnectsAndReports(t *testing.T) {
	a := newAppServer(t)
	r := runDaemon(t, a, device.Installed)
	a.connection(t)
	a.next(t, "policy.state")
	// The command line turning updates off writes the file and tells the
	// daemon nothing.
	policy.Open(r.keys.Dir).Change(func(f *policy.File) { f.AcceptsUpdates = false })
	changed := a.next(t, "policy.state")
	var state wire.PolicyStateParams
	json.Unmarshal(changed.Params, &state)
	if state.AcceptsUpdates {
		t.Fatalf("said %s", changed.Params)
	}
	time.Sleep(3 * time.Second)
	n := 0
	for _, m := range a.methods() {
		if m == "policy.state" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("said %v", a.methods())
	}
	r.stillRunning(t, 200*time.Millisecond)
}

// A socket the app server drops is dialled again, and the Device says what
// it holds on the new one.
func TestReconnects(t *testing.T) {
	a := newAppServer(t)
	r := runDaemon(t, a, device.Installed)
	first := a.connection(t)
	a.next(t, "policy.state")
	first.closeWith(1000)
	a.connection(t)
	a.next(t, "policy.state")
	if calls, _ := r.services.calls(); slices.Contains(calls, "Uninstall") || slices.Contains(calls, "UninstallSelf") {
		t.Fatalf("a dropped socket removed the Device: %v", calls)
	}
}

// Archived while connected, the Device is closed with 4410: its key goes
// first, then its service, and it ends without telling the app server
// anything more.
func TestArchivedRemovesItselfKeyFirst(t *testing.T) {
	a := newAppServer(t)
	r := runDaemon(t, a, device.Installed)
	c := a.connection(t)
	a.next(t, "policy.state")
	c.closeWith(4410)
	if code := r.end(t); code != 0 {
		t.Fatalf("ended %d", code)
	}
	calls, held := r.services.calls()
	at := slices.Index(calls, "Uninstall")
	if at < 0 {
		t.Fatalf("the service was not removed: %v", calls)
	}
	if held[at] {
		t.Fatal("the service was removed while the key was still on disk")
	}
	if r.keys.Installed() {
		t.Fatal("the key outlived the Device")
	}
	if slices.Contains(a.methods(), "device.ending") {
		t.Fatal("an archived Device said it was ending")
	}
}

// A 410 at the upgrade is counted, not obeyed: a database restored to an
// older copy says the same, so the Device keeps dialling and removes nothing.
func TestGoneIsNotObeyedAtOnce(t *testing.T) {
	a := newAppServer(t)
	a.refuseWith(http.StatusGone)
	r := runDaemon(t, a, device.Installed)
	deadline := time.Now().Add(10 * time.Second)
	for a.dialled() < 2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if a.dialled() < 2 {
		t.Fatal("the Device stopped dialling after a 410")
	}
	r.stillRunning(t, 100*time.Millisecond)
	if calls, _ := r.services.calls(); slices.Contains(calls, "Uninstall") {
		t.Fatalf("a 410 removed the Device: %v", calls)
	}
	if !r.keys.Installed() {
		t.Fatal("a 410 removed the key")
	}
}

// Uninstall runs the daemon just long enough to say so: once connected it
// says device.ending, uninstalled, forgets its key and ends. It never checks
// for an update meanwhile.
func TestUninstallSaysSoThenForgets(t *testing.T) {
	a := newAppServer(t)
	r := runDaemon(t, a, device.Uninstalling)
	a.connection(t)
	ending := a.next(t, "device.ending")
	var p wire.EndingParams
	json.Unmarshal(ending.Params, &p)
	if p.Reason != "uninstalled" {
		t.Fatalf("ending said %q", p.Reason)
	}
	if code := r.end(t); code != 0 {
		t.Fatalf("ended %d", code)
	}
	if r.keys.Installed() {
		t.Fatal("the key outlived the uninstall")
	}
	if calls, _ := r.services.calls(); slices.ContainsFunc(calls, updating) {
		t.Fatalf("an uninstall checked for an update: %v", calls)
	}
}

// updating is a call that asked for an update.
func updating(call string) bool { return strings.HasPrefix(call, "UpdateTo") }

// An install updates when the app server says, as it takes the connect, a
// release other than the one running; a temporary session runs the build it
// started with whatever the app server says.
func TestOnlyAnInstallUpdates(t *testing.T) {
	a := newAppServer(t)
	a.version = "0.999.0"
	installed := runDaemon(t, a, device.Installed)
	a.connection(t)
	a.next(t, "policy.state")
	waitFor(t, "the install to update", func() bool {
		calls, _ := installed.services.calls()
		return slices.Contains(calls, "UpdateTo 0.999.0")
	})

	b := newAppServer(t)
	b.version = "0.999.0"
	session := runDaemon(t, b, device.Temporary)
	b.connection(t)
	b.next(t, "policy.state")
	time.Sleep(200 * time.Millisecond)
	if calls, _ := session.services.calls(); slices.ContainsFunc(calls, updating) {
		t.Fatalf("a session asked for an update: %v", calls)
	}
}

// An install on the release the app server says, or told none, asks nothing:
// the manifest is fetched only when the versions differ.
func TestSameVersionAsksNothing(t *testing.T) {
	for _, version := range []string{"test", ""} {
		a := newAppServer(t)
		a.version = version
		r := runDaemon(t, a, device.Installed)
		a.connection(t)
		a.next(t, "policy.state")
		time.Sleep(200 * time.Millisecond)
		if calls, _ := r.services.calls(); slices.ContainsFunc(calls, updating) {
			t.Fatalf("told %q, asked for an update: %v", version, calls)
		}
	}
}

// Install from the Connect page hands a temporary session to the computer's
// service: the identity goes to the elevated copy, and the session ends
// telling the app server nothing, since the service now holds the same
// Device. A session that said its window closed here had the Device archived,
// and the new service then removed itself.
func TestInstallHandsOffWithoutEnding(t *testing.T) {
	a := newAppServer(t)
	r := runDaemon(t, a, device.Temporary)
	c := a.connection(t)
	a.next(t, "policy.state")
	// Nothing need be answered: the app server learns of the install from the
	// service's own connection, and the session drops its socket as it hands over.
	c.request(7, "device.install", struct{}{})
	if code := r.end(t); code != 0 {
		t.Fatalf("ended %d", code)
	}
	calls, _ := r.services.calls()
	if !slices.Contains(calls, "Elevated") {
		t.Fatalf("nothing was handed to the service: %v", calls)
	}
	if slices.Contains(a.methods(), "device.ending") {
		t.Fatal("the session handed to the service said it was ending")
	}
}

// A session that ends as sessions end -- its window closed -- says so, and the
// app server archives it.
func TestSessionEndingSaysWindowClosed(t *testing.T) {
	a := newAppServer(t)
	r := runDaemon(t, a, device.Temporary)
	a.connection(t)
	a.next(t, "policy.state")
	r.stop()
	ending := a.next(t, "device.ending")
	var p wire.EndingParams
	json.Unmarshal(ending.Params, &p)
	if p.Reason != "window-closed" {
		t.Fatalf("ending said %q", p.Reason)
	}
	r.end(t)
}

// A Device given this computer's own window, as the real program gives it,
// connects: 0.155.0 handed its window a daemon with no chat log, and every
// service and session ended at start.
func TestOwnWindowStarts(t *testing.T) {
	a := newAppServer(t)
	dir := t.TempDir()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		done <- device.RunDaemon(device.Config{Version: "test", Keys: host.Store{Dir: dir},
			Held: &host.Config{DeviceID: "dev_test"}, Seed: make([]byte, 32), AppServer: a.url(),
			Mode: device.Installed, Services: &fakeServices{keys: host.Store{Dir: dir}}, Context: ctx,
			Window: func(c device.Controls) device.UI { return window.NewUI(c) }})
	}()
	a.connection(t)
	a.next(t, "policy.state")
	stop()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the daemon did not stop")
	}
}

// A new build in place of this one ends the process to run it: the service
// manager is asked to ready it, and its code is what the process ends with.
func TestUpdateEndsToRestart(t *testing.T) {
	a := newAppServer(t)
	a.version = "0.999.0"
	r := runDaemonWith(t, a, device.Installed, func(s *fakeServices) { s.updated = true })
	if code := r.end(t); code != 3 {
		t.Fatalf("ended %d, not the restart's code", code)
	}
	if calls, _ := r.services.calls(); !slices.Contains(calls, "Restart") {
		t.Fatalf("not restarted: %v", calls)
	}
	if !r.keys.Installed() {
		t.Fatal("an update removed the key")
	}
}

// A Policy the app server hands over is taken, written into config.json
// beside the key, and what it holds is answered.
func TestPolicyTaken(t *testing.T) {
	a := newAppServer(t)
	r := runDaemon(t, a, device.Installed)
	c := a.connection(t)
	a.next(t, "policy.state")
	c.request(3, "policy.set", wire.PolicySetParams{Hash: "h1", Policy: wire.PolicyForDevice{}})
	answer := a.next(t, "answer")
	var state wire.PolicyStateParams
	json.Unmarshal(answer.Result, &state)
	if state.Hash == nil || *state.Hash != "h1" || !state.Compliant {
		t.Fatalf("answered %s", answer.Result)
	}
	raw, err := os.ReadFile(filepath.Join(r.keys.Dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var held struct {
		DeviceID string `json:"device_id"`
		Hash     string `json:"hash"`
	}
	json.Unmarshal(raw, &held)
	if held.Hash != "h1" || held.DeviceID != "dev_test" {
		t.Fatalf("config.json holds %s", raw)
	}
}
