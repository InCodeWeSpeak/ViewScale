package wire_test

import (
	"errors"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
)

// Each template says its words from its slots, keeps its code, and adds one
// full stop however the detail ends.
func TestTemplates(t *testing.T) {
	for _, tc := range []struct {
		err  *wire.CodedError
		code wire.Code
		text string
	}{
		{wire.Failed("screen_unreachable", "Screen capture", "X server did not answer."), "screen_unreachable", "Screen capture failed: X server did not answer."},
		{wire.Failed("zip_failed", "Zip creation", ""), "zip_failed", "Zip creation failed."},
		{wire.FeatureUnavailable("no_desktop", "Screen", "no desktop session"), "no_desktop", "Screen unavailable: no desktop session."},
		{wire.NobodySignedIn("Screen"), wire.CodeNobodySignedIn, "Screen unavailable: no user is signed in."},
		{wire.InState("already_elevated", "Session", "already elevated"), "already_elevated", "Session is already elevated."},
		{wire.PeerRefused("sign_in_refused", "SSH", "authentication failed"), "sign_in_refused", "SSH refused: authentication failed."},
		{wire.PeerRefused(wire.CodeDeclined, "User", ""), wire.CodeDeclined, "User refused."},
		{wire.NoResponse("did_not_answer", "Target"), "did_not_answer", "Target did not respond."},
		{wire.LimitReached("one_file", "Download limit", 1, 1), "one_file", "Download limit reached (1 of 1)."},
		{wire.TooMany("too_many_open", "open channels", 16, 16), "too_many_open", "Too many open channels (16 of 16)."},
		{wire.Required("no_viewer_key", "viewer_key"), "no_viewer_key", "viewer_key is required."},
		{wire.Required("credentials_needed", "username", "password"), "credentials_needed", "username and password are required."},
		{wire.MustBe("key_not_readable", "key", "an OpenSSH or PEM private key"), "key_not_readable", "key must be an OpenSSH or PEM private key."},
		{wire.Exceeds("too_long", "text", wire.Size(8<<10)), "too_long", "text exceeds 8 KB."},
		{wire.Unknown("no_such_key", "key", "F13"), "no_such_key", "Unknown key: F13."},
		{wire.NotFound(wire.CodeNoSuchChannel, "Channel"), wire.CodeNoSuchChannel, "Channel not found."},
		{wire.Requires("needs_root", "Install", "root"), "needs_root", "Install requires root."},
		{wire.Forbidden(wire.AudienceAgent, wire.KindScreenView, wire.LevelOff), wire.CodeNotAllowed, "Not allowed by Policy: agent_screen_view is disabled."},
		{wire.Forbidden(wire.AudiencePerson, wire.KindJumpServer, wire.LevelPrompt), wire.CodeNotAllowed, "Not allowed by Policy: jump_server is prompt."},
		{wire.RateLimited("too_fast", 500*time.Millisecond), "too_fast", "Rate limit exceeded. Retry in 0.5 seconds."},
	} {
		if tc.err.Code != tc.code || tc.err.Error() != tc.text {
			t.Errorf("%s %q, want %s %q", tc.err.Code, tc.err.Error(), tc.code, tc.text)
		}
	}
}

// A sentinel matches the same refusal said for a feature, by its code.
func TestSentinelsMatchByCode(t *testing.T) {
	if !errors.Is(wire.NobodySignedIn("Approval"), wire.ErrNobodySignedIn) {
		t.Fatal("a feature's nobody signed in is not ErrNobodySignedIn")
	}
	if wire.CodeOf(wire.ErrDeclined) != wire.CodeDeclined || wire.CodeOf(wire.ErrNoAnswer) != wire.CodeNoAnswer {
		t.Fatal("a sentinel's code changed")
	}
}

func TestSize(t *testing.T) {
	for n, want := range map[int64]string{8 << 10: "8 KB", 32 << 20: "32 MB", 2 << 30: "2 GB", 1500: "1500 bytes"} {
		if got := wire.Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
}
