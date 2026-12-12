//go:build linux && cgo

// The window on a Linux desktop (chat_linux.go), drawn with GTK 3 loaded when
// it is first needed. No GTK header is included and nothing is linked against
// it, so the program runs on a computer without GTK and draws no window there.
// Each GTK, GDK, GIO, GObject and GLib function used is looked up by name in
// libgtk-3.so.0 -- a lookup there finds the libraries it depends on as well --
// and called through a pointer declared here in plain C: a GTK object is a
// void *, an enum an int, a gboolean an int.
//
// The window is laid out as on Windows, with GTK's own widgets: who is
// connected on a button at the top right, a question in a frame under it, the
// conversation in a read-only text box, the allowed-for-the-session row and the
// message box. A short style sheet from look_linux.go gives it the light
// colours of palette.go.
//
// All of it runs on the thread that called vsgtk_open, inside gtk_main, but
// vsgtk_post, which any thread may call: g_idle_add is GLib's way in from
// another thread.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif

#include <dlfcn.h>
#include <stddef.h>
#include <stdint.h>
#include <string.h>

#include "_cgo_export.h"

// What happens in the window, and the parts Go puts the keyboard on, by the
// numbers chat_linux.go uses. VS_ANSWER is the first of the three answers.
enum {
	VS_SEND = 1, VS_ANSWER, VS_PEOPLE = 5, VS_STOP, VS_SAY,
	VS_CLOSED = 100, VS_IDLE, VS_TICK
};

// GTK's own values, for the few of its enums used here.
enum {
	HORIZONTAL = 0, VERTICAL = 1,           // GtkOrientation
	ALIGN_FILL = 0, ALIGN_END = 2,          // GtkAlign
	POLICY_AUTOMATIC = 1, POLICY_NEVER = 2, // GtkPolicyType
	WRAP_WORD_CHAR = 3,                     // GtkWrapMode
	PANGO_WRAP_WORD_CHAR = 2,               // PangoWrapMode
	SHADOW_IN = 1,                          // GtkShadowType
	GRAVITY_NORTH_EAST = 3, GRAVITY_SOUTH_EAST = 9, // GdkGravity
	STYLE_PRIORITY_APPLICATION = 600
};

