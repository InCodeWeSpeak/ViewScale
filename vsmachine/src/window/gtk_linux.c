//go:build linux && cgo

// The window on a Linux desktop (chat_linux.go), drawn with GTK 3 loaded when
// it is first needed. No GTK header is included and nothing is linked against
// it, so the program runs on a computer without GTK and draws no window there.
// Each GTK, GDK, GIO, GObject and GLib function used is looked up by name in
// libgtk-3.so.0 -- a lookup there finds the libraries it depends on as well --
// and called through a pointer declared here in plain C: a GTK object is a
// void *, an enum an int, a gboolean an int.
//
// The window is laid out as on Windows: who is connected across the top, the
// question card under it, the conversation, the allowed-for-the-session bar and the
// message box, with the list of everybody and the closing sheet over the top.
// How it looks is a style sheet chat_linux.go hands over, in a light and a
// dark version; which one is in force follows the desktop.
//
// All of it runs on the thread that called vsgtk_open, inside gtk_main, but
// vsgtk_post, which any thread may call: g_idle_add is GLib's way in from
// another thread.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE // strcasestr
#endif

#include <dlfcn.h>
#include <stddef.h>
#include <stdint.h>
#include <string.h>
#include <strings.h>

#include "_cgo_export.h"

// What happens in the window, and the parts Go puts the keyboard on, by the
// numbers chat_linux.go uses.
enum {
	VS_SEND = 1, VS_DENY, VS_ALLOW, VS_SESSION, VS_PEOPLE, VS_STOP, VS_KEEP, VS_END, VS_SAY,
	VS_CLOSED = 100, VS_IDLE, VS_TICK, VS_THEME
};

// GTK's own values, for the few of its enums used here.
enum {
	HORIZONTAL = 0, VERTICAL = 1,           // GtkOrientation
	ALIGN_FILL = 0, ALIGN_START = 1, ALIGN_END = 2, ALIGN_CENTER = 3, // GtkAlign
	POLICY_AUTOMATIC = 1, POLICY_NEVER = 2, // GtkPolicyType
	WRAP_WORD_CHAR = 3,                     // GtkWrapMode
	PANGO_WRAP_WORD_CHAR = 2,               // PangoWrapMode
	ELLIPSIZE_END = 3,                      // PangoEllipsizeMode
	JUSTIFY_CENTER = 2,                     // GtkJustification
	STYLE_PRIORITY_APPLICATION = 600
};

