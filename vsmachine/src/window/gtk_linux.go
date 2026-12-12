//go:build linux && cgo

package window

import (
	"unsafe"
)

/*
#include <stdlib.h>

int vsgtk_open(void);
void vsgtk_build(const char *title, const char *css, const char *hint, const char *allowed_line, const char *stop);
void vsgtk_run(void);
void vsgtk_post(void);
void vsgtk_title(const char *title);
void vsgtk_people(const char *label, int anybody);
void vsgtk_menu_begin(void);
void vsgtk_menu_add(const char *name);
void vsgtk_menu_open(void);
void vsgtk_question(int shown, const char *title, const char *line, const char *command,
	const char *a0, const char *a1, const char *a2);
void vsgtk_timer(double fraction, int low, const char *left);
void vsgtk_chat(const char *text);
void vsgtk_pin(void);
void vsgtk_allowed(int shown);
void vsgtk_send(int enabled);
void vsgtk_focus(int which);
void vsgtk_show(int focus, int urgent);
void vsgtk_hide(void);
const char *vsgtk_entry(void);
void vsgtk_clear_entry(void);
void vsgtk_icon(const void *png, int length);
void vsgtk_beep(void);
int vsgtk_confirm(const char *text);
*/
import "C"

// The Go side of gtk_linux.c. Every call is made on the window's own thread,
// but gtkPost, which any goroutine may make.

// gtkOpen loads GTK and opens the display, and answers whether both did.
func gtkOpen() bool { return C.vsgtk_open() == 0 }

// gtkBuild makes the window, hidden, styled by css, with the message box's
// hint and the allowed row's words.
func gtkBuild(title, css, hint, allowed, stop string) {
	words := []*C.char{gtkString(title), gtkString(css), gtkString(hint), gtkString(allowed), gtkString(stop)}
	defer freeAll(words)
	C.vsgtk_build(words[0], words[1], words[2], words[3], words[4])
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

// gtkPeople labels the button that lists who is connected, greyed out when
// nobody is.
func gtkPeople(label string, anybody bool) {
	l := gtkString(label)
	defer C.free(unsafe.Pointer(l))
	C.vsgtk_people(l, cBool(anybody))
}

// gtkMenu shows the names under the people button.
func gtkMenu(names []string) {
	C.vsgtk_menu_begin()
	for _, name := range names {
		n := gtkString(name)
		C.vsgtk_menu_add(n)
		C.free(unsafe.Pointer(n))
	}
	C.vsgtk_menu_open()
}

// gtkQuestion shows the question, or with shown false takes it down. An empty
// command leaves its box out, and an empty answer its button.
func gtkQuestion(shown bool, title, line, command string, answers [3]string) {
	words := []*C.char{gtkString(title), gtkString(line), gtkString(command), gtkString(answers[0]), gtkString(answers[1]), gtkString(answers[2])}
	defer freeAll(words)
	C.vsgtk_question(cBool(shown), words[0], words[1], words[2], words[3], words[4], words[5])
}

func gtkTimer(fraction float64, low bool, left string) {
	l := gtkString(left)
	defer C.free(unsafe.Pointer(l))
	C.vsgtk_timer(C.double(fraction), cBool(low), l)
}

// gtkChat is the conversation's text.
func gtkChat(text string) {
	t := gtkString(text)
	defer C.free(unsafe.Pointer(t))
	C.vsgtk_chat(t)
}

// gtkPin keeps the conversation at its newest line.
func gtkPin() { C.vsgtk_pin() }

func gtkAllowed(shown bool) { C.vsgtk_allowed(cBool(shown)) }

func gtkSendable(enabled bool) { C.vsgtk_send(cBool(enabled)) }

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

// gtkConfirm asks a yes or no question over the window and answers yes.
func gtkConfirm(text string) bool {
	t := gtkString(text)
	defer C.free(unsafe.Pointer(t))
	return C.vsgtk_confirm(t) != 0
}

func gtkString(text string) *C.char { return C.CString(gtkText(text)) }

func freeAll(words []*C.char) {
	for _, w := range words {
		C.free(unsafe.Pointer(w))
	}
}

func cBool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

//export goGtkEvent
func goGtkEvent(what C.int) { TheChatWindow.event(int(what)) }
