package window

import (
	"context"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/helper"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
)

// RunCopy is the copy the service starts for the person on the seat, linked
// back until the service lets go of it: the screen and the keys of a Wayland
// session, which the service cannot reach from outside, and the window, for
// chat and questions, where GTK loads and the display opens. One without the
// other still links. It ends with its connection.
func RunCopy(link string, _ bool) int {
	ctx, end := context.WithCancel(context.Background())
	defer end()
	var copy helper.Copy
	if wayland.On() {
		copy.Desktop = desktop.Local{}
	}
	if TheChatWindow.Open(false) {
		copy.Window = approvals{}
	}
	if link == "" || copy.Desktop == nil && copy.Window == nil {
		return 1
	}
	conn, err := helper.Link(link, copy)
	if err != nil {
		return 1
	}
	linked = conn
	if copy.Window != nil {
		go WatchChat(ctx)
	}
	<-conn.Done()
	return 0
}

// RunChatOnly is a Windows concern: a Linux service draws through the one
// copy for whoever is signed in on the seat.
func RunChatOnly(link string) {}
