//go:build linux

package window

import (
	"context"
	"os/exec"
	"sync"
	"time"
)

// ---- the chime ---- A short sound in the window when somebody else says
// something or joins: the desktop's own instant-message sound through
// canberra-gtk-play where it is installed, and GTK's bell where it is not, so
// there is nothing of ours to ship.

var (
	chimeMu  sync.Mutex
	chimedAt time.Time
)

// One chime at most this often, however many lines arrive together.
const chimeEvery = 2 * time.Second

func chime() {
	chimeMu.Lock()
	if time.Since(chimedAt) < chimeEvery {
		chimeMu.Unlock()
		return
	}
	chimedAt = time.Now()
	chimeMu.Unlock()
	go func() {
		if path, err := exec.LookPath("canberra-gtk-play"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if exec.CommandContext(ctx, path, "--id=message-new-instant", "--description=ViewScale").Run() == nil {
				return
			}
		}
		// GTK's bell rings on the window's own thread.
		TheChatWindow.beep.Store(true)
		TheChatWindow.post()
	}()
}
