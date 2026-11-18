package bridge

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"encoding/json"

)

// Chat is the daemon as the chat window reaches it: answered in this process
// for a Device in somebody's own session, and across the chat link for the
// service's copies.
type Chat interface {
	// SaidHere takes a line typed at this computer.
	SaidHere(text string)
	// Drain is what has been said since this window last asked; Subscribe and
	// Unsubscribe are a window starting and stopping.
	Drain(id int) []wire.ChatMessage
	Subscribe() int
	Unsubscribe(id int)
	// People is who is on this Device, for the strip across the window's top.
	People() []wire.PresentOn
	// Allowed is whether anything allowed for the session stands, and
	// StopAllowing takes it back.
	Allowed() bool
	StopAllowing()
	// SessionNow is whether an elevated session's service is still a
	// session, and EndSession ends it.
	SessionNow() bool
	EndSession()
}

// AnswerChat is one ask of the window's, answered by chat for the window
// listening as id: what it asked done, and then what has been said since its
// last ask, who is here, and whether anything allowed stands. An ask the chat
// link does not take answers ErrNotAsked.
func AnswerChat(chat Chat, id int, kind byte, body []byte) (ChatReply, error) {
	reply := ChatReply{Messages: []wire.ChatMessage{}}
	switch kind {
	case AskChatSay:
		var ask ChatSayAsk
		json.Unmarshal(body, &ask)
		chat.SaidHere(ask.Text)
	case AskChatPoll:
		// What has been said since the last ask, and nothing before it.
	case AskChatEnd:
		go chat.EndSession()
	case AskChatStopAllowing:
		chat.StopAllowing()
	default:
		return reply, ErrNotAsked
	}
	reply.Session = chat.SessionNow()
	reply.Messages = chat.Drain(id)
	reply.People = chat.People()
	reply.Allowed = chat.Allowed()
	return reply, nil
}