static void (*p_g_set_prgname)(const char *);
static int (*p_gtk_init_check)(int *, char ***);
static void (*p_gtk_main)(void);
static unsigned long (*p_g_signal_connect_data)(void *, const char *, void (*)(void), void *, void *, int);
static unsigned (*p_g_idle_add)(int (*)(void *), void *);
static unsigned (*p_g_timeout_add)(unsigned, int (*)(void *), void *);
static void (*p_g_object_unref)(void *);
static void (*p_g_object_get)(void *, const char *, ...);
static void (*p_g_object_set)(void *, const char *, ...);
static void (*p_g_free)(void *);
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
static void (*p_gtk_container_foreach)(void *, void (*)(void *, void *), void *);
static void *(*p_gtk_overlay_new)(void);
static void (*p_gtk_overlay_add_overlay)(void *, void *);
static void *(*p_gtk_box_new)(int, int);
static void (*p_gtk_box_pack_start)(void *, void *, int, int, unsigned);
static void (*p_gtk_box_pack_end)(void *, void *, int, int, unsigned);
static void (*p_gtk_box_set_homogeneous)(void *, int);
static void *(*p_gtk_fixed_new)(void);
static void (*p_gtk_fixed_put)(void *, void *, int, int);
static void *(*p_gtk_stack_new)(void);
static void (*p_gtk_stack_add_named)(void *, void *, const char *);
static void (*p_gtk_stack_set_visible_child_name)(void *, const char *);
static void *(*p_gtk_label_new)(const char *);
static void (*p_gtk_label_set_text)(void *, const char *);
static void (*p_gtk_label_set_markup)(void *, const char *);
static void (*p_gtk_label_set_line_wrap)(void *, int);
static void (*p_gtk_label_set_line_wrap_mode)(void *, int);
static void (*p_gtk_label_set_xalign)(void *, float);
static void (*p_gtk_label_set_ellipsize)(void *, int);
static void (*p_gtk_label_set_max_width_chars)(void *, int);
static void (*p_gtk_label_set_selectable)(void *, int);
static void (*p_gtk_label_set_justify)(void *, int);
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
static void (*p_gtk_text_view_set_top_margin)(void *, int);
static void (*p_gtk_text_view_set_bottom_margin)(void *, int);
static void *(*p_gtk_text_view_get_buffer)(void *);
static void (*p_gtk_text_buffer_set_text)(void *, const char *, int);
static void (*p_gtk_widget_show)(void *);
static void (*p_gtk_widget_show_all)(void *);
static void (*p_gtk_widget_hide)(void *);
static void (*p_gtk_widget_destroy)(void *);
static int (*p_gtk_widget_get_visible)(void *);
static void *(*p_gtk_widget_get_window)(void *);
static void (*p_gtk_widget_grab_focus)(void *);
static void (*p_gtk_widget_set_sensitive)(void *, int);
static void (*p_gtk_widget_set_halign)(void *, int);
static void (*p_gtk_widget_set_valign)(void *, int);
static void (*p_gtk_widget_set_hexpand)(void *, int);
static void (*p_gtk_widget_set_vexpand)(void *, int);
static void (*p_gtk_widget_set_size_request)(void *, int, int);
static void (*p_gtk_widget_set_can_focus)(void *, int);
static void *(*p_gtk_widget_get_style_context)(void *);
static void (*p_gtk_style_context_add_class)(void *, const char *);
static void (*p_gtk_style_context_remove_class)(void *, const char *);
static void *(*p_gtk_css_provider_new)(void);
static int (*p_gtk_css_provider_load_from_data)(void *, const char *, long, void **);
static void (*p_gtk_style_context_add_provider_for_screen)(void *, void *, unsigned);
static void *(*p_gdk_screen_get_default)(void);
static void *(*p_gtk_settings_get_default)(void);
static void (*p_gdk_window_raise)(void *);
static void *(*p_gdk_display_get_default)(void);
static void (*p_gdk_display_beep)(void *);
static void *(*p_gdk_pixbuf_loader_new)(void);
static int (*p_gdk_pixbuf_loader_write)(void *, const unsigned char *, size_t, void **);
static int (*p_gdk_pixbuf_loader_close)(void *, void **);
static void *(*p_gdk_pixbuf_loader_get_pixbuf)(void *);
// GIO's, for GNOME's dark setting; any of them missing is a desktop without it.
static void *(*p_g_settings_schema_source_get_default)(void);
static void *(*p_g_settings_schema_source_lookup)(void *, const char *, int);
static int (*p_g_settings_schema_has_key)(void *, const char *);
static void (*p_g_settings_schema_unref)(void *);
static void *(*p_g_settings_new)(const char *);
static char *(*p_g_settings_get_string)(void *, const char *);

static void *lib;
static void *win;
static int dark;
// The window's parts.
static void *strip_faces, *strip_name, *strip_under, *strip_more, *strip_badge;
static void *people, *people_rows;
static void *card, *card_icon, *card_title, *card_chip, *card_who, *card_command, *command_view,
	*card_bar, *card_secs, *card_deny, *card_allow, *card_session;
