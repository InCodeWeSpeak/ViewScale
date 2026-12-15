// Package platform is the operating system's own calls that more than one
// part of the program makes: the Win32 libraries, and the handful of their
// procedures, types and constants the screen, the keys, the clipboard and the
// window all reach. Anything only one package uses stays in that package.
package platform

import "golang.org/x/sys/windows"

var (
	User32   = windows.NewLazySystemDLL("user32.dll")
	GDI32    = windows.NewLazySystemDLL("gdi32.dll")
	Kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	GetDC            = User32.NewProc("GetDC")
	ReleaseDC        = User32.NewProc("ReleaseDC")
	OpenInputDesktop = User32.NewProc("OpenInputDesktop")
	CloseDesktop     = User32.NewProc("CloseDesktop")
	SetThreadDesktop = User32.NewProc("SetThreadDesktop")
)

// Rect is Win32's RECT.
type Rect struct{ Left, Top, Right, Bottom int32 }

// DesktopAllAccess is every right on a desktop, which opening the input
// desktop to follow it asks for.
const DesktopAllAccess = 0x000001FF

// VkControl is the Control key's virtual-key code.
const VkControl = 0x11
