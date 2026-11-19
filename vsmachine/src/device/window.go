package device

import (
	"context"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/helper"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// ---- the person at the computer ---- The daemon reaches them through a UI
// main supplies: the window, the tray and the terminal, or a test's stand-in.

// UI is the person at the device: the window, with the chat in it and a card
// above it for a question, the tray on Windows, and the terminal where there
// is no window.
type UI interface {
	// Ask puts a question to the person at the computer: somebody waiting to
	// connect, a command exactly as it would run, the screen or the files,
	// naming who asked. It answers what was said and the account that said it
	// -- nobody, for no answer -- and puts the question away if gone closes
	// first.
	Ask(q wire.Question, wait time.Duration, gone <-chan struct{}) (wire.Choice, string)
	Status(state string)
	Log(line string)
}

// Window is a UI that draws a window of its own, which the daemon starts,
// says a chat line to where no window shows it, and leaves a last note in.
type Window interface {
	UI
	Start(ctx context.Context)
	Notify(who, text string, linked bool)
	Note(text string)
}

// Controls is the running daemon, as much of it as the window and the tray act
// on.
type Controls interface {
	// End drops the socket and stops the process.
	End()
	Switches() store.PolicyFile
	SetSwitch(change func(*store.PolicyFile))
	// WindowChat is the daemon as its chat window reaches it.
	WindowChat() helper.Chat
}

// WindowChat is this Device as its chat window reaches it, in this process or
// across a copy's connection.
func (d *Daemon) WindowChat() helper.Chat { return windowChat{d} }

type windowChat struct{ d *Daemon }

func (w windowChat) SaidHere(text string)                     { w.d.talk.Here(text) }
func (w windowChat) Drain(id int) []wire.ChatMessage          { return w.d.chatLog.Drain(id) }
func (w windowChat) Subscribe() int                           { return w.d.chatLog.Subscribe() }
func (w windowChat) Unsubscribe(id int)                       { w.d.chatLog.Unsubscribe(id) }
func (w windowChat) People() []wire.PresentOn                 { return w.d.onDevice() }
func (w windowChat) Allowed() bool                            { return w.d.AnyApproved() }
func (w windowChat) StopAllowing()                            { w.d.StopAllowing() }
func (w windowChat) SessionNow() bool                         { return w.d.isSession() }
func (w windowChat) EndSession()                              { w.d.endElevatedSession() }
func (w windowChat) Switches() store.PolicyFile               { return w.d.Switches() }
func (w windowChat) SetSwitch(change func(*store.PolicyFile)) { w.d.SetSwitch(change) }
