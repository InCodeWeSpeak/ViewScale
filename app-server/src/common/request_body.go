package common

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Body is a request's JSON object.
type Body map[string]any

// ParseBody is s as an object whose every field is one of allowed: empty is
// an empty object, and anything else that is not one, or a field not
// allowed, is a 400. Every write route reads its body here, so a misspelt
// field is refused rather than ignored, as Known refuses a parameter.
func ParseBody(s string, allowed ...string) (Body, error) {
	b, err := ParseObject(s)
	if err != nil {
		return nil, err
	}
	for _, k := range slices.Sorted(maps.Keys(b)) {
		if !slices.Contains(allowed, k) {
			return nil, Unknown("field", k)
		}
	}
	return b, nil
}

// ParseObject is s as an object, whatever fields it names: for a body read
// only to choose a route, and for the protocols that must ignore a field
// they do not know (JSON-RPC, OAuth client registration). Numbers stay as
// written.
func ParseObject(s string) (Body, error) {
	b := Body{}
	if s == "" {
		return b, nil
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if err := dec.Decode(&b); err != nil || b == nil || dec.More() {
		return nil, MustBe("Request body", "a JSON object")
	}
	return b, nil
}

// Has is whether the body names field at all, null included.
func (b Body) Has(field string) bool {
	_, ok := b[field]
	return ok
}

// Text is a field that must be text no longer than max characters, trimmed.
// Absent or null is "" and false; "" is "" and true. Required, either is a
// 400.
func (b Body) Text(field string, max int, required bool) (string, bool, error) {
	v, present := b[field]
	if v == nil || v == "" {
		if required {
			return "", false, Required(field)
		}
		return "", present && v != nil, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", false, MustBe(field, "a string")
	}
	s = strings.TrimSpace(s)
	if Length(s) > max {
		return "", false, Exceeds(field, fmt.Sprintf("%d characters", max))
	}
	return s, true, nil
}

// MustText is Text for a field that is required.
func (b Body) MustText(field string, max int) (string, error) {
	s, _, err := b.Text(field, max, true)
	return s, err
}

// OptText is Text for a field that is not, answering only its value.
func (b Body) OptText(field string, max int) (string, error) {
	s, _, err := b.Text(field, max, false)
	return s, err
}

// Length is how long s is as a browser counts it, in UTF-16 units, so a
// limit means the same here as in the web app.
func Length(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// Known is a 400 naming the first query parameter not in allowed.
func Known(u *url.URL, allowed ...string) error {
	for _, p := range Query(u) {
		if !slices.Contains(allowed, p[0]) {
			return Unknown("parameter", p[0])
		}
	}
	return nil
}

// Query is u's parameters in the order they were written, each a name and
// its value, so a refusal names the first one wrong as the caller wrote them.
func Query(u *url.URL) [][2]string {
	var out [][2]string
	for part := range strings.SplitSeq(u.RawQuery, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		k, err1 := url.QueryUnescape(k)
		v, err2 := url.QueryUnescape(v)
		if err1 != nil || err2 != nil {
			continue
		}
		out = append(out, [2]string{k, v})
	}
	return out
}

// Empty answers 204.
func Empty(w http.ResponseWriter) error {
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// Whole is a value as a whole number: a number, or text that is one, cut to
// its whole part; anything else is d.
func Whole(v any, d int64) int64 {
	var s string
	switch v := v.(type) {
	case json.Number:
		s = v.String()
	case int64:
		return v
	case float64:
		s = strconv.FormatFloat(v, 'f', -1, 64)
	case string:
		s = strings.TrimSpace(v)
	default:
		return d
	}
	f, err := strconv.ParseFloat(s, 64)
	if s == "" || err != nil || math.IsInf(f, 0) || math.IsNaN(f) || math.Abs(f) > 1e15 {
		return d
	}
	return int64(f)
}
