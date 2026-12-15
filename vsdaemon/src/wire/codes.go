package wire

import (
	"encoding/base64"
	"errors"
)

// Code names why something did not happen, the same in every process. Code
// branches on it and never on the words, which are for people and change: an
// error that crosses a link to a helper crosses as its code and its words, and
// is told apart on the far side by its code alone.
type Code string

const (
	CodeNobodySignedIn   Code = "nobody_signed_in"
	CodeScreenAsleep     Code = "screen_asleep"
	CodeScreenClosed     Code = "screen_closed"
	CodeScreenUnreadable Code = "screen_unreadable"
	CodeInputBlocked     Code = "input_blocked"
	CodeNoSound          Code = "no_sound"
	CodeSoundClosed      Code = "sound_closed"
	CodeSoundUnreadable  Code = "sound_unreadable"
	CodeSoundFormat      Code = "sound_format"
	CodeNotInstalled     Code = "not_installed"
	CodeNotAllowed       Code = "not_allowed"
	CodeDeclined         Code = "declined"
	CodeNoAnswer         Code = "no_answer"
	CodeNoSuchChannel    Code = "no_such_channel"
	CodeInstalling       Code = "installing"
	CodeSignIn           Code = "sign_in"
	CodeCleared          Code = "cleared"
	// A Jump Device's SSH host key or RDP certificate that is not the one
	// trusted: none trusted yet, or another.
	CodeHostKeyNew     Code = "host_key_new"
	CodeHostKeyChanged Code = "host_key_changed"
	// CodeFailed is an error nothing tells apart: one from the system, say.
	CodeFailed Code = "failed"
)

// CodedError is an error with a code: its words say it, its code identifies
// it. Two are the same error when their codes are, whatever their words.
type CodedError struct {
	Code Code
	Text string
	// Data is what code reads beside the words, where it needs more than the
	// code: the host keys of a host_key refusal.
	Data map[string]string
}

func (e *CodedError) Error() string { return e.Text }

// Is makes errors.Is compare codes, so a sentinel matches an error that
// crossed a link with other words.
func (e *CodedError) Is(target error) bool {
	t, ok := target.(*CodedError)
	return ok && t.Code == e.Code
}

// Coded is an error with this code, said in these words.
func Coded(code Code, text string) *CodedError { return &CodedError{Code: code, Text: text} }

// CodeOf is err's code, or empty for an error that has none.
func CodeOf(err error) Code {
	var c *CodedError
	if errors.As(err, &c) {
		return c.Code
	}
	return ""
}

// ErrNobodySignedIn is a session with nobody in it: no helper to ask, no seat
// user to run as, nobody to put a question to. Where the feature is known it
// is said by NobodySignedIn, with the same code.
var ErrNobodySignedIn = NobodySignedIn("Desktop")

// Why a use the person at the computer was asked about did not happen. One
// the Policy forbids is Forbidden, code CodeNotAllowed.
var (
	ErrDeclined = PeerRefused(CodeDeclined, "User", "")
	ErrNoAnswer = NoResponse(CodeNoAnswer, "User")
)

// ErrDisconnected is a connection, a session or a transfer gone from under
// whoever was on it.
var ErrDisconnected = Coded("disconnected", "Disconnected.")

// B64 is base64url without padding, the encoding every key, nonce and
// ciphertext in this package uses.
var B64 = base64.RawURLEncoding

// ---- what the screen, the keys and the sound fail with ----

// A grabber's source went away -- a desktop switch, a display change -- and
// has to be opened again.
var ErrAccessLost = InState(CodeScreenClosed, "Screen capture", "closed")

// ErrInputBlocked is input the desktop would not take. On Windows that is a
// UAC prompt or the lock screen in front of a copy that is not SYSTEM, which
// the picture already says (screen.secure); nothing else is said about it.
var ErrInputBlocked = FeatureUnavailable(CodeInputBlocked, "Input", "blocked by the secure desktop")

var ErrNotDrawn = InState(CodeScreenAsleep, "Display", "asleep")

var ErrNoSound = FeatureUnavailable(CodeNoSound, "Audio", "no audio output device")

// ErrScreenUnreadable is a screen that could be found and not read: the
// drawing surfaces a grab needs could not be made.
var ErrScreenUnreadable = Failed(CodeScreenUnreadable, "Screen capture", "drawing surfaces not created")