static void (*p_g_set_prgname)(const char *);
static int (*p_gtk_init_check)(int *, char ***);
static void (*p_gtk_main)(void);
static unsigned long (*p_g_signal_connect_data)(void *, const char *, void (*)(void), void *, void *, int);
static unsigned (*p_g_idle_add)(int (*)(void *), void *);
static unsigned (*p_g_timeout_add)(unsigned, int (*)(void *), void *);
static void (*p_g_object_unref)(void *);
static void *(*p_gtk_window_new)(int);
static void (*p_gtk_window_set_title)(void *, const char *);
static void (*p_gtk_window_set_default_size)(void *, int, int);
static void (*p_gtk_window_set_focus_on_map)(void *, int);
static void (*p_gtk_window_present)(void *);
static void (*p_gtk_window_set_keep_above)(void *, int);
static void (*p_gtk_window_set_urgency_hint)(void *, int);
static void (*p_gtk_window_set_icon)(void *, void *);
static void (*p_gtk_window_set_icon_name)(void *, const char *);
static void (*p_gtk_window_set_focus_visible)(void *, int);
static void (*p_gtk_container_add)(void *, void *);
static void (*p_gtk_container_set_border_width)(void *, unsigned);
static void *(*p_gtk_box_new)(int, int);
static void (*p_gtk_box_pack_start)(void *, void *, int, int, unsigned);
static void (*p_gtk_box_pack_end)(void *, void *, int, int, unsigned);
static void *(*p_gtk_frame_new)(const char *);
static void (*p_gtk_frame_set_label)(void *, const char *);
static void *(*p_gtk_label_new)(const char *);
static void (*p_gtk_label_set_text)(void *, const char *);
static void (*p_gtk_label_set_line_wrap)(void *, int);
static void (*p_gtk_label_set_line_wrap_mode)(void *, int);
static void (*p_gtk_label_set_xalign)(void *, float);
static void *(*p_gtk_button_new_with_label)(const char *);
static void (*p_gtk_button_set_label)(void *, const char *);
static void *(*p_gtk_entry_new)(void);
static const char *(*p_gtk_entry_get_text)(void *);
static void (*p_gtk_entry_set_text)(void *, const char *);
static void (*p_gtk_entry_set_placeholder_text)(void *, const char *);
static void *(*p_gtk_progress_bar_new)(void);
static void (*p_gtk_progress_bar_set_fraction)(void *, double);
static void *(*p_gtk_scrolled_window_new)(void *, void *);
static void (*p_gtk_scrolled_window_set_policy)(void *, int, int);
static void (*p_gtk_scrolled_window_set_shadow_type)(void *, int);
static void *(*p_gtk_scrolled_window_get_vadjustment)(void *);
static void (*p_gtk_scrolled_window_set_max_content_height)(void *, int);
static void (*p_gtk_scrolled_window_set_propagate_natural_height)(void *, int);
static double (*p_gtk_adjustment_get_upper)(void *);
static double (*p_gtk_adjustment_get_page_size)(void *);
static double (*p_gtk_adjustment_get_value)(void *);
static void (*p_gtk_adjustment_set_value)(void *, double);
static void *(*p_gtk_text_view_new)(void);
static void (*p_gtk_text_view_set_editable)(void *, int);
static void (*p_gtk_text_view_set_cursor_visible)(void *, int);
static void (*p_gtk_text_view_set_wrap_mode)(void *, int);
static void (*p_gtk_text_view_set_monospace)(void *, int);
static void (*p_gtk_text_view_set_left_margin)(void *, int);
static void (*p_gtk_text_view_set_right_margin)(void *, int);
static void *(*p_gtk_text_view_get_buffer)(void *);
static void (*p_gtk_text_buffer_set_text)(void *, const char *, int);
static void (*p_gtk_widget_show)(void *);
static void (*p_gtk_widget_show_all)(void *);
static void (*p_gtk_widget_hide)(void *);
static void (*p_gtk_widget_destroy)(void *);
static void *(*p_gtk_message_dialog_new)(void *, int, int, int, const char *, ...);
static int (*p_gtk_dialog_run)(void *);
static int (*p_gtk_widget_get_visible)(void *);
static void *(*p_gtk_widget_get_window)(void *);
static void (*p_gtk_widget_grab_focus)(void *);
static void (*p_gtk_widget_set_sensitive)(void *, int);
static void (*p_gtk_widget_set_halign)(void *, int);
static void (*p_gtk_widget_set_vexpand)(void *, int);
static void (*p_gtk_widget_set_size_request)(void *, int, int);
static void *(*p_gtk_widget_get_style_context)(void *);
static void (*p_gtk_style_context_add_class)(void *, const char *);
static void (*p_gtk_style_context_remove_class)(void *, const char *);
static void *(*p_gtk_css_provider_new)(void);
static int (*p_gtk_css_provider_load_from_data)(void *, const char *, long, void **);
static void (*p_gtk_style_context_add_provider_for_screen)(void *, void *, unsigned);
static void *(*p_gdk_screen_get_default)(void);
static void (*p_gdk_window_raise)(void *);
static void *(*p_gdk_display_get_default)(void);
static void (*p_gdk_display_beep)(void *);
static void *(*p_gtk_menu_new)(void);
static void *(*p_gtk_menu_item_new_with_label)(const char *);
static void (*p_gtk_menu_shell_append)(void *, void *);
static void (*p_gtk_menu_popup_at_widget)(void *, void *, int, int, void *);
static void *(*p_gdk_pixbuf_loader_new)(void);
static int (*p_gdk_pixbuf_loader_write)(void *, const unsigned char *, size_t, void **);
static int (*p_gdk_pixbuf_loader_close)(void *, void **);
static void *(*p_gdk_pixbuf_loader_get_pixbuf)(void *);

