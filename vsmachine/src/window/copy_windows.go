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
// screen, keys and sound, and draws the window -- the chat, the questions in
// its bar and the tray -- because the service is in a session with no desktop
// in it. It ends with its connection.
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
	go WatchSystemTray()
	<-conn.Done()
	return 0
}

// RunTrayOnly is a tray in a session other than the one being drawn, and the
// window behind one of its items, which the questions put to this session
// come up in too.
func RunTrayOnly(link string) {
	ctx, end := context.WithCancel(context.Background())
	defer end()
	audit.Use(audit.Open(store.SystemDir(), nil))
	if link != "" {
		ChatDraws = true
		if conn, err := helper.Link(link, helper.Copy{Window: approvals{}}); err == nil {
			linked = conn
			go WatchChat(ctx)
		} else {
			audit.System("Error: Chat window not started.")
		}
	}
	WatchSystemTray()
}
