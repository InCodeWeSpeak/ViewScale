package window

import (
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ---- the chime ---- A short sound in the window when somebody else says
// something or joins: the system's own notification sound, so there is
// nothing of ours to ship and the person's sound scheme, or silence, holds.

var (
	winmm           = windows.NewLazySystemDLL("winmm.dll")
	procPlaySound   = winmm.NewProc("PlaySoundW")
	procMessageBeep = user32.NewProc("MessageBeep")
	chimeMu         sync.Mutex
	chimedAt        time.Time
)

// One chime at most this often, however many lines arrive together.
const chimeEvery = 2 * time.Second

// chime plays the instant-message sound, or the default notification where
// the scheme has none, or the information beep.
func chime() {
	chimeMu.Lock()
	if time.Since(chimedAt) < chimeEvery {
		chimeMu.Unlock()
		return
	}
	chimedAt = time.Now()
	chimeMu.Unlock()
	go func() {
		// SND_ALIAS | SND_ASYNC | SND_NODEFAULT
		const flags = 0x00010000 | 0x0001 | 0x0002
		for _, alias := range []string{"Notification.IM", "Notification.Default"} {
			if played, _, _ := procPlaySound.Call(uintptr(unsafe.Pointer(utf16(alias))), 0, flags); played != 0 {
				return
			}
		}
		procMessageBeep.Call(0x40) // MB_ICONINFORMATION
	}()
}