static void *lib;
static void *win;
// The window's parts.
static void *people_button, *menu;
static void *question, *asking, *command_scroll, *command_view, *bar, *secs, *answers[3];
static void *chat_scroll, *chat_view;
static void *allowed;
static void *entry, *send_button;
// Whether the conversation is kept at its newest line: it is until somebody
// scrolls up, and again when they scroll back down.
static int pinned = 1;

#define LOAD(name) do { \
		p_##name = (__typeof__(p_##name))dlsym(lib, #name); \
		if (!p_##name) return 1; \
	} while (0)

#define MAYBE(name) p_##name = (__typeof__(p_##name))dlsym(lib, #name)

// vsgtk_open loads GTK and opens the display: 0 when both did, 1 for no GTK,
// 2 for no display.
int vsgtk_open(void) {
	lib = dlopen("libgtk-3.so.0", RTLD_NOW | RTLD_GLOBAL);
	if (!lib) return 1;
	LOAD(g_set_prgname);
	LOAD(gtk_init_check);
	LOAD(gtk_main);
	LOAD(g_signal_connect_data);
	LOAD(g_idle_add);
	LOAD(g_timeout_add);
	LOAD(g_object_unref);
	LOAD(gtk_window_new);
	LOAD(gtk_window_set_title);
	LOAD(gtk_window_set_default_size);
	LOAD(gtk_window_set_focus_on_map);
	LOAD(gtk_window_present);
	LOAD(gtk_window_set_keep_above);
	LOAD(gtk_window_set_urgency_hint);
	LOAD(gtk_window_set_icon);
	LOAD(gtk_window_set_icon_name);
	MAYBE(gtk_window_set_focus_visible);
	LOAD(gtk_container_add);
	LOAD(gtk_container_set_border_width);
	LOAD(gtk_box_new);
	LOAD(gtk_box_pack_start);
	LOAD(gtk_box_pack_end);
	LOAD(gtk_frame_new);
	LOAD(gtk_frame_set_label);
	LOAD(gtk_label_new);
	LOAD(gtk_label_set_text);
	LOAD(gtk_label_set_line_wrap);
	LOAD(gtk_label_set_line_wrap_mode);
	LOAD(gtk_label_set_xalign);
	LOAD(gtk_button_new_with_label);
	LOAD(gtk_button_set_label);
	LOAD(gtk_entry_new);
	LOAD(gtk_entry_get_text);
	LOAD(gtk_entry_set_text);
	LOAD(gtk_entry_set_placeholder_text);
	LOAD(gtk_progress_bar_new);
	LOAD(gtk_progress_bar_set_fraction);
	LOAD(gtk_scrolled_window_new);
	LOAD(gtk_scrolled_window_set_policy);
	LOAD(gtk_scrolled_window_set_shadow_type);
	LOAD(gtk_scrolled_window_get_vadjustment);
	MAYBE(gtk_scrolled_window_set_max_content_height);
	MAYBE(gtk_scrolled_window_set_propagate_natural_height);
	LOAD(gtk_adjustment_get_upper);
	LOAD(gtk_adjustment_get_page_size);
	LOAD(gtk_adjustment_get_value);
	LOAD(gtk_adjustment_set_value);
	LOAD(gtk_text_view_new);
	LOAD(gtk_text_view_set_editable);
	LOAD(gtk_text_view_set_cursor_visible);
	LOAD(gtk_text_view_set_wrap_mode);
	LOAD(gtk_text_view_set_monospace);
	LOAD(gtk_text_view_set_left_margin);
	LOAD(gtk_text_view_set_right_margin);
	LOAD(gtk_text_view_get_buffer);
	LOAD(gtk_text_buffer_set_text);
	LOAD(gtk_widget_show);
	LOAD(gtk_widget_show_all);
	LOAD(gtk_widget_hide);
	LOAD(gtk_widget_destroy);
	LOAD(gtk_message_dialog_new);
	LOAD(gtk_dialog_run);
	LOAD(gtk_widget_get_visible);
	LOAD(gtk_widget_get_window);
	LOAD(gtk_widget_grab_focus);
	LOAD(gtk_widget_set_sensitive);
	LOAD(gtk_widget_set_halign);
	LOAD(gtk_widget_set_vexpand);
	LOAD(gtk_widget_set_size_request);
	LOAD(gtk_widget_get_style_context);
	LOAD(gtk_style_context_add_class);
	LOAD(gtk_style_context_remove_class);
	LOAD(gtk_css_provider_new);
	LOAD(gtk_css_provider_load_from_data);
	LOAD(gtk_style_context_add_provider_for_screen);
	LOAD(gdk_screen_get_default);
	LOAD(gdk_window_raise);
	LOAD(gdk_display_get_default);
	LOAD(gdk_display_beep);
	LOAD(gtk_menu_new);
	LOAD(gtk_menu_item_new_with_label);
	LOAD(gtk_menu_shell_append);
	LOAD(gtk_menu_popup_at_widget);
	MAYBE(gdk_pixbuf_loader_new);
	MAYBE(gdk_pixbuf_loader_write);
	MAYBE(gdk_pixbuf_loader_close);
	MAYBE(gdk_pixbuf_loader_get_pixbuf);
	// The window's application id on Wayland, and its class on X: the name the
	// desktop entry look_linux.go writes is found by, for the dock's icon.
	p_g_set_prgname("vsmachine");
	return p_gtk_init_check(NULL, NULL) ? 0 : 2;
}

