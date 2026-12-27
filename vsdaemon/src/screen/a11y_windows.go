//go:build windows

package screen

import (
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/platform"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"golang.org/x/sys/windows"
)

var (
	uiaOle32               = windows.NewLazySystemDLL("ole32.dll")
	uiaCoInitializeEx      = uiaOle32.NewProc("CoInitializeEx")
	uiaCoUninitialize      = uiaOle32.NewProc("CoUninitialize")
	uiaCoCreateInstance    = uiaOle32.NewProc("CoCreateInstance")
	uiaOleAut32            = windows.NewLazySystemDLL("oleaut32.dll")
	uiaSysFreeString       = uiaOleAut32.NewProc("SysFreeString")
	uiaGetForegroundWindow = platform.User32.NewProc("GetForegroundWindow")
)

const (
	coinitMultithreaded = 0x0
	clsctxInprocServer  = 0x1

	uiaValuePatternID  = 10002
	uiaTogglePatternID = 10015
	uiaToggleStateOn   = 1
)

var (
	clsidCUIAutomation       = windows.GUID{Data1: 0xff48dba4, Data2: 0x60ef, Data3: 0x4201, Data4: [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidIUIAutomation         = windows.GUID{Data1: 0x30cbe57d, Data2: 0xd9d0, Data3: 0x452a, Data4: [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}
	iidIUIAutomationValuePat = windows.GUID{Data1: 0xa94cd8b1, Data2: 0x0844, Data3: 0x4cd6, Data4: [8]byte{0x9d, 0x2d, 0x64, 0x05, 0x37, 0xab, 0x39, 0xe9}}
	iidIUIAutomationToggle   = windows.GUID{Data1: 0x94cf8058, Data2: 0x9b8d, Data3: 0x4ab9, Data4: [8]byte{0x8b, 0xfd, 0x4c, 0xd0, 0xa3, 0x3c, 0x8c, 0x70}}
)

// COM vtable slots verified against UIAutomationClient.idl.
const (
	vtRelease = 2

	// IUIAutomation
	vtUIAGetRootElement         = 5
	vtUIAElementFromHandle      = 6
	vtUIAGetControlViewWalker   = 14

	// IUIAutomationTreeWalker
	vtWalkerFirstChild  = 4
	vtWalkerNextSibling = 6

	// IUIAutomationElement
	vtElGetCurrentPatternAs    = 14
	vtElCurrentControlType     = 21
	vtElCurrentName            = 23
	vtElCurrentHasKeyboardFocus = 26
	vtElCurrentIsPassword      = 35
	vtElCurrentNativeHWND      = 36
	vtElCurrentIsOffscreen     = 38
	vtElCurrentBoundingRect    = 43

	// IUIAutomationValuePattern / IUIAutomationTogglePattern
	vtValueCurrentValue        = 4
	vtToggleCurrentToggleState = 4
)

func comCall(obj uintptr, slot uintptr, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + slot*unsafe.Sizeof(uintptr(0))))
	all := make([]uintptr, 1+len(args))
	all[0] = obj
	copy(all[1:], args)
	r1, _, _ := syscall.SyscallN(fn, all...)
	return r1
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, vtRelease)
	}
}

func comOK(hr uintptr) bool { return int32(hr) >= 0 }