static void *chat_stack, *chat_scroll, *chat_list;
static void *allowed;
static void *entry, *send_button;
static void *sheet, *sheet_keep;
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
	LOAD(g_object_get);
	LOAD(g_object_set);
	LOAD(g_free);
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
	LOAD(gtk_container_foreach);
	LOAD(gtk_overlay_new);
	LOAD(gtk_overlay_add_overlay);
	LOAD(gtk_box_new);
	LOAD(gtk_box_pack_start);
	LOAD(gtk_box_pack_end);
	LOAD(gtk_box_set_homogeneous);
	LOAD(gtk_fixed_new);
	LOAD(gtk_fixed_put);
	LOAD(gtk_stack_new);
	LOAD(gtk_stack_add_named);
	LOAD(gtk_stack_set_visible_child_name);
	LOAD(gtk_label_new);
	LOAD(gtk_label_set_text);
	LOAD(gtk_label_set_markup);
	LOAD(gtk_label_set_line_wrap);
	LOAD(gtk_label_set_line_wrap_mode);
	LOAD(gtk_label_set_xalign);
	LOAD(gtk_label_set_ellipsize);
	LOAD(gtk_label_set_max_width_chars);
	LOAD(gtk_label_set_selectable);
	LOAD(gtk_label_set_justify);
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
	MAYBE(gtk_text_view_set_top_margin);
	MAYBE(gtk_text_view_set_bottom_margin);
	LOAD(gtk_text_view_get_buffer);
	LOAD(gtk_text_buffer_set_text);
	LOAD(gtk_widget_show);
	LOAD(gtk_widget_show_all);
	LOAD(gtk_widget_hide);
	LOAD(gtk_widget_destroy);
	LOAD(gtk_widget_get_visible);
	LOAD(gtk_widget_get_window);
	LOAD(gtk_widget_grab_focus);
	LOAD(gtk_widget_set_sensitive);
	LOAD(gtk_widget_set_halign);
	LOAD(gtk_widget_set_valign);
	LOAD(gtk_widget_set_hexpand);
	LOAD(gtk_widget_set_vexpand);
	LOAD(gtk_widget_set_size_request);
	LOAD(gtk_widget_set_can_focus);
	LOAD(gtk_widget_get_style_context);
	LOAD(gtk_style_context_add_class);
	LOAD(gtk_style_context_remove_class);
	LOAD(gtk_css_provider_new);
	LOAD(gtk_css_provider_load_from_data);
	LOAD(gtk_style_context_add_provider_for_screen);
	LOAD(gdk_screen_get_default);
	LOAD(gtk_settings_get_default);
	LOAD(gdk_window_raise);
	LOAD(gdk_display_get_default);
	LOAD(gdk_display_beep);
	MAYBE(gdk_pixbuf_loader_new);
	MAYBE(gdk_pixbuf_loader_write);
	MAYBE(gdk_pixbuf_loader_close);
	MAYBE(gdk_pixbuf_loader_get_pixbuf);
	MAYBE(g_settings_schema_source_get_default);
	MAYBE(g_settings_schema_source_lookup);
	MAYBE(g_settings_schema_has_key);
	MAYBE(g_settings_schema_unref);
	MAYBE(g_settings_new);
	MAYBE(g_settings_get_string);
	// The window's application id on Wayland, and its class on X: the name the
	// desktop entry chat_linux.go writes is found by, for the dock's icon.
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
	// The window stays: Go hides it, or opens the sheet.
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

// ---- light and dark ----

// GNOME's own setting where it has one, which GTK 3 does not follow on its
// own; else a theme whose name says dark.
static void *interface_settings;

static int detect_dark(void) {
	if (p_g_settings_schema_source_get_default && p_g_settings_schema_source_lookup && p_g_settings_schema_has_key &&
		p_g_settings_schema_unref && p_g_settings_new && p_g_settings_get_string) {
		void *source = p_g_settings_schema_source_get_default();
		void *schema = source ? p_g_settings_schema_source_lookup(source, "org.gnome.desktop.interface", 1) : NULL;
		if (schema) {
			int has = p_g_settings_schema_has_key(schema, "color-scheme");
			p_g_settings_schema_unref(schema);
			if (has) {
				if (!interface_settings) interface_settings = p_g_settings_new("org.gnome.desktop.interface");
				char *scheme = p_g_settings_get_string(interface_settings, "color-scheme");
				int prefers = scheme && strcmp(scheme, "prefer-dark") == 0;
				p_g_free(scheme);
				if (prefers) return 1;
			}
		}
	}
	char *theme = NULL;
	p_g_object_get(p_gtk_settings_get_default(), "gtk-theme-name", &theme, NULL);
	int named = theme && strcasestr(theme, "dark") != NULL;
	p_g_free(theme);
	return named;
}

// add_class gives a widget every class named, separated by spaces.
static void add_class(void *widget, const char *names) {
	char one[64];
	while (*names) {
		size_t n = strcspn(names, " ");
		if (n > 0 && n < sizeof one) {
			memcpy(one, names, n);
			one[n] = 0;
			p_gtk_style_context_add_class(p_gtk_widget_get_style_context(widget), one);
		}
		names += n;
		while (*names == ' ') names++;
	}
}

static void remove_class(void *widget, const char *name) {
	p_gtk_style_context_remove_class(p_gtk_widget_get_style_context(widget), name);
}