// ---- what happens in the window, handed to Go ----

static void on_clicked(void *widget, void *data) {
	(void)widget;
	goGtkEvent((int)(intptr_t)data);
}

static int on_delete(void *widget, void *event, void *data) {
	(void)widget;
	(void)event;
	(void)data;
	goGtkEvent(VS_CLOSED);
	// The window stays: Go hides it.
	return 1;
}

static int on_idle(void *data) {
	(void)data;
	goGtkEvent(VS_IDLE);
	return 0;
}

static int on_tick(void *data) {
	(void)data;
	goGtkEvent(VS_TICK);
	return 1;
}

static void vs_connect(void *instance, const char *signal, void (*handler)(void), int which) {
	p_g_signal_connect_data(instance, signal, handler, (void *)(intptr_t)which, NULL, 0);
}

static void set_class(void *widget, const char *name, int on) {
	void *style = p_gtk_widget_get_style_context(widget);
	if (on) {
		p_gtk_style_context_add_class(style, name);
	} else {
		p_gtk_style_context_remove_class(style, name);
	}
}

static void *button(const char *text, int which) {
	void *b = p_gtk_button_new_with_label(text);
	vs_connect(b, "clicked", (void (*)(void))on_clicked, which);
	return b;
}

// text_box is a read-only text box in a scrolled window with a sunken edge.
static void *text_box(void **view, const char *klass) {
	*view = p_gtk_text_view_new();
	p_gtk_text_view_set_editable(*view, 0);
	p_gtk_text_view_set_cursor_visible(*view, 0);
	p_gtk_text_view_set_wrap_mode(*view, WRAP_WORD_CHAR);
	p_gtk_text_view_set_left_margin(*view, 4);
	p_gtk_text_view_set_right_margin(*view, 4);
	set_class(*view, klass, 1);
	void *scroll = p_gtk_scrolled_window_new(NULL, NULL);
	p_gtk_scrolled_window_set_policy(scroll, POLICY_NEVER, POLICY_AUTOMATIC);
	p_gtk_scrolled_window_set_shadow_type(scroll, SHADOW_IN);
	p_gtk_container_add(scroll, *view);
	return scroll;
}

// ---- the conversation kept at its newest line ----

static void on_list_changed(void *adjustment, void *data) {
	(void)data;
	if (pinned) {
		p_gtk_adjustment_set_value(adjustment, p_gtk_adjustment_get_upper(adjustment) - p_gtk_adjustment_get_page_size(adjustment));
	}
}

static void on_list_scrolled(void *adjustment, void *data) {
	(void)data;
	double bottom = p_gtk_adjustment_get_upper(adjustment) - p_gtk_adjustment_get_page_size(adjustment);
	pinned = p_gtk_adjustment_get_value(adjustment) >= bottom - 2;
}

