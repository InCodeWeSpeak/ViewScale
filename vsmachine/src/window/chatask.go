package window

import (
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"sync"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/helper"
)

// local is the daemon this window draws for, when both are this process: a
// Device somebody runs in their own session. It listens once, for as long as
// it runs.
var local struct {
	mu     sync.Mutex
	chat   helper.Chat
	id     int
	listen bool
}

// linked is this copy's connection to the service, in a copy the service
// started.
var linked *helper.Conn

// chatAsk is one ask of the window's: across the connection in a copy the
// service started, and of the daemon in this process otherwise.
func chatAsk(kind byte, body any) (helper.ChatReply, bool) {
	if linked != nil {
		return linked.Chat(kind, body)
	}
	local.mu.Lock()
	chat := local.chat
	if chat != nil && !local.listen {
		local.id, local.listen = chat.Subscribe(), true
	}
	id := local.id
	local.mu.Unlock()
	if chat == nil {
		return helper.ChatReply{Messages: []wire.ChatMessage{}}, true
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return helper.ChatReply{}, false
	}
	return helper.AnswerChat(chat, id, kind, raw), true
}

// drawFor is the daemon this process's window draws for. It listens from the
// window's first ask.
func drawFor(chat helper.Chat) {
	local.mu.Lock()
	defer local.mu.Unlock()
	if local.chat == nil {
		local.chat = chat
	}
}
