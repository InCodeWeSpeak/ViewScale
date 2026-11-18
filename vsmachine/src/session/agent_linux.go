package session

import (
	"context"
	"bufio"
	"os"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
)

// RunAgent is the copy the service starts for the person on the seat, linked
// back until the service lets go of it: the screen and the keys of a Wayland
// session, and the window, for chat and approval, where GTK loads and the
// display opens. One without the other still links. It is handed the secret
// on its standard input, and ends when any of its links
// closes, which is the service letting go of all of them.
func RunAgent(r role.Role, address string, _ bool) int {
	ctx, end := context.WithCancel(context.Background())
	defer end()
	in := bufio.NewReader(os.Stdin)
	secret, _ := in.ReadString('\n')
	secret = strings.TrimSpace(secret)
	if address == "" || secret == "" {
		return 1
	}
	ended := make(chan struct{}, 3)
	held := 0
	hold := func(answer func()) {
		held++
		go func() {
			answer()
			ended <- struct{}{}
		}()
	}
	if wayland.On(r) {
		if frames, err := bridge.Dial(address, secret, bridge.RoleFrames); err == nil {
			if input, err := bridge.Dial(address, secret, bridge.RoleInput); err == nil {
				f := frameServer{role: r}
				s := inputServer{role: r}
				hold(func() {
					defer f.close()
					bridge.Serve(frames, f.answer)
				})
				hold(func() {
					defer s.close()
					bridge.Serve(input, s.answer)
				})
			} else {
				frames.Close()
			}
		}
	}
	if window.TheChatWindow.Open(false) {
		if chat, err := bridge.Dial(address, secret, bridge.RoleChat); err == nil {
			if approve, err := bridge.Dial(address, secret, bridge.RoleApprove); err == nil {
				bridge.ChatUp = chat
				go window.WatchChat(ctx)
				hold(func() { window.AnswerApprove(approve) })
			} else {
				chat.Close()
			}
		}
	}
	if held == 0 {
		return 1
	}
	<-ended
	return 0
}