// vsgtk_build makes the window, hidden, with the question and the
// allowed-for-the-session row hidden in it. Its words are put in from Go.
void vsgtk_build(const char *title, const char *css, const char *hint, const char *allowed_line, const char *stop) {
	void *provider = p_gtk_css_provider_new();
	p_gtk_css_provider_load_from_data(provider, css, -1, NULL);
	p_gtk_style_context_add_provider_for_screen(p_gdk_screen_get_default(), provider, STYLE_PRIORITY_APPLICATION);

	win = p_gtk_window_new(0);
	set_class(win, "vs", 1);
	p_gtk_window_set_title(win, title);
	p_gtk_window_set_default_size(win, 400, 560);
	p_gtk_widget_set_size_request(win, 340, 420);
	p_gtk_window_set_icon_name(win, "viewscale");
	vs_connect(win, "delete-event", (void (*)(void))on_delete, 0);

	void *page = p_gtk_box_new(VERTICAL, 6);
	p_gtk_container_set_border_width(page, 10);
	p_gtk_container_add(win, page);

	// Who is connected, on a button at the right that lists them.
	void *top = p_gtk_box_new(HORIZONTAL, 0);
	people_button = button("", VS_PEOPLE);
	p_gtk_box_pack_end(top, people_button, 0, 0, 0);
	p_gtk_box_pack_start(page, top, 0, 1, 0);

	// The question: who asks for what, the command, the time left, and the
	// answers at the right.
	question = p_gtk_frame_new("");
	void *inside = p_gtk_box_new(VERTICAL, 6);
	p_gtk_container_set_border_width(inside, 8);
	p_gtk_container_add(question, inside);
	asking = p_gtk_label_new("");
	p_gtk_label_set_line_wrap(asking, 1);
	p_gtk_label_set_line_wrap_mode(asking, PANGO_WRAP_WORD_CHAR);
	p_gtk_label_set_xalign(asking, 0.0f);
	set_class(asking, "muted", 1);
	p_gtk_box_pack_start(inside, asking, 0, 1, 0);
	command_scroll = text_box(&command_view, "command");
	p_gtk_text_view_set_monospace(command_view, 1);
	if (p_gtk_scrolled_window_set_propagate_natural_height) p_gtk_scrolled_window_set_propagate_natural_height(command_scroll, 1);
	if (p_gtk_scrolled_window_set_max_content_height) p_gtk_scrolled_window_set_max_content_height(command_scroll, 90);
	p_gtk_box_pack_start(inside, command_scroll, 0, 1, 0);
	void *timer = p_gtk_box_new(HORIZONTAL, 6);
	bar = p_gtk_progress_bar_new();
	p_gtk_box_pack_start(timer, bar, 1, 1, 0);
	secs = p_gtk_label_new("");
	set_class(secs, "muted", 1);
	p_gtk_widget_set_size_request(secs, 36, -1);
	p_gtk_label_set_xalign(secs, 1.0f);
	p_gtk_box_pack_start(timer, secs, 0, 0, 0);
	p_gtk_box_pack_start(inside, timer, 0, 1, 0);
	void *row = p_gtk_box_new(HORIZONTAL, 6);
	p_gtk_widget_set_halign(row, ALIGN_END);
	for (int i = 0; i < 3; i++) {
		answers[i] = button("", VS_ANSWER + i);
		p_gtk_widget_set_size_request(answers[i], 75, -1);
		p_gtk_box_pack_start(row, answers[i], 0, 0, 0);
	}
	p_gtk_box_pack_start(inside, row, 0, 1, 0);
	p_gtk_box_pack_start(page, question, 0, 1, 0);

	// The conversation.
	chat_scroll = text_box(&chat_view, "chat");
	p_gtk_widget_set_vexpand(chat_scroll, 1);
	void *adjustment = p_gtk_scrolled_window_get_vadjustment(chat_scroll);
	p_g_signal_connect_data(adjustment, "changed", (void (*)(void))on_list_changed, NULL, NULL, 0);
	p_g_signal_connect_data(adjustment, "value-changed", (void (*)(void))on_list_scrolled, NULL, NULL, 0);
	p_gtk_box_pack_start(page, chat_scroll, 1, 1, 0);

	// Anything allowed for the session standing, and Stop allowing.
	allowed = p_gtk_box_new(HORIZONTAL, 6);
	void *words = p_gtk_label_new(allowed_line);
	p_gtk_label_set_xalign(words, 0.0f);
	p_gtk_box_pack_start(allowed, words, 1, 1, 0);
	p_gtk_box_pack_end(allowed, button(stop, VS_STOP), 0, 0, 0);
	p_gtk_box_pack_start(page, allowed, 0, 1, 0);

	// The message box, which Enter sends, and Send.
	void *composer = p_gtk_box_new(HORIZONTAL, 6);
	entry = p_gtk_entry_new();
	p_gtk_entry_set_placeholder_text(entry, hint);
	vs_connect(entry, "activate", (void (*)(void))on_clicked, VS_SEND);
	p_gtk_box_pack_start(composer, entry, 1, 1, 0);
	send_button = button("Send", VS_SEND);
	p_gtk_widget_set_size_request(send_button, 75, -1);
	p_gtk_box_pack_start(composer, send_button, 0, 0, 0);
	p_gtk_box_pack_start(page, composer, 0, 1, 0);

	p_gtk_widget_show_all(page);
	p_gtk_widget_hide(question);
	p_gtk_widget_hide(allowed);
	// The countdown, five times a second so its bar drains smoothly.
	p_g_timeout_add(200, on_tick, NULL);
}

