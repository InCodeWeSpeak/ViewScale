package input_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/input"
)

// A batch of input is read an event at a time and given up at the one past
// MaxInputEvents, however many follow.
func TestInputReadStopsPastTheCap(t *testing.T) {
	batch := func(n int) json.RawMessage {
		return json.RawMessage("[" + strings.TrimSuffix(strings.Repeat(`{"type":"key","key":"a"},`, n), ",") + "]")
	}
	if events, err := input.ReadInput(batch(input.MaxInputEvents)); err != nil || len(events) != input.MaxInputEvents {
		t.Fatalf("a full batch: %d events, %v", len(events), err)
	}
	if _, err := input.ReadInput(batch(100000)); err == nil {
		t.Fatal("a batch past the cap was read")
	}
	if _, err := input.ReadInput(json.RawMessage(`{"type":"key"}`)); err == nil {
		t.Fatal("something that is not a list was read")
	}
}

// What a client's input left held is let go of a key at a time, buttons at
// the pointer's last place, and only once; what it let go of itself is not
// let go of again.
func TestHeldInputLetGo(t *testing.T) {
	var h input.HeldInput
	h.Note([]wire.InputEvent{
		{Type: "key_down", Key: "Ctrl+Shift"},
		{Type: "mouse_down", Button: "right", X: 0.3, Y: 0.4},
		{Type: "key", Key: "a"},
		{Type: "key_down", Key: "x"},
		{Type: "key_up", Key: "x"},
		{Type: "mouse_down", X: 0.5, Y: 0.5},
		{Type: "click", X: 0.6, Y: 0.7},
	})
	var sent []wire.InputEvent
	send := func(events []wire.InputEvent) error {
		if len(events) != 1 {
			t.Fatalf("let go of %d at once", len(events))
		}
		sent = append(sent, events...)
		return errors.New("each goes whatever the last one did")
	}
	h.LetGo(send)
	want := []wire.InputEvent{
		{Type: "key_up", Key: "ctrl"},
		{Type: "key_up", Key: "shift"},
		{Type: "mouse_up", Button: "right", X: 0.6, Y: 0.7},
	}
	if !reflect.DeepEqual(sent, want) {
		t.Fatalf("let go of %+v, want %+v", sent, want)
	}
	sent = nil
	h.LetGo(send)
	if len(sent) != 0 {
		t.Fatalf("let go of again: %+v", sent)
	}
}

// Typing leaves out control characters other than line breaks and tabs.
func TestTypableDropsControlCharacters(t *testing.T) {
	if got := input.Typable("a\x00b\x1b[2J\tc\r\nd\x7f"); got != "ab[2J\tc\r\nd\x7f" {
		t.Fatalf("%q", got)
	}
}
