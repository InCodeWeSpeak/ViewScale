package session

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"encoding/json"
	"errors"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
)

// ---- the screen and the keys, over the links ---- A service has no desktop
// of its own, and a desktop it cannot reach from outside it asks of the copy it
// started there: Windows' helper in the session being drawn, always, and on
// Linux the copy for whoever is signed in on the seat, when that session is
// Wayland's (presence_linux.go). The copy answers on two links, frames and
// input, so a keystroke never waits behind a grab in flight. What the copy does
// with each ask is a Device in that session doing it for itself. The
// service's end is desktop's.

// ---- the copy's end ----

// frameServer is the copy's end of the frames link: the capture it holds, and
// what that capture was last opened with.
type frameServer struct {
	role       role.Role
	held       screen.Capturer
	opened     desktop.OpenAsk
	everOpened bool
}

func (f *frameServer) answer(kind byte, body []byte) ([]byte, error) {
	switch kind {
	case bridge.AskOpen:
		var ask desktop.OpenAsk
		json.Unmarshal(body, &ask)
		f.opened, f.everOpened = ask, true
		screen.ChooseScreen(ask.Screen)
		if f.held != nil {
			f.held.Close()
		}
		var err error
		if f.held, err = screen.NewLocalCapturer(f.role); err != nil {
			return nil, err
		}
		var reply desktop.OpenReply
		reply.Width, reply.Height, err = f.held.Open(ask.Quality)
		if errors.Is(err, bridge.ErrNotDrawn) {
			reply.Asleep, err = true, nil
		}
		if err != nil {
			return nil, err
		}
		return json.Marshal(reply)
	case bridge.AskNext:
		if f.held == nil {
			return nil, wire.InState(wire.CodeFailed, "Screen capture", "not open")
		}
		changed, whole, err := f.held.Next()
		if err != nil {
			return nil, err
		}
		return desktop.TileList(changed, whole), nil
	case bridge.AskPicture:
		if f.held == nil {
			return nil, wire.InState(wire.CodeFailed, "Screen capture", "not open")
		}
		return f.held.Picture(desktop.ReadTileList(body))
	// What monitors are attached, asked here rather than answered by the service.
	case bridge.AskScreens:
		return json.Marshal(screen.Monitors())
	case bridge.AskClose:
		f.close()
		return nil, nil
	}
	return nil, bridge.ErrNotAsked
}

func (f *frameServer) close() {
	if f.held != nil {
		f.held.Close()
		f.held = nil
	}
}

// inputServer is the copy's end of the input link: the clipboard, and the
// pointer and keyboard, made when first asked for and kept for every channel
// the service asks for, and closed with the link.
type inputServer struct {
	role role.Role
	held input.Injector
}

// close lets go of the pointer and keyboard, and of anything still held down
// on them: the service that asked has gone.
func (s *inputServer) close() {
	if s.held != nil {
		s.held.Close()
		s.held = nil
	}
}

func (s *inputServer) answer(kind byte, body []byte) ([]byte, error) {
	switch kind {
	case bridge.AskSetClipboard:
		return nil, input.SetClipboardText(s.role, string(body))
	case bridge.AskClipboard:
		text, err := input.ClipboardText(s.role)
		return []byte(text), err
	case bridge.AskInject:
		var events []wire.InputEvent
		err := json.Unmarshal(body, &events)
		if err == nil && s.held == nil {
			s.held, err = input.NewLocalInjector(s.role)
		}
		if err == nil {
			err = s.held.Inject(events)
		}
		return nil, err
	}
	return nil, bridge.ErrNotAsked
}

// ---- the service's end ----
