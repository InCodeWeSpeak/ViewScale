package window

import (
	"context"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/helper"
)

// ---- the copies the service starts ----

// RunCopy is the helper in the session being drawn: it offers the session's
// screen, keys and sound, and draws the window -- the chat and the questions
// -- because the service is in a session with no desktop in it. It ends with
// its connection.
func RunCopy(link string, secure bool) int {
	ctx, end := context.WithCancel(context.Background())
	defer end()
	audit.Use(audit.Open(store.SystemDir(), nil))
	ChatDraws = true
	conn, err := helper.Link(link, helper.Copy{Desktop: desktop.Local{}, Sound: true, Window: approvals{}, Secure: secure})
	if err != nil {
		return 0
	}
	linked = conn
	go WatchChat(ctx)
	<-conn.Done()
	return 0
}

// RunChatOnly is the window in a session other than the one being drawn: the
// chat, and the questions put to every session. It ends with its connection.
func RunChatOnly(link string) {
	ctx, end := context.WithCancel(context.Background())
	defer end()
	audit.Use(audit.Open(store.SystemDir(), nil))
	ChatDraws = true
	conn, err := helper.Link(link, helper.Copy{Window: approvals{}})
	if err != nil {
		audit.System("Error: Chat window not started.")
		return
	}
	linked = conn
	go WatchChat(ctx)
	<-conn.Done()
}
