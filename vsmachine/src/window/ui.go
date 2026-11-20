package window

import (
	"context"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/helper"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
)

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

// endedEarly is a session closed before it joined: there is no Device to end,
// so main ends the process with this line.
var endedEarly = make(chan string, 1)

// EndedEarly is said once a session's window is closed before it joined.
func EndedEarly() <-chan string { return endedEarly }

// asker names who is asking, as a question opens.
func asker(q wire.Question) string {
	switch {
	case q.Audience == wire.AudienceAgent && q.Who != "":
		return "An agent acting for " + q.Who
	case q.Audience == wire.AudienceAgent:
		return "An agent acting for an Operator"
	case q.Who != "":
		return q.Who
	}
	return "A person"
}

// wants is what a question asks for, after who is asking.
func wants(q wire.Question) string {
	switch q.Kind {
	case wire.KindConnect:
		return " wants to connect to this computer."
	case wire.KindCommands:
		return " wants to use the Terminal."
	case wire.KindScreenView:
		return " wants to see the screen."
	case wire.KindScreenControl:
		return " wants to control the screen."
	case wire.KindFiles:
		return " wants to use the files on this computer."
	case wire.KindJumpServer:
		if q.JumpDevice != "" {
			return " wants to connect to " + q.JumpDevice + " through this computer."
		}
		return " wants to connect through this computer."
	}
	return " wants to use this computer."
}

// Asking is a question's first line: who is asking, and for what.
func Asking(q wire.Question) string { return asker(q) + wants(q) }

// windowed is what the daemon asks of a UI that draws a window of its own.
type windowed struct{}

// Start puts the window up where this process draws one, watched until ctx
// ends.
func (windowed) Start(ctx context.Context) { StartChatWindow(ctx) }

// Notify shows a chat line where no window shows it.
func (windowed) Notify(who, text string, linked bool) { NotifyDesktop(who, text, linked) }

// Note is a last word before the process goes.
func (windowed) Note(text string) { ShowNote(text) }
