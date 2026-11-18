package platform

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"time"
	"unsafe"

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

// The clipboard is a shared thing and another program may hold it for a moment;
// a few tries over a fifth of a second is what every program that reads it does
// rather than failing on the first refusal.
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
	// Locked, so Windows will not move it until the unlock below: the address is
	// stable for exactly as long as it is read.
	defer scrGlobalUnlock.Call(handle)
	return windows.UTF16PtrToString((*uint16)(unsafe.Pointer(pointer))), nil
}

var (
	scrEmptyClipboard   = User32.NewProc("EmptyClipboard")
	scrSetClipboardData = User32.NewProc("SetClipboardData")
	scrGlobalAlloc      = Kernel32.NewProc("GlobalAlloc")
	scrGlobalFree       = Kernel32.NewProc("GlobalFree")
)

// GMEM_MOVEABLE: the clipboard takes ownership of the block, and only a
// moveable one may be given to it.
const gmemMoveable = 0x0002

// SetClipboardText puts text on the clipboard of the session this is drawing,
// so a paste from the far end is a paste and not a burst of typing: the text
// arrives whole, in one operation, whatever the keyboard layout there is, and
// pasting again on that computer gives the same thing.
func SetClipboardText(text string) error {
	utf16, err := windows.UTF16FromString(text)
	if err != nil {
		return err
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
		return wire.Failed("clipboard_busy", "Clipboard write", "locked by another program")
	}
	defer scrCloseClipboard.Call()

	size := uintptr(len(utf16) * 2)
	block, _, _ := scrGlobalAlloc.Call(gmemMoveable, size)
	if block == 0 {
		return wire.Failed(wire.CodeFailed, "Clipboard write", "GlobalAlloc failed")
	}
	at, _, _ := scrGlobalLock.Call(block)
	if at == 0 {
		scrGlobalFree.Call(block)
		return wire.Failed(wire.CodeFailed, "Clipboard write", "GlobalLock failed")
	}
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(at)), len(utf16)), utf16)
	scrGlobalUnlock.Call(block)

	scrEmptyClipboard.Call()
	if ok, _, _ := scrSetClipboardData.Call(cfUnicodeText, block); ok == 0 {
		scrGlobalFree.Call(block)
		return wire.Failed(wire.CodeFailed, "Clipboard write", "SetClipboardData failed")
	}
	return nil
}

