// Messages: every refusal the app server answers is made here, from one
// table of templates, so its wording cannot drift from one route to the
// next. A message is technical and names a field by its API name
// (archive_inactive_days, sign_in.sso.issuer), never a label of the web
// app's, and the same text reaches the web app, the API and MCP. A route
// never writes its own wording: it calls one of these.

package common

import (
	"fmt"
	"net/http"
	"strings"
)

// orList is items joined as "a, b or c".
func orList(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " or " + items[len(items)-1]
}

// ---- Input: something the caller sent is wrong.

// Required is a field, parameter or header missing: "<field> is required."
func Required(field string) error {
	return Fail(http.StatusBadRequest, field+" is required.")
}

// MustBe is a field of the wrong type, shape, range or value:
// "<field> must be <rule>."
func MustBe(field, rule string) error {
	return Fail(http.StatusBadRequest, field+" must be "+rule+".")
}

// OneOf is the rule "one of a, b or c".
func OneOf(choices ...string) string { return "one of " + orList(choices) }

// Between is the rule "between a and b".
func Between(least, most int64) string { return fmt.Sprintf("between %d and %d", least, most) }

// Exceeds is a value or body too long or too large: "<field> exceeds
// <limit>."
func Exceeds(field, limit string) error {
	return Fail(http.StatusBadRequest, field+" exceeds "+limit+".")
}

// BodyExceeds is a request body past the cap, 413.
func BodyExceeds(limit string) error {
	return Fail(http.StatusRequestEntityTooLarge, "Request body exceeds "+limit+".")
}

// Unknown is a name the server does not know: "Unknown <kind>: <name>."
func Unknown(kind, name string) error {
	return Fail(http.StatusBadRequest, "Unknown "+kind+": "+name+".")
}

// ExactlyOne is fields that cannot be combined: "Send exactly one of a, b
// or c."
func ExactlyOne(fields ...string) error {
	return Fail(http.StatusBadRequest, "Send exactly one of "+orList(fields)+".")
}

// DoesNotMatch is a confirmation or proof that does not match: "<field>
// does not match <other>."
func DoesNotMatch(field, other string) error {
	return Fail(http.StatusBadRequest, field+" does not match "+other+".")
}

// ---- Records: the thing asked for, or its state.

// NotFound is a record that does not exist, or one the caller may not see,
// never saying which: "<thing> not found."
func NotFound(thing string) error {
	return Fail(http.StatusNotFound, thing+" not found.")
}

// NotFoundAs is NotFound answered with another status, such as 410 for a
// Device that is gone.
func NotFoundAs(status int, thing string) error {
	return Fail(status, thing+" not found.")
}

// AlreadyExists is a unique name or membership already taken.
func AlreadyExists(thing string) error {
	return Fail(http.StatusConflict, thing+" already exists.")
}

// InUse is a delete refused because other records name it.
func InUse(thing, by string) error {
	return Fail(http.StatusConflict, thing+" is in use by "+by+".")
}

// InState is a record in a state that blocks the request: "<thing> is
// <state>."
func InState(thing, state string) error {
	return Fail(http.StatusConflict, thing+" is "+state+".")
}

// ExpiredOrUsed is a one-time or time-limited thing that cannot be used
// again, 410 unless status says otherwise.
func ExpiredOrUsed(status int, thing string) error {
	return Fail(status, thing+" expired or used.")
}

// ---- Rules and permissions: the request is valid, and something forbids it.

// ErrNotYours is the caller's role too low, one message for every role
// check.
var ErrNotYours = Fail(http.StatusForbidden, "Insufficient permissions.")

// PolicyForbids is the Device's Policy forbidding it: "Not allowed by
// Policy: <field> is <level>."
func PolicyForbids(field, level string) error {
	return Fail(http.StatusForbidden, "Not allowed by Policy: "+field+" is "+level+".")
}

// Requires is a precondition not met: "<subject> requires <condition>."
func Requires(subject, condition string) error {
	return Fail(http.StatusConflict, subject+" requires "+condition+".")
}

// CannotChange is a field this caller, or this way in, cannot change:
// "Cannot change <field> <context>."
func CannotChange(field, context string) error {
	return Fail(http.StatusForbidden, "Cannot change "+field+" "+context+".")
}

