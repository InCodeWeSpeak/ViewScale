package input

import (
	"strconv"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"bytes"
	"encoding/json"
	"math"
	"slices"

)

// What one batch of input may carry.
const (
	MaxInputEvents = 256
	maxInputText   = 4096
	MaxInputWaitMS = 5000
	maxNotch       = 1000
)

// ReadInput reads a batch of input an event at a time, and stops at the one past
// MaxInputEvents rather than reading the rest of it.
func ReadInput(raw json.RawMessage) ([]wire.InputEvent, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return nil, wire.MustBe(wire.CodeFailed, "events", "a JSON array of input events")
	}
	var events []wire.InputEvent
	for dec.More() {
		if len(events) == MaxInputEvents {
			return nil, wire.Exceeds(wire.CodeFailed, "events", strconv.Itoa(MaxInputEvents)+" entries")
		}
		var e wire.InputEvent
		if dec.Decode(&e) != nil {
			return nil, wire.MustBe(wire.CodeFailed, "events", "a JSON array of input events")
		}
		events = append(events, e)
	}
	return events, nil
}

// CapInput bounds a batch before any of it is injected.
func CapInput(events []wire.InputEvent) ([]wire.InputEvent, error) {
	if len(events) > MaxInputEvents {
		return nil, wire.Exceeds(wire.CodeFailed, "events", strconv.Itoa(MaxInputEvents)+" entries")
	}
	capped := slices.Clone(events)
	budget := MaxInputWaitMS
	for i := range capped {
		e := &capped[i]
		if len(e.Text) > maxInputText {
			return nil, wire.Exceeds(wire.CodeFailed, "text", wire.Size(maxInputText))
		}
		if !fraction(e.X) || !fraction(e.Y) ||
			(e.From != nil && (!fraction(e.From.X) || !fraction(e.From.Y))) ||
			(e.To != nil && (!fraction(e.To.X) || !fraction(e.To.Y))) {
			return nil, wire.MustBe(wire.CodeFailed, "x and y", "between 0 and 1")
		}
		if math.IsNaN(e.Notch) {
			return nil, wire.MustBe(wire.CodeFailed, "notch", "a number")
		}
		e.Notch = max(-maxNotch, min(maxNotch, e.Notch))
		if e.Type == "wait" {
			e.MS = wire.Clamp(e.MS, 0, budget)
			budget -= e.MS
		}
	}
	return capped, nil
}

// fraction is what a position has to be.
func fraction(v float64) bool { return v >= 0 && v <= 1 }