// apply puts the window in light or dark, and GTK's own widgets with it -- the
// scroll bars, the text box's insides.
static void apply_theme(void) {
	dark = detect_dark();
	if (dark) {
		add_class(win, "dark");
	} else {
		remove_class(win, "dark");
	}
	p_g_object_set(p_gtk_settings_get_default(), "gtk-application-prefer-dark-theme", dark, NULL);
}

static void on_theme(void *object, void *spec, void *data) {
	(void)object;
	(void)spec;
	(void)data;
	int was = dark;
	apply_theme();
	if (was != dark) goGtkEvent(VS_THEME);
}

int vsgtk_dark(void) { return dark; }

// ---- the parts ----

static void *label(const char *klass, int wrap) {
	void *l = p_gtk_label_new("");
	p_gtk_label_set_xalign(l, 0.0f);
	if (wrap) {
		p_gtk_label_set_line_wrap(l, 1);
		p_gtk_label_set_line_wrap_mode(l, PANGO_WRAP_WORD_CHAR);
	} else {
		p_gtk_label_set_ellipsize(l, ELLIPSIZE_END);
	}
	if (klass) add_class(l, klass);
	return l;
}

static void *button(const char *text, const char *klass, int which) {
	void *b = p_gtk_button_new_with_label(text);
	if (klass) add_class(b, klass);
	vs_connect(b, "clicked", (void (*)(void))on_clicked, which);
	return b;
}

static void *box(int orientation, int spacing, const char *klass) {
	void *b = p_gtk_box_new(orientation, spacing);
	if (klass) add_class(b, klass);
	return b;
}

static void destroy_child(void *widget, void *data) {
	(void)data;
	p_gtk_widget_destroy(widget);
}

static void clear(void *container) { p_gtk_container_foreach(container, destroy_child, NULL); }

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

