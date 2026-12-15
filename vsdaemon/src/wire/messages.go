package wire

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Messages: every refusal and failure the daemon sends to the web app, the
// API or MCP is made here, one function per template, so a code and its words
// come from one place and the wording cannot drift from one package to the
// next. A message is technical: it names a field by its API name
// (viewer_key, person_screen_view) and a feature by its technical name, and
// the same words reach the web app, the API and MCP. Code branches on the
// code alone, so the words may change; the code may not.
//
// What the audit log and the chat window say is not made here: those are
// lines for the person at the computer, in the product's own voice.

// detail is a cause as a template carries it: without the full stop it may
// already end in, since the template adds its own.
func detail(s string) string { return strings.TrimRight(strings.TrimSpace(s), ".") }

// ---- Input: something the caller sent is wrong.

// Required is a field missing: "<field> is required.", or "<a> and <b> are
// required." for two.
func Required(code Code, fields ...string) *CodedError {
	if len(fields) == 1 {
		return Coded(code, fields[0]+" is required.")
	}
	return Coded(code, strings.Join(fields, " and ")+" are required.")
}

// MustBe is a field of the wrong type, shape, range or value: "<field> must be
// <rule>."
func MustBe(code Code, field, rule string) *CodedError {
	return Coded(code, field+" must be "+rule+".")
}

// Exceeds is a value too long or too large: "<field> exceeds <limit>."
func Exceeds(code Code, field, limit string) *CodedError {
	return Coded(code, field+" exceeds "+limit+".")
}

// Unknown is a name the daemon does not know: "Unknown <kind>: <name>."
func Unknown(code Code, kind, name string) *CodedError {
	return Coded(code, "Unknown "+kind+": "+name+".")
}

// ---- Records: the thing asked for, or its state.

// NotFound is a thing that is not there: "<thing> not found."
func NotFound(code Code, thing string) *CodedError {
	return Coded(code, thing+" not found.")
}

// InState is a thing in a state that blocks the request: "<thing> is
// <state>."
func InState(code Code, thing, state string) *CodedError {
	return Coded(code, thing+" is "+state+".")
}

// ---- Rules and permissions: the request is valid, and something forbids it.

// PolicyForbids is the Policy forbidding it: "Not allowed by Policy: <field>
// is <level>."
func PolicyForbids(code Code, field string, level Level) *CodedError {
	return Coded(code, "Not allowed by Policy: "+field+" is "+string(level)+".")
}

// Forbidden is the Policy's setting for this audience and kind at a level
// that does not allow it, named by its field.
func Forbidden(a Audience, k Kind, level Level) *CodedError {
	return PolicyForbids(CodeNotAllowed, PolicyField(a, k), level)
}

// PolicyField is the API name of the Policy's setting for this audience and
// kind: person_screen_view, agent_connect. jump_server is the Device's own and has
// no audience. An agent has no files setting: files are people's alone.
func PolicyField(a Audience, k Kind) string {
	if k == KindJumpServer {
		return string(k)
	}
	return string(a) + "_" + string(k)
}

// Requires is a precondition not met: "<subject> requires <condition>."
func Requires(code Code, subject, condition string) *CodedError {
	return Coded(code, subject+" requires "+condition+".")
}

// LimitReached is a count limit: "<limit> reached (<have> of <most>)."
func LimitReached(code Code, limit string, have, most int) *CodedError {
	return Coded(code, fmt.Sprintf("%s reached (%d of %d).", limit, have, most))
}

// TooMany is a count limit said of the things counted: "Too many <things>
// (<have> of <most>)."
func TooMany(code Code, things string, have, most int) *CodedError {
	return Coded(code, fmt.Sprintf("Too many %s (%d of %d).", things, have, most))
}

// RateLimited is asking again too soon: "Rate limit exceeded. Retry in <n>
// seconds."
func RateLimited(code Code, retry time.Duration) *CodedError {
	return Coded(code, "Rate limit exceeded. Retry in "+strconv.FormatFloat(retry.Seconds(), 'f', -1, 64)+" seconds.")
}

// ---- Failures: something the Device tried did not work.

// Failed is an operation that failed: "<feature> failed: <detail>.", or
// "<feature> failed." with no detail.
func Failed(code Code, feature, why string) *CodedError {
	if why = detail(why); why == "" {
		return Coded(code, feature+" failed.")
	}
	return Coded(code, feature+" failed: "+why+".")
}

// FeatureUnavailable is a feature the Device cannot give in its current
// state: "<feature> unavailable: <reason>."
func FeatureUnavailable(code Code, feature, reason string) *CodedError {
	return Coded(code, feature+" unavailable: "+detail(reason)+".")
}

// NobodySignedIn is a feature that needs somebody signed in, with nobody.
func NobodySignedIn(feature string) *CodedError {
	return FeatureUnavailable(CodeNobodySignedIn, feature, "no user is signed in")
}

// PeerRefused is the other side saying no: "<peer> refused: <detail>.", or
// "<peer> refused." with no detail.
func PeerRefused(code Code, peer, why string) *CodedError {
	if why = detail(why); why == "" {
		return Coded(code, peer+" refused.")
	}
	return Coded(code, peer+" refused: "+why+".")
}

// NoResponse is a peer that did not answer in time: "<peer> did not
// respond."
func NoResponse(code Code, peer string) *CodedError {
	return Coded(code, peer+" did not respond.")
}

// HostKey is a Jump Device's host showing a key that is not the trusted
// one: "<peer> host key not trusted: <received>." when none is trusted yet,
// "<peer> host key changed: <received>." when another is. Data carries both,
// for the dialog that asks.
func HostKey(peer, received, saved string) *CodedError {
	if saved == "" {
		e := Coded(CodeHostKeyNew, peer+" host key not trusted: "+received+".")
		e.Data = map[string]string{"received": received}
		return e
	}
	e := Coded(CodeHostKeyChanged, peer+" host key changed: "+received+".")
	e.Data = map[string]string{"received": received, "saved": saved}
	return e
}

// ---- Kept specific: messages no template says as well.

var (
	// ErrNotEncrypted is a channel without a seal, asked for what only a
	// sealed one carries.
	ErrNotEncrypted = Coded("not_sealed", "Connection is not end-to-end encrypted.")
)

// JSON-RPC's own words for a method there is not and params that do not read.
const (
	TextNoMethod  = "Method not found."
	TextBadParams = "Invalid params."
)

// Size is a byte count as a limit says it: 8 KB, 32 MB, 2 GB.
func Size(n int64) string {
	for _, unit := range []struct {
		name  string
		bytes int64
	}{{"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10}} {
		if n >= unit.bytes && n%unit.bytes == 0 {
			return strconv.FormatInt(n/unit.bytes, 10) + " " + unit.name
		}
	}
	return strconv.FormatInt(n, 10) + " bytes"
}
