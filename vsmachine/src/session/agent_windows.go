package session

import (
	"context"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"encoding/json"
	"errors"
	"net"
	"runtime"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/platform"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/sound"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
	"golang.org/x/sys/windows"
)

// ---- the copy in the session being drawn ----

func RunAgent(r role.Role, address string, secure bool) int {
	ctx, end := context.WithCancel(context.Background())
	defer end()
	audit.Use(audit.Open(host.SystemDir(), nil))
	secret := bridge.LaunchSecret()
	frames, err := bridge.Dial(address, secret, bridge.RoleFrames)
	if err != nil {
		return 0
	}
	input, err := bridge.Dial(address, secret, bridge.RoleInput)
	if err != nil {
		frames.Close()
		return 0
	}
	approve, err := bridge.Dial(address, secret, bridge.RoleApprove)
	if err != nil {
		frames.Close()
		input.Close()
		return 0
	}
	// The window is drawn here, the chat in it and the questions in its bar: the
	// service is in a session with no desktop in it.
	window.ChatDraws = true
	if chat, err := bridge.Dial(address, secret, bridge.RoleChat); err == nil {
		bridge.ChatUp = chat
		go window.WatchChat(ctx)
	}
	// The sound is captured here too: the service's session has none. A address
	// that does not open leaves the screen and everything else as they are.
	if heard, err := bridge.Dial(address, secret, bridge.RoleSound); err == nil {
		go sound.AnswerSound(heard)
	}
	// The tray, for the same reason and with the same caveat: a Device installed
	// for the whole computer has no notification area in the session its service
	// runs in, so the one the person at the keyboard sees is drawn from here.
	go window.WatchSystemTray()
	go window.AnswerApprove(approve)
	go answerInput(r, input, secure)
	answerFrames(r, frames, secure)
	return 0
}

// answerFrames is the helper's frames link. The secure helper follows the
// input desktop, so its grabs stay on one OS thread whose desktop it
// re-attaches before each ask.
func answerFrames(r role.Role, conn net.Conn, secure bool) {
	f := frameServer{role: r}
	defer f.close()
	if !secure {
		bridge.Serve(conn, f.answer)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var desk windows.Handle
	var deskName string
	defer func() {
		if desk != 0 {
			platform.CloseDesktop.Call(uintptr(desk))
		}
	}()
	bridge.Serve(conn, func(kind byte, body []byte) ([]byte, error) {
		desk = screen.AttachInputDesktop(desk)
		// A grabber holds a device context belonging to the desktop it was made on,
		// and goes on handing back that desktop's pixels -- black, because nothing
		// is drawing there -- once the input has moved to another.
		if name := screen.DesktopName(desk); name != deskName {
			if deskName != "" {
				f.reopen()
			}
			deskName = name
		}
		return f.answer(kind, body)
	})
}

// reopen makes the capture again, opened as it last was, on the desktop the
// thread is attached to now.
func (f *frameServer) reopen() {
	if f.held == nil || !f.everOpened {
		return
	}
	f.held.Close()
	f.held = nil
	if made, err := screen.NewLocalCapturer(f.role); err == nil {
		if _, _, err := made.Open(f.opened.Quality); err == nil || errors.Is(err, bridge.ErrNotDrawn) {
			f.held = made
		} else {
			made.Close()
		}
	}
}

// answerInput is the helper's input link, attached, for the secure helper, to
// whichever desktop has the input before each ask.
func answerInput(r role.Role, conn net.Conn, secure bool) {
	s := inputServer{role: r}
	if !secure {
		defer s.close()
		bridge.Serve(conn, s.answer)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var desk windows.Handle
	defer func() {
		if desk != 0 {
			platform.CloseDesktop.Call(uintptr(desk))
		}
	}()
	// Let go of on the desktop the keys went to, before the thread leaves it.
	defer s.close()
	bridge.Serve(conn, func(kind byte, body []byte) ([]byte, error) {
		if kind != bridge.AskSetClipboard && kind != bridge.AskClipboard && kind != bridge.AskInject {
			return nil, bridge.ErrNotAsked
		}
		desk = screen.AttachInputDesktop(desk)
		// The sign-in box on Winlogon's desktop ignores a paste, so text meant
		// for it is typed into it instead.
		if kind == bridge.AskSetClipboard && screen.DesktopName(desk) == "Winlogon" {
			events, err := json.Marshal([]wire.InputEvent{{Type: "type", Text: string(body)}})
			if err == nil {
				_, err = s.answer(bridge.AskInject, events)
			}
			if err != nil {
				return nil, err
			}
			return []byte(desktop.ClipboardTyped), nil
		}
		return s.answer(kind, body)
	})
}