// Read walks the Windows desktop's UI Automation control tree and returns
// visible elements with normalized 0..1 coordinates inside CaptureRect.
func Read() (wire.ScreenReadResult, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := uiaCoInitializeEx.Call(0, coinitMultithreaded)
	if comOK(hr) {
		defer uiaCoUninitialize.Call()
	}

	var uia uintptr
	hr, _, _ = uiaCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidCUIAutomation)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIUIAutomation)),
		uintptr(unsafe.Pointer(&uia)),
	)
	if !comOK(hr) || uia == 0 {
		return wire.ScreenReadResult{}, wire.FeatureUnavailable("no_accessibility", "Screen read", "UI Automation unavailable")
	}
	defer comRelease(uia)

	var walker uintptr
	if !comOK(comCall(uia, vtUIAGetControlViewWalker, uintptr(unsafe.Pointer(&walker)))) || walker == 0 {
		return wire.ScreenReadResult{}, wire.FeatureUnavailable("no_accessibility", "Screen read", "UI Automation walker unavailable")
	}
	defer comRelease(walker)

	rx, ry, rw, rh := CaptureRect()
	w := &uiaWalker{
		walker:   walker,
		rx:       rx,
		ry:       ry,
		rw:       rw,
		rh:       rh,
		deadline: time.Now().Add(ReadLimit),
	}

	// Walk the foreground window first so it is never truncated if the desktop
	// has many background windows.
	fgHWND, _, _ := uiaGetForegroundWindow.Call()
	if fgHWND != 0 {
		var fg uintptr
		if comOK(comCall(uia, vtUIAElementFromHandle, fgHWND, uintptr(unsafe.Pointer(&fg)))) && fg != 0 {
			w.walk(fg, 0)
			comRelease(fg)
		}
	}

	var root uintptr
	if comOK(comCall(uia, vtUIAGetRootElement, uintptr(unsafe.Pointer(&root)))) && root != 0 {
		defer comRelease(root)
		var child uintptr
		if comOK(comCall(walker, vtWalkerFirstChild, root, uintptr(unsafe.Pointer(&child)))) {
			for child != 0 && !w.truncated && time.Now().Before(w.deadline) {
				var hwnd uintptr
				comCall(child, vtElCurrentNativeHWND, uintptr(unsafe.Pointer(&hwnd)))
				if fgHWND == 0 || hwnd != fgHWND {
					w.walk(child, 0)
				}
				var next uintptr
				if !comOK(comCall(walker, vtWalkerNextSibling, child, uintptr(unsafe.Pointer(&next)))) {
					comRelease(child)
					break
				}
				comRelease(child)
				child = next
			}
			comRelease(child)
		}
	}

	out := wire.ScreenReadResult{
		Width:     rw,
		Height:    rh,
		Elements:  w.out,
		Truncated: w.truncated,
	}
	if out.Elements == nil {
		out.Elements = []wire.ScreenElement{}
	}
	return out, nil
}

type uiaWalker struct {
	walker         uintptr
	rx, ry, rw, rh int
	deadline       time.Time
	out            []wire.ScreenElement
	truncated      bool
}

func (w *uiaWalker) walk(el uintptr, depth int) {
	if el == 0 || depth > a11yMaxDepth || w.truncated || time.Now().After(w.deadline) {
		return
	}

	var offscreen int32
	if comOK(comCall(el, vtElCurrentIsOffscreen, uintptr(unsafe.Pointer(&offscreen)))) && offscreen != 0 {
		return
	}

	var ctrlType int32
	comCall(el, vtElCurrentControlType, uintptr(unsafe.Pointer(&ctrlType)))
	role := uiaRoleName(ctrlType)

	name := ClipText(uiaBSTR(el, vtElCurrentName))

	var isPass int32
	comCall(el, vtElCurrentIsPassword, uintptr(unsafe.Pointer(&isPass)))

	var val string
	if isPass == 0 && (role == "textbox" || role == "combobox" || role == "spinbutton" || role == "slider") {
		val = ClipText(uiaValue(el))
		if val == name {
			val = ""
		}
	}
	if isPass != 0 {
		role = "password"
	}

	var rect platform.Rect
	if comOK(comCall(el, vtElCurrentBoundingRect, uintptr(unsafe.Pointer(&rect)))) {
		bw := int(rect.Right - rect.Left)
		bh := int(rect.Bottom - rect.Top)
		emit := role != "" && (!a11yContainerRole(role) || name != "" || val != "")
		if emit {
			if x, y, nw, nh, inside := NormalizeBox(w.rx, w.ry, w.rw, w.rh, int(rect.Left), int(rect.Top), bw, bh); inside {
				if len(w.out) >= a11yMaxElements {
					w.truncated = true
					return
				}
				var focused int32
				comCall(el, vtElCurrentHasKeyboardFocus, uintptr(unsafe.Pointer(&focused)))
				item := wire.ScreenElement{
					Role:    role,
					Name:    name,
					Value:   val,
					X:       x,
					Y:       y,
					W:       nw,
					H:       nh,
					Focused: focused != 0,
				}
				if role == "checkbox" || role == "radio" || role == "toggle" || role == "button" {
					if checked, ok := uiaChecked(el); ok {
						item.Checked = &checked
					}
				}
				w.out = append(w.out, item)
			}
		}
	}

	var child uintptr
	if !comOK(comCall(w.walker, vtWalkerFirstChild, el, uintptr(unsafe.Pointer(&child)))) {
		return
	}
	for child != 0 && !w.truncated && time.Now().Before(w.deadline) {
		w.walk(child, depth+1)
		var next uintptr
		if !comOK(comCall(w.walker, vtWalkerNextSibling, child, uintptr(unsafe.Pointer(&next)))) {
			comRelease(child)
			return
		}
		comRelease(child)
		child = next
	}
	comRelease(child)
}

