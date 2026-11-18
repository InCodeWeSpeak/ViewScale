// Api: what every route shares: the error a refusal is, the JSON an
// answer is written as, and the Call, which is what one request has learned
// about itself by the time the trail records it.

package common

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// Error is a refusal: its status, and the line the person reading it sees.
// Anything else a handler returns is a fault, logged and answered 500. A
// Device's refusal carries its reason besides, a code, which is what anything
// acting on it reads: the line is for people and changes.
type Error struct {
	Status  int
	Message string
	Reason  string
}

func (e *Error) Error() string { return e.Message }

// Fail is a refusal with this status and line.
func Fail(status int, message string) error { return &Error{Status: status, Message: message} }

// NotAllowed is the refusal for a method a route does not answer.
func NotAllowed() error { return ErrMethod }

// As is the refusal err is or wraps, if it is one.
func As(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

// Marshal is v as JSON with no HTML escaping and no trailing newline.
func Marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// JSON answers v with status.
func JSON(w http.ResponseWriter, status int, v any) error {
	b, err := Marshal(v)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, err = w.Write(b)
	return err
}

// WriteError answers a refusal in the shape every route uses.
func WriteError(w http.ResponseWriter, e *Error) {
	_ = JSON(w, e.Status, map[string]string{"error": e.Message})
}

// Call is one request as the app server comes to know it: who sent it, which
// Device it was about, and what it carried. The server makes it;
// routes fill it in as they learn; the trail reads it once the answer is
// sent.
type Call struct {
	Method string
	Path   string
	// Parts is the path split on slashes, empty parts dropped, so //api/members
	// is routed as /api/members is and never read as somebody else's address.
	Parts []string
	IP    string

	// Body is what a route outside the agent endpoint was sent, read in full
	// before it runs. An agent's call is read only once its token is good, by
	// ReadBody, and lands here too once read.
	Body     string
	ReadBody func() (string, error)

	// Set by whichever route learns them.
	//
	// Trailed is a call that proved who sent it, or named something of ours:
	// only such a call leaves a trail row. An anonymous call does not, so
	// nobody fills the trail by posting to a door.
	Trailed  bool
	DeviceID string
	// Unrecorded is a request that leaves no trail row of its own.
	Unrecorded bool
	SessionID  string
	// ActorType is user, system, anon or guest; empty is anon.
	ActorType  string
	ActorEmail string
	// ActorName is what a chat line is signed with: the name set, or the
	// address when none is.
	ActorName string
}

type callKey struct{}

// APIWith is ctx carrying c.
func APIWith(ctx context.Context, c *Call) context.Context {
	return context.WithValue(ctx, callKey{}, c)
}

// From is the Call ctx carries. Every request the server handles has one.
func From(ctx context.Context) *Call {
	c, _ := ctx.Value(callKey{}).(*Call)
	return c
}

// Handle registers a route: a ServeMux pattern and what answers it. A route
// returns its refusal or fault rather than writing it.
type Handle func(pattern string, h func(http.ResponseWriter, *http.Request) error)