void vsgtk_run(void) { p_gtk_main(); }

void vsgtk_post(void) { p_g_idle_add(on_idle, NULL); }

void vsgtk_title(const char *title) { p_gtk_window_set_title(win, title); }

// ---- who is connected ----

// vsgtk_people labels the button, and greys it out when nobody is there.
void vsgtk_people(const char *label, int anybody) {
	p_gtk_button_set_label(people_button, label);
	p_gtk_widget_set_sensitive(people_button, anybody);
}

// vsgtk_menu_begin starts the list of who is connected afresh, vsgtk_menu_add
// adds a name to it, and vsgtk_menu_open shows it under the button.
void vsgtk_menu_begin(void) {
	if (menu) p_gtk_widget_destroy(menu);
	menu = p_gtk_menu_new();
}

void vsgtk_menu_add(const char *name) {
	void *item = p_gtk_menu_item_new_with_label(name);
	p_gtk_menu_shell_append(menu, item);
}

void vsgtk_menu_open(void) {
	p_gtk_widget_show_all(menu);
	p_gtk_menu_popup_at_widget(menu, people_button, GRAVITY_SOUTH_EAST, GRAVITY_NORTH_EAST, NULL);
}

// ---- the question ----

// vsgtk_question shows the question, or with shown 0 takes it down. command
// empty leaves the command's box out, and an empty answer its button.
void vsgtk_question(int shown, const char *title, const char *line, const char *command,
	const char *a0, const char *a1, const char *a2) {
	if (!shown) {
		p_gtk_widget_hide(question);
		p_gtk_window_set_keep_above(win, 0);
		return;
	}
	p_gtk_frame_set_label(question, title);
	p_gtk_label_set_text(asking, line);
	p_gtk_text_buffer_set_text(p_gtk_text_view_get_buffer(command_view), command, -1);
	const char *labels[3] = {a0, a1, a2};
	p_gtk_widget_show(question);
	for (int i = 0; i < 3; i++) {
		p_gtk_button_set_label(answers[i], labels[i]);
		if (labels[i][0]) {
			p_gtk_widget_show(answers[i]);
		} else {
			p_gtk_widget_hide(answers[i]);
		}
	}
	if (command[0]) {
		p_gtk_widget_show(command_scroll);
	} else {
		p_gtk_widget_hide(command_scroll);
	}
	// In front of every other window until it is answered or runs out, where
	// the desktop lets a window ask that.
	p_gtk_window_set_keep_above(win, 1);
}