func uiaBSTR(obj uintptr, slot uintptr) string {
	var bstr uintptr
	if !comOK(comCall(obj, slot, uintptr(unsafe.Pointer(&bstr)))) || bstr == 0 {
		return ""
	}
	defer uiaSysFreeString.Call(bstr)
	return windows.UTF16PtrToString((*uint16)(unsafe.Pointer(bstr)))
}

func uiaValue(el uintptr) string {
	var pat uintptr
	if !comOK(comCall(el, vtElGetCurrentPatternAs, uiaValuePatternID, uintptr(unsafe.Pointer(&iidIUIAutomationValuePat)), uintptr(unsafe.Pointer(&pat)))) || pat == 0 {
		return ""
	}
	defer comRelease(pat)
	return uiaBSTR(pat, vtValueCurrentValue)
}

func uiaChecked(el uintptr) (bool, bool) {
	var pat uintptr
	if !comOK(comCall(el, vtElGetCurrentPatternAs, uiaTogglePatternID, uintptr(unsafe.Pointer(&iidIUIAutomationToggle)), uintptr(unsafe.Pointer(&pat)))) || pat == 0 {
		return false, false
	}
	defer comRelease(pat)
	var state int32
	if !comOK(comCall(pat, vtToggleCurrentToggleState, uintptr(unsafe.Pointer(&state)))) {
		return false, false
	}
	return state == uiaToggleStateOn, true
}

func uiaRoleName(id int32) string {
	switch id {
	case 50000:
		return "button"
	case 50001:
		return "calendar"
	case 50002:
		return "checkbox"
	case 50003:
		return "combobox"
	case 50004:
		return "textbox"
	case 50005:
		return "link"
	case 50006:
		return "image"
	case 50007:
		return "listitem"
	case 50008:
		return "list"
	case 50009:
		return "menu"
	case 50010:
		return "menubar"
	case 50011:
		return "menuitem"
	case 50012:
		return "progressbar"
	case 50013:
		return "radio"
	case 50014:
		return "scrollbar"
	case 50015:
		return "slider"
	case 50016:
		return "spinbutton"
	case 50017:
		return "statusbar"
	case 50018:
		return "tab_list"
	case 50019:
		return "tab"
	case 50020:
		return "text"
	case 50021:
		return "toolbar"
	case 50022:
		return "tooltip"
	case 50023:
		return "tree"
	case 50024:
		return "treeitem"
	case 50025:
		return "custom"
	case 50026:
		return "group"
	case 50027:
		return "thumb"
	case 50028:
		return "table"
	case 50029:
		return "cell"
	case 50030:
		return "document"
	case 50031:
		return "button"
	case 50032:
		return "window"
	case 50033:
		return "pane"
	case 50034:
		return "header"
	case 50035:
		return "heading"
	case 50036:
		return "table"
	case 50037:
		return "titlebar"
	case 50038:
		return "separator"
	case 50040:
		return "toolbar"
	default:
		return ""
	}
}