// vsgtk_build makes the window, hidden, with the card, the list of everybody,
// the allowed-for-the-session bar and the sheet hidden in it. Its words are put in
// from Go.
void vsgtk_build(const char *title, const char *css) {
	void *provider = p_gtk_css_provider_new();
	p_gtk_css_provider_load_from_data(provider, css, -1, NULL);
	p_gtk_style_context_add_provider_for_screen(p_gdk_screen_get_default(), provider, STYLE_PRIORITY_APPLICATION);

	win = p_gtk_window_new(0);
	add_class(win, "vs");
	p_gtk_window_set_title(win, title);
	p_gtk_window_set_default_size(win, 400, 560);
	p_gtk_widget_set_size_request(win, 340, 420);
	p_gtk_window_set_icon_name(win, "viewscale");
	vs_connect(win, "delete-event", (void (*)(void))on_delete, 0);
	apply_theme();
	p_g_signal_connect_data(p_gtk_settings_get_default(), "notify::gtk-theme-name", (void (*)(void))on_theme, NULL, NULL, 0);
	if (interface_settings) {
		p_g_signal_connect_data(interface_settings, "changed::color-scheme", (void (*)(void))on_theme, NULL, NULL, 0);
	}

	void *overlay = p_gtk_overlay_new();
	p_gtk_container_add(win, overlay);
	void *page = box(VERTICAL, 0, "page");
	p_gtk_container_add(overlay, page);

	// Who is connected: the faces, their names and state, Show, and a temporary
	// session's badge.
	void *strip = box(HORIZONTAL, 10, "strip");
	strip_faces = p_gtk_fixed_new();
	p_gtk_widget_set_valign(strip_faces, ALIGN_CENTER);
	p_gtk_box_pack_start(strip, strip_faces, 0, 0, 0);
	void *who = box(VERTICAL, 0, NULL);
	p_gtk_widget_set_valign(who, ALIGN_CENTER);
	strip_name = label("name", 0);
	strip_under = label("under", 1);
	p_gtk_box_pack_start(who, strip_name, 0, 0, 0);
	p_gtk_box_pack_start(who, strip_under, 0, 0, 0);
	p_gtk_box_pack_start(strip, who, 1, 1, 0);
	strip_badge = label("badge", 0);
	p_gtk_widget_set_valign(strip_badge, ALIGN_CENTER);
	p_gtk_box_pack_end(strip, strip_badge, 0, 0, 0);
	strip_more = button("Show", "link", VS_PEOPLE);
	p_gtk_widget_set_valign(strip_more, ALIGN_CENTER);
	p_gtk_box_pack_end(strip, strip_more, 0, 0, 0);
	p_gtk_box_pack_start(page, strip, 0, 1, 0);

	// The question card: what is asked and by whom, the command and the rule
	// that held it, the time left on a row of its own, and the buttons, all one
	// width, Deny first.
	card = box(VERTICAL, 8, "card");
	void *head = box(HORIZONTAL, 8, NULL);
	card_icon = label("ask-ic", 0);
	p_gtk_label_set_xalign(card_icon, 0.5f);
	p_gtk_box_pack_start(head, card_icon, 0, 0, 0);
	card_title = label("ask-title", 0);
	p_gtk_box_pack_start(head, card_title, 1, 1, 0);
	card_chip = label("chip", 0);
	p_gtk_widget_set_valign(card_chip, ALIGN_CENTER);
	p_gtk_box_pack_end(head, card_chip, 0, 0, 0);
	p_gtk_box_pack_start(card, head, 0, 1, 0);
	card_who = label("ask-who", 1);
	p_gtk_box_pack_start(card, card_who, 0, 1, 0);
	command_view = p_gtk_text_view_new();
	p_gtk_text_view_set_editable(command_view, 0);
	p_gtk_text_view_set_cursor_visible(command_view, 0);
	p_gtk_text_view_set_wrap_mode(command_view, WRAP_WORD_CHAR);
	p_gtk_text_view_set_monospace(command_view, 1);
	p_gtk_text_view_set_left_margin(command_view, 10);
	p_gtk_text_view_set_right_margin(command_view, 10);
	if (p_gtk_text_view_set_top_margin) p_gtk_text_view_set_top_margin(command_view, 8);
	if (p_gtk_text_view_set_bottom_margin) p_gtk_text_view_set_bottom_margin(command_view, 8);
	card_command = p_gtk_scrolled_window_new(NULL, NULL);
	add_class(card_command, "cmd");
	p_gtk_scrolled_window_set_policy(card_command, POLICY_NEVER, POLICY_AUTOMATIC);
	if (p_gtk_scrolled_window_set_propagate_natural_height) p_gtk_scrolled_window_set_propagate_natural_height(card_command, 1);
	if (p_gtk_scrolled_window_set_max_content_height) p_gtk_scrolled_window_set_max_content_height(card_command, 112);
	p_gtk_container_add(card_command, command_view);
	p_gtk_box_pack_start(card, card_command, 0, 1, 0);
	void *timer = box(HORIZONTAL, 10, "timer");
	card_bar = p_gtk_progress_bar_new();
	p_gtk_widget_set_valign(card_bar, ALIGN_CENTER);
	p_gtk_box_pack_start(timer, card_bar, 1, 1, 0);
	card_secs = label("secs", 0);
	p_gtk_label_set_xalign(card_secs, 1.0f);
	p_gtk_widget_set_size_request(card_secs, 30, -1);
	p_gtk_box_pack_start(timer, card_secs, 0, 0, 0);
	p_gtk_box_pack_start(card, timer, 0, 1, 0);
	void *answers = box(HORIZONTAL, 8, "answers");
	p_gtk_box_set_homogeneous(answers, 1);
	card_deny = button("Deny", "b", VS_DENY);
	// Labelled with the answers each question offers, as it is shown.
	card_allow = button("Allow", "b", VS_ALLOW);
	card_session = button("Always Allow", "b", VS_SESSION);
	p_gtk_box_pack_start(answers, card_deny, 1, 1, 0);
	p_gtk_box_pack_start(answers, card_allow, 1, 1, 0);
	p_gtk_box_pack_start(answers, card_session, 1, 1, 0);
	p_gtk_box_pack_start(card, answers, 0, 1, 0);
	p_gtk_box_pack_start(page, card, 0, 1, 0);

	// The conversation, or "No messages." in its place.
	chat_stack = p_gtk_stack_new();
	p_gtk_widget_set_vexpand(chat_stack, 1);
	chat_scroll = p_gtk_scrolled_window_new(NULL, NULL);
	p_gtk_scrolled_window_set_policy(chat_scroll, POLICY_NEVER, POLICY_AUTOMATIC);
	chat_list = box(VERTICAL, 8, "list");
	p_gtk_widget_set_valign(chat_list, ALIGN_END);
	p_gtk_container_add(chat_scroll, chat_list);
	void *adjustment = p_gtk_scrolled_window_get_vadjustment(chat_scroll);
	p_g_signal_connect_data(adjustment, "changed", (void (*)(void))on_list_changed, NULL, NULL, 0);
	p_g_signal_connect_data(adjustment, "value-changed", (void (*)(void))on_list_scrolled, NULL, NULL, 0);
	p_gtk_stack_add_named(chat_stack, chat_scroll, "list");
	void *empty = label("empty", 0);
	p_gtk_label_set_xalign(empty, 0.5f);
	p_gtk_label_set_text(empty, "No messages.");
	p_gtk_stack_add_named(chat_stack, empty, "empty");
	p_gtk_box_pack_start(page, chat_stack, 1, 1, 0);

	// Anything allowed for the session standing, and Stop allowing.
	allowed = box(HORIZONTAL, 8, "allowed");
	void *allowed_words = label(NULL, 0);
	p_gtk_label_set_text(allowed_words, "Allowed for this session.");
	p_gtk_box_pack_start(allowed, allowed_words, 1, 1, 0);
	p_gtk_box_pack_end(allowed, button("Stop allowing", "link", VS_STOP), 0, 0, 0);
	p_gtk_box_pack_start(page, allowed, 0, 1, 0);

	// The box to type in, which Enter sends, and Send.
	void *composer = box(HORIZONTAL, 8, "composer");
	entry = p_gtk_entry_new();
	add_class(entry, "field");
	p_gtk_entry_set_placeholder_text(entry, "Message");
	vs_connect(entry, "activate", (void (*)(void))on_clicked, VS_SEND);
	p_gtk_box_pack_start(composer, entry, 1, 1, 0);
	send_button = button("Send", "send", VS_SEND);
	p_gtk_box_pack_start(composer, send_button, 0, 0, 0);
	p_gtk_box_pack_start(page, composer, 0, 1, 0);

	// Everybody, one row each, over the conversation.
	people = box(VERTICAL, 0, "pop");
	p_gtk_widget_set_valign(people, ALIGN_START);
	p_gtk_widget_set_halign(people, ALIGN_FILL);
	people_rows = box(VERTICAL, 8, NULL);
	p_gtk_container_add(people, people_rows);
	p_gtk_overlay_add_overlay(overlay, people);

	// "End the session?" over everything, the window dimmed behind it.
	sheet = box(VERTICAL, 0, "dim");
	void *panel = box(VERTICAL, 12, "sheet");
	p_gtk_widget_set_valign(panel, ALIGN_END);
	p_gtk_widget_set_vexpand(panel, 1);
	void *question = label("sheet-title", 0);
	p_gtk_label_set_text(question, "End the session?");
	p_gtk_box_pack_start(panel, question, 0, 1, 0);
	void *choices = box(HORIZONTAL, 8, NULL);
	p_gtk_box_set_homogeneous(choices, 1);
	sheet_keep = button("Keep open", "b", VS_KEEP);
	p_gtk_box_pack_start(choices, sheet_keep, 1, 1, 0);
	p_gtk_box_pack_start(choices, button("End session", "b danger", VS_END), 1, 1, 0);
	p_gtk_box_pack_start(panel, choices, 0, 1, 0);
	p_gtk_box_pack_start(sheet, panel, 1, 1, 0);
	p_gtk_overlay_add_overlay(overlay, sheet);

	p_gtk_widget_show_all(overlay);
	p_gtk_widget_hide(card);
	p_gtk_widget_hide(allowed);
	p_gtk_widget_hide(people);
	p_gtk_widget_hide(sheet);
	p_gtk_widget_hide(strip_more);
	p_gtk_widget_hide(strip_badge);
	// The card's countdown, five times a second so its bar drains smoothly.
	p_g_timeout_add(200, on_tick, NULL);
}

