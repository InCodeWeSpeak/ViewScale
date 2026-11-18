//go:build linux && cgo

package window

import (
	"unsafe"
)

/*
#include <stdlib.h>

int vsgtk_open(void);
void vsgtk_build(const char *title, const char *css);
void vsgtk_run(void);
void vsgtk_post(void);
void vsgtk_title(const char *title);
int vsgtk_dark(void);
void vsgtk_faces_clear(int target);
void vsgtk_face(int target, int x, int y, int size, int ringed, const char *letters, const char *klass);
void vsgtk_strip(const char *name, const char *under, int connected, const char *more, const char *badge);
void vsgtk_people_clear(void);
void vsgtk_people_row(const char *name, const char *under);
void vsgtk_people(int shown);
void vsgtk_card(int shown, int command, const char *icon, const char *title, const char *who,
	const char *text, const char *chip, const char *allow, const char *session);
void vsgtk_timer(double fraction, int low, const char *secs);
void vsgtk_list_clear(void);
void vsgtk_list_line(int kind, const char *who, int agent, const char *text, const char *when, int ok, const char *command);
void vsgtk_list_done(int empty);
void vsgtk_pin(void);
void vsgtk_allowed(int shown);
void vsgtk_send(int enabled);
void vsgtk_sheet(int shown);
void vsgtk_focus(int which);
void vsgtk_show(int focus, int urgent);
void vsgtk_hide(void);
const char *vsgtk_entry(void);
void vsgtk_clear_entry(void);
void vsgtk_icon(const void *png, int length);
void vsgtk_beep(void);
*/
import "C"

// The Go side of gtk_linux.c. Every call is made on the window's own thread,
// but gtkPost, which any goroutine may make.

// gtkOpen loads GTK and opens the display, and answers whether both did.
func gtkOpen() bool { return C.vsgtk_open() == 0 }

// gtkBuild makes the window, hidden, styled by css.
func gtkBuild(title, css string) {
	t, s := gtkString(title), gtkString(css)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(s))
	C.vsgtk_build(t, s)
}

// gtkRun is GTK's main loop, which does not end.
func gtkRun() { C.vsgtk_run() }

// gtkPost asks the window's thread to look again: gtkIdle, on that thread.
func gtkPost() { C.vsgtk_post() }

func gtkTitle(title string) {
	t := gtkString(title)
	defer C.free(unsafe.Pointer(t))
	C.vsgtk_title(t)
}

// gtkDark is whether the desktop is dark now.
func gtkDark() bool { return C.vsgtk_dark() != 0 }

// Where a face goes: the strip, or the row of the list of everybody added
// last.
const (
	facesStrip = 0
	facesList  = 1
)

func gtkFacesClear() { C.vsgtk_faces_clear(facesStrip) }

func gtkFace(target, x, y, size int, ringed bool, letters, class string) {
	l, k := gtkString(letters), gtkString(class)
	defer C.free(unsafe.Pointer(l))
	defer C.free(unsafe.Pointer(k))
	C.vsgtk_face(C.int(target), C.int(x), C.int(y), C.int(size), cBool(ringed), l, k)
}

// gtkStrip is the strip's words: the name, the line under it as markup, that
// line in the connected colour or not, Show or Hide (empty for neither), and
// the badge (empty for none).
func gtkStrip(name, under string, connected bool, more, badge string) {
	n, u, m, b := gtkString(name), gtkString(under), gtkString(more), gtkString(badge)
	defer C.free(unsafe.Pointer(n))
	defer C.free(unsafe.Pointer(u))
	defer C.free(unsafe.Pointer(m))
	defer C.free(unsafe.Pointer(b))
	C.vsgtk_strip(n, u, cBool(connected), m, b)
}

func gtkPeopleClear() { C.vsgtk_people_clear() }

func gtkPeopleRow(name, under string) {
	n, u := gtkString(name), gtkString(under)
	defer C.free(unsafe.Pointer(n))
	defer C.free(unsafe.Pointer(u))
	C.vsgtk_people_row(n, u)
}

func gtkPeopleShown(shown bool) { C.vsgtk_people(cBool(shown)) }

// gtkCard shows the question card, or with shown false takes it down. who is
// markup. allow and session label the second and third buttons; an empty
// session leaves the third out.
func gtkCard(shown, command bool, icon, title, who, text, chip, allow, session string) {
	words := []*C.char{gtkString(icon), gtkString(title), gtkString(who), gtkString(text), gtkString(chip), gtkString(allow), gtkString(session)}
	defer func() {
		for _, w := range words {
			C.free(unsafe.Pointer(w))
		}
	}()
	C.vsgtk_card(cBool(shown), cBool(command), words[0], words[1], words[2], words[3], words[4], words[5], words[6])
}

func gtkTimer(fraction float64, low bool, secs string) {
	s := gtkString(secs)
	defer C.free(unsafe.Pointer(s))
	C.vsgtk_timer(C.double(fraction), cBool(low), s)
}

func gtkListClear() { C.vsgtk_list_clear() }

// The kinds of line gtk_linux.c draws.
const (
	gtkTheirs  = 0
	gtkMine    = 1
	gtkSystem  = 2
	gtkOutcome = 3
	gtkDay     = 4
)

func gtkListLine(kind int, who string, agent bool, text, when string, ok bool, command string) {
	words := []*C.char{gtkString(who), gtkString(text), gtkString(when), gtkString(command)}
	defer func() {
		for _, w := range words {
			C.free(unsafe.Pointer(w))
		}
	}()
	C.vsgtk_list_line(C.int(kind), words[0], cBool(agent), words[1], words[2], cBool(ok), words[3])
}

func gtkListDone(empty bool) { C.vsgtk_list_done(cBool(empty)) }

// gtkPin keeps the conversation at its newest line.
func gtkPin() { C.vsgtk_pin() }

func gtkAllowed(shown bool) { C.vsgtk_allowed(cBool(shown)) }

func gtkSendable(enabled bool) { C.vsgtk_send(cBool(enabled)) }

func gtkSheet(shown bool) { C.vsgtk_sheet(cBool(shown)) }

func gtkFocus(which int) { C.vsgtk_focus(C.int(which)) }

// gtkShow puts the window up in front, with the keyboard or without it; urgent
// marks it for attention until it is looked at.
func gtkShow(keyboard, urgent bool) { C.vsgtk_show(cBool(keyboard), cBool(urgent)) }

func gtkHide() { C.vsgtk_hide() }

// gtkEntry is what is in the box being typed in.
func gtkEntry() string { return C.GoString(C.vsgtk_entry()) }

func gtkClearEntry() { C.vsgtk_clear_entry() }

// gtkIcon is the window's mark, from a PNG.
func gtkIcon(png []byte) {
	if len(png) == 0 {
		return
	}
	C.vsgtk_icon(unsafe.Pointer(&png[0]), C.int(len(png)))
}

func gtkBeep() { C.vsgtk_beep() }

func gtkString(text string) *C.char { return C.CString(gtkText(text)) }

func cBool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

//export goGtkEvent
func goGtkEvent(what C.int) { TheChatWindow.event(int(what)) }
