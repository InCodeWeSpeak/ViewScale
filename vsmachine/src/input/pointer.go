package input

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"time"

)

// Pointer is a pointer and keyboard that is not a platform's, given as what
// it does: a Web Jump Device's page or an RDP Jump Device's desktop. It takes the same events as a desktop's,
// read and capped the same way, so the Screen, its Tools and an agent drive a
// page as they drive a computer.
type Pointer struct {
	Move   func(x, y float64)
	Press  func(button string, down bool)
	Scroll func(notch float64)
	Type   func(text string)
	// Known is whether a key's part has a key; Key presses or lets go of it.
	Known func(part string) bool
	Key   func(part string, down bool)
}

func (p Pointer) Inject(events []wire.InputEvent) error { return drive(events, p) }
func (p Pointer) Close()                                  {}

func (p Pointer) move(x, y float64) { p.Move(x, y) }
func (p Pointer) press(button string, downs []bool) {
	for _, down := range downs {
		p.Press(button, down)
	}
}
func (p Pointer) scroll(notch float64) { p.Scroll(notch) }
func (p Pointer) typeText(text string) { p.Type(text) }
func (p Pointer) key(kind, name string) error {
	parts := strokeParts(name)
	for _, part := range parts {
		if !p.Known(part) {
			return wire.Unknown("no_such_key", "key", part)
		}
	}
	pressStroke(kind, parts[:len(parts)-1], parts[len(parts)-1], p.Key)
	return nil
}
func (p Pointer) wait(ms int) error {
	time.Sleep(time.Duration(ms) * time.Millisecond)
	return nil
}