void vsgtk_run(void) { p_gtk_main(); }

void vsgtk_post(void) {
	if (p_g_idle_add) p_g_idle_add(on_idle, NULL);
}

void vsgtk_title(const char *title) { p_gtk_window_set_title(win, title); }

// ---- who is connected ----

// The faces go in the strip's own box, or in the row of the list of everybody
// added last: target 0 is the strip, 1 the list.
static void *people_faces;

void vsgtk_faces_clear(int target) {
	if (target == 0) clear(strip_faces);
}

// vsgtk_face puts one face at x, y in the faces' box: size across, ringed in
// the strip's colour where it sits over another, in its colours by class.
void vsgtk_face(int target, int x, int y, int size, int ringed, const char *letters, const char *klass) {
	void *face = p_gtk_label_new(letters);
	p_gtk_label_set_xalign(face, 0.5f);
	add_class(face, "face");
	add_class(face, klass);
	add_class(face, size >= 34 ? "s34" : size >= 32 ? "s32" : "s28");
	if (ringed) add_class(face, "ring");
	p_gtk_widget_set_size_request(face, size, size);
	p_gtk_fixed_put(target == 0 ? strip_faces : people_faces, face, x, y);
	p_gtk_widget_show(face);
}

void vsgtk_strip(const char *name, const char *under, int connected, const char *more, const char *badge) {
	p_gtk_label_set_text(strip_name, name);
	p_gtk_label_set_markup(strip_under, under);
	if (connected) {
		add_class(strip_under, "connected");
	} else {
		remove_class(strip_under, "connected");
	}
	if (under[0]) {
		p_gtk_widget_show(strip_under);
	} else {
		p_gtk_widget_hide(strip_under);
	}
	if (more[0]) {
		p_gtk_button_set_label(strip_more, more);
		p_gtk_widget_show(strip_more);
	} else {
		p_gtk_widget_hide(strip_more);
	}
	if (badge[0]) {
		p_gtk_label_set_text(strip_badge, badge);
		p_gtk_widget_show(strip_badge);
	} else {
		p_gtk_widget_hide(strip_badge);
	}
}