void vsgtk_timer(double fraction, int low, const char *left) {
	p_gtk_progress_bar_set_fraction(bar, fraction);
	set_class(bar, "low", low);
	p_gtk_label_set_text(secs, left);
}

// ---- the conversation ----

void vsgtk_chat(const char *text) {
	p_gtk_text_buffer_set_text(p_gtk_text_view_get_buffer(chat_view), text, -1);
}

// vsgtk_pin keeps the conversation at its newest line from here on.
void vsgtk_pin(void) {
	pinned = 1;
	on_list_changed(p_gtk_scrolled_window_get_vadjustment(chat_scroll), NULL);
}

// ---- the rest ----

void vsgtk_allowed(int shown) {
	if (shown) {
		p_gtk_widget_show(allowed);
	} else {
		p_gtk_widget_hide(allowed);
	}
}

void vsgtk_send(int enabled) { p_gtk_widget_set_sensitive(send_button, enabled); }

void vsgtk_focus(int which) {
	void *to = which == VS_ANSWER ? answers[0] : entry;
	p_gtk_widget_grab_focus(to);
	// Deny's ring shows whether the window was last used with the keyboard or
	// the mouse.
	if (which == VS_ANSWER && p_gtk_window_set_focus_visible) p_gtk_window_set_focus_visible(win, 1);
}

// vsgtk_show puts the window up in front: presented, taking the keyboard, or
// shown and raised without it. urgent marks it in the dock and the task bar
// until it is looked at.
void vsgtk_show(int focus, int urgent) {
	if (urgent) p_gtk_window_set_urgency_hint(win, 1);
	if (focus) {
		p_gtk_window_set_focus_on_map(win, 1);
		p_gtk_window_present(win);
		return;
	}
	p_gtk_window_set_focus_on_map(win, 0);
	if (!p_gtk_widget_get_visible(win)) {
		p_gtk_widget_show(win);
		return;
	}
	void *gdk = p_gtk_widget_get_window(win);
	if (gdk) p_gdk_window_raise(gdk);
}

void vsgtk_hide(void) { p_gtk_widget_hide(win); }

const char *vsgtk_entry(void) { return p_gtk_entry_get_text(entry); }

void vsgtk_clear_entry(void) { p_gtk_entry_set_text(entry, ""); }

// vsgtk_icon is the mark for the window's title bar and an X dock, from a PNG.
void vsgtk_icon(const void *png, int length) {
	if (!p_gdk_pixbuf_loader_new || !p_gdk_pixbuf_loader_write || !p_gdk_pixbuf_loader_close || !p_gdk_pixbuf_loader_get_pixbuf) return;
	void *loader = p_gdk_pixbuf_loader_new();
	if (p_gdk_pixbuf_loader_write(loader, png, (size_t)length, NULL) && p_gdk_pixbuf_loader_close(loader, NULL)) {
		void *pixbuf = p_gdk_pixbuf_loader_get_pixbuf(loader);
		if (pixbuf) p_gtk_window_set_icon(win, pixbuf);
	}
	p_g_object_unref(loader);
}

// vsgtk_confirm asks a yes or no question over the window, and answers 1 for
// yes. Modal: the window waits for the answer.
int vsgtk_confirm(const char *text) {
	// GTK_DIALOG_MODAL | GTK_DIALOG_DESTROY_WITH_PARENT, GTK_MESSAGE_QUESTION,
	// GTK_BUTTONS_YES_NO
	void *dialog = p_gtk_message_dialog_new(win, 1 | 2, 2, 4, "%s", text);
	int said = p_gtk_dialog_run(dialog);
	p_gtk_widget_destroy(dialog);
	return said == -8; // GTK_RESPONSE_YES
}

// vsgtk_beep is the desktop's bell, the chime where there is no sound theme
// to play.
void vsgtk_beep(void) {
	void *display = p_gdk_display_get_default();
	if (display) p_gdk_display_beep(display);
}