// LimitReached is a count limit: "<limit> reached (<have> of <most>)."
func LimitReached(limit string, have, most int64) error {
	return Fail(http.StatusConflict, fmt.Sprintf("%s reached (%d of %d).", limit, have, most))
}

// ---- Authentication: who the caller is.

// ErrSignIn is no credential, or one this endpoint does not take.
var ErrSignIn = Fail(http.StatusUnauthorized, "Authentication required.")

// CredentialEnded is a credential that was valid and is not now:
// "<credential> expired or revoked."
func CredentialEnded(credential string) error {
	return Fail(http.StatusUnauthorized, credential+" expired or revoked.")
}

// AccountIs is an account that may not use the app server now: "Account
// <state>."
func AccountIs(state string) error {
	return Fail(http.StatusForbidden, "Account "+state+".")
}

// ErrNotMember is a disabled member, or an account that is none.
var ErrNotMember = AccountIs("disabled")

// ---- Failures: something the server or the Device tried did not work.

// NoResponse is a peer that did not answer in time: "<peer> did not
// respond."
func NoResponse(peer string) error {
	return Fail(http.StatusGatewayTimeout, peer+" did not respond.")
}

// Refused is the other side saying no: "<peer> refused: <detail>."
func Refused(status int, peer, detail string) error {
	if detail == "" {
		return Fail(status, peer+" refused.")
	}
	return Fail(status, peer+" refused: "+detail+".")
}

// Failed is an operation that failed: "<feature> failed: <detail>."
func Failed(status int, feature, detail string) error {
	if detail == "" {
		return Fail(status, feature+" failed.")
	}
	return Fail(status, feature+" failed: "+detail+".")
}

// RateLimited is too many attempts: "Rate limit exceeded. Retry in <n>
// seconds."
func RateLimited(seconds int) error {
	return Fail(http.StatusTooManyRequests, fmt.Sprintf("Rate limit exceeded. Retry in %d seconds.", seconds))
}

// ErrTryAgain is a transient state of the server's.
var ErrTryAgain = Fail(http.StatusServiceUnavailable, "Temporarily unavailable. Retry the request.")

// ErrMethod is a method the route does not answer.
var ErrMethod = Fail(http.StatusMethodNotAllowed, "Method not allowed.")

// ErrUpgrade is a plain request to an address that is a WebSocket.
var ErrUpgrade = Fail(http.StatusUpgradeRequired, "Upgrade: websocket is required.")

// ErrInternal is a fault of the server's own, whose cause is in its log.
var ErrInternal = Failed(http.StatusInternalServerError, "Request", "internal error")

// ---- Kept specific: messages no template carries.

var (
	// ErrDeclined is every sign-in that is not proven, so no address can be
	// told apart by why. The real reason is in the log.
	ErrDeclined = Fail(http.StatusUnauthorized, "Invalid email or password.")
	// ErrCrossOrigin is a write another site sent.
	ErrCrossOrigin = Fail(http.StatusForbidden, "Cross-origin request rejected.")
	// ErrClock is a daemon's signed request outside the window.
	ErrClock = Fail(http.StatusUnauthorized, "Request timestamp is more than 5 minutes from server time.")
	// ErrSignature is a daemon's signed request that its key did not sign.
	ErrSignature = Fail(http.StatusUnauthorized, "Signature does not match the Device's public_key.")
	// ErrMCPSession is a window that is not there.
	ErrMCPSession = Fail(http.StatusNotFound, "Mcp-Session-Id not found. Send initialize again.")
	// ErrChallengeMethod is an OAuth challenge other than S256.
	ErrChallengeMethod = Fail(http.StatusBadRequest, "code_challenge_method must be S256.")
	// ErrRedirectURI is a redirect_uri the client did not register.
	ErrRedirectURI = Fail(http.StatusBadRequest, "redirect_uri is not registered for this client_id.")
)

// ControlAboveView is a Policy whose screen_control is above its
// screen_view for who, person or agent.
func ControlAboveView(who string) error {
	return Fail(http.StatusBadRequest, who+"_screen_control cannot exceed "+who+"_screen_view.")
}

// NotConnected is an agent's call on a Device its window does not hold, with
// the two calls that fix it.
func NotConnected(device, why string) error {
	return Fail(http.StatusForbidden, fmt.Sprintf("Not connected to %s: %s. Call instructions_list with device %s, then connect.", device, why, device))
}
