package platform

import (
	"time"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"golang.org/x/sys/windows"
)

// The clipboard belongs to a window station, which belongs to a session: the
// service is in session 0 and the person is not, so what the service can read
// is not what they just copied.

var (
	scrOpenClipboard     = User32.NewProc("OpenClipboard")
	scrCloseClipboard    = User32.NewProc("CloseClipboard")
	scrGetClipboardData  = User32.NewProc("GetClipboardData")
	scrIsFormatAvailable = User32.NewProc("IsClipboardFormatAvailable")
	scrGlobalLock        = Kernel32.NewProc("GlobalLock")
	scrGlobalUnlock      = Kernel32.NewProc("GlobalUnlock")
)

const cfUnicodeText = 13

var errClipboardEmpty = wire.InState("clipboard_empty", "Clipboard", "empty")

// ClipboardText reads the text on the session's clipboard. A few tries over a
// fifth of a second handle another program holding the clipboard briefly.
func ClipboardText() (string, error) {
	if ok, _, _ := scrIsFormatAvailable.Call(cfUnicodeText); ok == 0 {
		return "", errClipboardEmpty
	}
	var opened bool
	for i := 0; i < 10; i++ {
		if ok, _, _ := scrOpenClipboard.Call(0); ok != 0 {
			opened = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !opened {
		return "", wire.Failed("clipboard_busy", "Clipboard read", "locked by another program")
	}
	defer scrCloseClipboard.Call()

	handle, _, _ := scrGetClipboardData.Call(cfUnicodeText)
	if handle == 0 {
		return "", errClipboardEmpty
	}
	pointer, _, _ := scrGlobalLock.Call(handle)
	if pointer == 0 {
		return "", wire.Failed(wire.CodeFailed, "Clipboard read", "GlobalLock failed")
	}
	defer scrGlobalUnlock.Call(handle)
	return windows.UTF16PtrToString((*uint16)(unsafe.Pointer(pointer))), nil
}