void vsgtk_people_clear(void) { clear(people_rows); }

// vsgtk_people_row adds one person to the list of everybody: a box for their
// faces, which vsgtk_face fills, and their name with Connected under it.
void vsgtk_people_row(const char *name, const char *under) {
	void *row = box(HORIZONTAL, 10, NULL);
	people_faces = p_gtk_fixed_new();
	p_gtk_widget_set_valign(people_faces, ALIGN_CENTER);
	p_gtk_box_pack_start(row, people_faces, 0, 0, 0);
	void *who = box(VERTICAL, 0, NULL);
	p_gtk_widget_set_valign(who, ALIGN_CENTER);
	void *n = label("name", 0);
	p_gtk_label_set_text(n, name);
	void *u = label("under", 0);
	add_class(u, "connected");
	p_gtk_label_set_markup(u, under);
	p_gtk_box_pack_start(who, n, 0, 0, 0);
	p_gtk_box_pack_start(who, u, 0, 0, 0);
	p_gtk_box_pack_start(row, who, 1, 1, 0);
	p_gtk_box_pack_start(people_rows, row, 0, 1, 0);
	p_gtk_widget_show_all(row);
}

void vsgtk_people(int shown) {
	if (shown) {
		p_gtk_widget_show(people);
	} else {
		p_gtk_widget_hide(people);
	}
}

// ---- the question card ----

void vsgtk_card(int shown, int command, const char *icon, const char *title, const char *who,
	const char *text, const char *chip, const char *allow, const char *session) {
	if (!shown) {
		p_gtk_widget_hide(card);
		p_gtk_window_set_keep_above(win, 0);
		return;
	}
	p_gtk_label_set_text(card_icon, icon);
	p_gtk_label_set_text(card_title, title);
	p_gtk_label_set_markup(card_who, who);
	p_gtk_text_buffer_set_text(p_gtk_text_view_get_buffer(command_view), text, -1);
	p_gtk_label_set_text(card_chip, chip);
	p_gtk_button_set_label(card_allow, allow);
	p_gtk_widget_show(card);
	if (command) {
		p_gtk_widget_show(card_command);
	} else {
		p_gtk_widget_hide(card_command);
	}
	// The third answer, where the question offers one.
	if (session[0]) {
		p_gtk_button_set_label(card_session, session);
		p_gtk_widget_show(card_session);
	} else {
		p_gtk_widget_hide(card_session);
	}
	if (chip[0]) {
		p_gtk_widget_show(card_chip);
	} else {
		p_gtk_widget_hide(card_chip);
	}
	// In front of every other window until it is answered or runs out, where
	// the desktop lets a window ask that.
	p_gtk_window_set_keep_above(win, 1);
}

