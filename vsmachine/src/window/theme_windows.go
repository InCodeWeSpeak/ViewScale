package window

import (
	"math"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// ---- the window's look ---- Its colours (palette.go), light or dark as the
// system's own setting for apps says; its type; and its size at the screen's
// scale.

var (
	dwmapi  = windows.NewLazySystemDLL("dwmapi.dll")
	uxtheme = windows.NewLazySystemDLL("uxtheme.dll")

	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
	procSetWindowTheme        = uxtheme.NewProc("SetWindowTheme")
	procSetThreadDpiContext   = user32.NewProc("SetThreadDpiAwarenessContext")
	procGetDpiForWindow       = user32.NewProc("GetDpiForWindow")
)

// systemDark is whether apps are set to dark, for whoever is signed in to the
// session this copy draws in. A copy run by the service is SYSTEM, whose own
// setting is nobody's, so it reads the signed-in person's.
func systemDark() bool {
	root, path := registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	if theUI.role.System {
		sid := sessionUserSID()
		if sid == "" {
			return false
		}
		root, path = registry.USERS, sid+`\`+path
	}
	key, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	light, _, err := key.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}

// sessionUserSID is the account signed in to this copy's session, empty for
// none.
func sessionUserSID() string {
	var here uint32
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &here) != nil {
		return ""
	}
	var token windows.Token
	if windows.WTSQueryUserToken(here, &token) != nil {
		return ""
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return ""
	}
	return user.User.Sid.String()
}

// darkTitle gives the window a title bar to match: DWMWA_USE_IMMERSIVE_DARK_MODE,
// 20, and 19 on the builds of Windows 10 before it had its number.
func darkTitle(hwnd uintptr, dark bool) {
	value := int32(0)
	if dark {
		value = 1
	}
	if answer, _, _ := procDwmSetWindowAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&value)), 4); answer != 0 {
		procDwmSetWindowAttribute.Call(hwnd, 19, uintptr(unsafe.Pointer(&value)), 4)
	}
}

// themeControl gives a native control's scroll bar the theme's colours.
func themeControl(hwnd uintptr, dark bool) {
	name := "Explorer"
	if dark {
		name = "DarkMode_Explorer"
	}
	if procSetWindowTheme.Find() == nil {
		procSetWindowTheme.Call(hwnd, uintptr(unsafe.Pointer(utf16(name))), 0)
	}
}

// perMonitorThread makes the windows this thread creates draw at the screen's
// own scale -- per-monitor DPI awareness, v2 -- rather than stretched by
// Windows and blurred. Only this thread: the rest of the program captures and
// drives the screen as it always has.
func perMonitorThread() {
	if procSetThreadDpiContext.Find() == nil {
		procSetThreadDpiContext.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, (HANDLE)-4
	}
}

// dpiOf is the scale a window is drawn at, 96 at 100%.
func dpiOf(hwnd uintptr) int {
	if procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi != 0 {
			return int(dpi)
		}
	}
	return 96
}

// ---- type ----

// The faces: Segoe UI Variable where Windows 11 has it, Segoe UI before it,
// and Cascadia Mono for a command, Consolas where that is missing.
var (
	uiFace   string
	monoFace string
)

// pickFaces settles on the faces the system has.
func pickFaces(dc uintptr) {
	if uiFace != "" {
		return
	}
	uiFace = haveFace(dc, "Segoe UI Variable Text", "Segoe UI")
	monoFace = haveFace(dc, "Cascadia Mono", "Consolas")
}

// haveFace is want when the system has it, and instead otherwise: GDI hands
// back some other face for one it lacks, and says which.
func haveFace(dc uintptr, want, instead string) string {
	font := newFont(want, -14, 400)
	defer procDeleteObject.Call(font)
	old, _, _ := procSelectObject.Call(dc, font)
	defer procSelectObject.Call(dc, old)
	var name [64]uint16
	procGetTextFace.Call(dc, uintptr(len(name)), uintptr(unsafe.Pointer(&name[0])))
	if strings.EqualFold(windows.UTF16ToString(name[:]), want) {
		return want
	}
	return instead
}

// fontKey is one font the window uses: mono or not, its size in pixels at
// 100%, and its weight.
type fontKey struct {
	mono   bool
	px     int
	weight int
}

// fonts are the window's, made at one scale and made again when it changes.
type fonts struct {
	dpi  int
	made map[fontKey]uintptr
}

func (f *fonts) get(dpi int, k fontKey) uintptr {
	if dpi != f.dpi {
		f.free()
		f.dpi = dpi
	}
	if f.made == nil {
		f.made = map[fontKey]uintptr{}
	}
	if font, ok := f.made[k]; ok {
		return font
	}
	face := uiFace
	if k.mono {
		face = monoFace
	}
	font := newFont(face, -int32(math.Round(float64(k.px)*float64(dpi)/96)), uintptr(k.weight))
	f.made[k] = font
	return font
}

func (f *fonts) free() {
	for _, font := range f.made {
		procDeleteObject.Call(font)
	}
	f.made = nil
}