void vsgtk_timer(double fraction, int low, const char *secs) {
	p_gtk_progress_bar_set_fraction(card_bar, fraction);
	if (low) {
		add_class(card_bar, "low");
	} else {
		remove_class(card_bar, "low");
	}
	p_gtk_label_set_text(card_secs, secs);
}

// ---- the conversation ----

void vsgtk_list_clear(void) { clear(chat_list); }

// vsgtk_list_line adds one line at the foot: kind 0 somebody else's, with
// their name over it, the agent's colour for an agent; 1 the person's own;
// 2 ViewScale's, centred; 3 an outcome, ok or not, with its command; 4 a day.
void vsgtk_list_line(int kind, const char *who, int agent, const char *text, const char *when, int ok, const char *command) {
	void *line;
	switch (kind) {
	case 0:
	case 1: {
		line = box(VERTICAL, 2, NULL);
		p_gtk_widget_set_halign(line, kind == 0 ? ALIGN_START : ALIGN_END);
		if (kind == 0) {
			void *name = label(agent ? "who agent" : "who", 0);
			p_gtk_label_set_text(name, who);
			p_gtk_box_pack_start(line, name, 0, 0, 0);
		}
		void *bubble = label(kind == 0 ? "bubble" : "bubble me", 1);
		p_gtk_label_set_text(bubble, text);
		p_gtk_label_set_max_width_chars(bubble, 34);
		p_gtk_label_set_selectable(bubble, 1);
		p_gtk_widget_set_can_focus(bubble, 0);
		p_gtk_widget_set_halign(bubble, kind == 0 ? ALIGN_START : ALIGN_END);
		p_gtk_box_pack_start(line, bubble, 0, 0, 0);
		void *when_label = label("time", 0);
		p_gtk_label_set_text(when_label, when);
		if (kind == 1) p_gtk_label_set_xalign(when_label, 1.0f);
		p_gtk_box_pack_start(line, when_label, 0, 0, 0);
		break;
	}
	case 3: {
		line = box(HORIZONTAL, 6, "outcome");
		void *mark = label(ok ? "mark ok" : "mark no", 0);
		p_gtk_label_set_text(mark, ok ? "\xe2\x9c\x93" : "\xe2\x9c\x95"); // check and cross
		p_gtk_box_pack_start(line, mark, 0, 0, 0);
		void *words = label(NULL, 0);
		p_gtk_label_set_text(words, text);
		p_gtk_box_pack_start(line, words, 0, 0, 0);
		void *cmd = label("mono", 0);
		p_gtk_label_set_text(cmd, command);
		p_gtk_label_set_selectable(cmd, 1);
		p_gtk_widget_set_can_focus(cmd, 0);
		p_gtk_box_pack_start(line, cmd, 1, 1, 0);
		void *when_label = label("time", 0);
		p_gtk_label_set_text(when_label, when);
		p_gtk_box_pack_end(line, when_label, 0, 0, 0);
		break;
	}
	default: {
		line = label("sys", 1);
		p_gtk_label_set_xalign(line, 0.5f);
		p_gtk_label_set_justify(line, JUSTIFY_CENTER);
		p_gtk_label_set_text(line, text);
		break;
	}
	}
	p_gtk_box_pack_start(chat_list, line, 0, 1, 0);
	p_gtk_widget_show_all(line);
}

void vsgtk_list_done(int empty) {
	p_gtk_stack_set_visible_child_name(chat_stack, empty ? "empty" : "list");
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

void vsgtk_sheet(int shown) {
	if (shown) {
		p_gtk_widget_show(sheet);
		p_gtk_widget_grab_focus(sheet_keep);
	} else {
		p_gtk_widget_hide(sheet);
	}
}

void vsgtk_focus(int which) {
	void *to = which == VS_DENY ? card_deny : which == VS_KEEP ? sheet_keep : entry;
	p_gtk_widget_grab_focus(to);
	// Deny's ring shows whether the window was last used with the keyboard or
	// the mouse.
	if (which == VS_DENY && p_gtk_window_set_focus_visible) p_gtk_window_set_focus_visible(win, 1);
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

// vsgtk_beep is the desktop's bell, the chime where there is no sound theme
// to play.
void vsgtk_beep(void) {
	void *display = p_gdk_display_get_default();
	if (display) p_gdk_display_beep(display);
}
