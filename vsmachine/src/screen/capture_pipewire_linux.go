//go:build linux

package screen

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"time"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
)

/*
#cgo CFLAGS: -D_REENTRANT -I/usr/include/pipewire-0.3 -I/usr/include/spa-0.2
#include <pipewire/pipewire.h>
#include <spa/param/video/format-utils.h>
#include <dlfcn.h>
#include <string.h>
#include <stdlib.h>

// libpipewire is opened at the first capture rather than linked: a computer with
// no desktop has no PipeWire, and a linked library the loader cannot find stops
// the binary before main, so it could not even install there. The headers still
// give the types and the inline spa_ helpers; every pw_ call below goes through a
// pointer filled from the library, by the defines after vs_pw_load.
#define VS_PW_FUNCS(X) X(pw_init) X(pw_thread_loop_new) X(pw_thread_loop_get_loop) 	X(pw_thread_loop_lock) X(pw_thread_loop_unlock) X(pw_thread_loop_start) X(pw_thread_loop_stop) 	X(pw_thread_loop_destroy) X(pw_context_new) X(pw_context_connect) X(pw_context_destroy) 	X(pw_core_disconnect) X(pw_properties_new) X(pw_stream_new) X(pw_stream_add_listener) 	X(pw_stream_connect) X(pw_stream_update_params) X(pw_stream_dequeue_buffer) 	X(pw_stream_queue_buffer) X(pw_stream_destroy)
#define VS_PW_DECLARE(f) static __typeof__(f) *p_##f;
VS_PW_FUNCS(VS_PW_DECLARE)

// vs_pw_load opens libpipewire once: 0 when every function was found.
static int vs_pw_load(void) {
	static int state; // 0 not tried, 1 loaded, -1 missing
	if (state != 0) return state > 0 ? 0 : -1;
	state = -1;
	void *lib = dlopen("libpipewire-0.3.so.0", RTLD_NOW | RTLD_GLOBAL);
	if (lib == NULL) return -1;
#define VS_PW_RESOLVE(f) if ((p_##f = (__typeof__(p_##f))dlsym(lib, #f)) == NULL) return -1;
	VS_PW_FUNCS(VS_PW_RESOLVE)
	state = 1;
	return 0;
}

#define pw_init (*p_pw_init)
#define pw_thread_loop_new (*p_pw_thread_loop_new)
#define pw_thread_loop_get_loop (*p_pw_thread_loop_get_loop)
#define pw_thread_loop_lock (*p_pw_thread_loop_lock)
#define pw_thread_loop_unlock (*p_pw_thread_loop_unlock)
#define pw_thread_loop_start (*p_pw_thread_loop_start)
#define pw_thread_loop_stop (*p_pw_thread_loop_stop)
#define pw_thread_loop_destroy (*p_pw_thread_loop_destroy)
#define pw_context_new (*p_pw_context_new)
#define pw_context_connect (*p_pw_context_connect)
#define pw_context_destroy (*p_pw_context_destroy)
#define pw_core_disconnect (*p_pw_core_disconnect)
#define pw_properties_new (*p_pw_properties_new)
#define pw_stream_new (*p_pw_stream_new)
#define pw_stream_add_listener (*p_pw_stream_add_listener)
#define pw_stream_connect (*p_pw_stream_connect)
#define pw_stream_update_params (*p_pw_stream_update_params)
#define pw_stream_dequeue_buffer (*p_pw_stream_dequeue_buffer)
#define pw_stream_queue_buffer (*p_pw_stream_queue_buffer)
#define pw_stream_destroy (*p_pw_stream_destroy)

// One capture at a time, so the stream and its frame live in file globals rather
// than a per-call handle. capture.go keeps a single capturer for all viewers.
static struct pw_thread_loop *g_loop;
static struct pw_context *g_ctx;
static struct pw_core *g_core;
static struct pw_stream *g_stream;
static struct spa_hook g_listener;
static int g_w, g_h;
static unsigned char *g_buf;
static int g_buflen;
static int g_have;
// g_dead is the stream ended or failed: the compositor's session went, so the
// last frame is no longer the screen.
static int g_dead;

// The negotiated format arrives here; ask for shared-memory buffers so
// MAP_BUFFERS gives a CPU pointer rather than a GPU handle nothing here can read.
static void on_param_changed(void *data, uint32_t id, const struct spa_pod *param) {
	if (param == NULL || id != SPA_PARAM_Format) return;
	struct spa_video_info info; memset(&info, 0, sizeof(info));
	if (spa_format_parse(param, &info.media_type, &info.media_subtype) < 0) return;
	if (info.media_type != SPA_MEDIA_TYPE_video || info.media_subtype != SPA_MEDIA_SUBTYPE_raw) return;
	spa_format_video_raw_parse(param, &info.info.raw);
	g_w = info.info.raw.size.width;
	g_h = info.info.raw.size.height;
	uint8_t bm[1024];
	struct spa_pod_builder b = SPA_POD_BUILDER_INIT(bm, sizeof(bm));
	const struct spa_pod *params[1];
	params[0] = spa_pod_builder_add_object(&b,
		SPA_TYPE_OBJECT_ParamBuffers, SPA_PARAM_Buffers,
		SPA_PARAM_BUFFERS_buffers, SPA_POD_CHOICE_RANGE_Int(4, 2, 8),
		SPA_PARAM_BUFFERS_dataType, SPA_POD_CHOICE_FLAGS_Int((1<<SPA_DATA_MemFd)|(1<<SPA_DATA_MemPtr)));
	pw_stream_update_params(g_stream, params, 1);
}

// Each frame is copied out tight (width*4 to a row) so the capture, which assumes
// no row padding, reads it the same as a Windows or X11 grab.
static void on_process(void *data) {
	struct pw_buffer *pb = pw_stream_dequeue_buffer(g_stream);
	if (pb == NULL) return;
	struct spa_buffer *buf = pb->buffer;
	struct spa_data *d = &buf->datas[0];
	if (d->data != NULL && g_w > 0 && g_h > 0) {
		int need = g_w * g_h * 4;
		if (g_buflen < need) { free(g_buf); g_buf = malloc(need); g_buflen = need; }
		int stride = d->chunk->stride; if (stride <= 0) stride = g_w * 4;
		unsigned char *src = (unsigned char*)d->data + d->chunk->offset;
		for (int y = 0; y < g_h; y++) memcpy(g_buf + (size_t)y*g_w*4, src + (size_t)y*stride, g_w*4);
		g_have = 1;
	}
	pw_stream_queue_buffer(g_stream, pb);
}

static void on_state_changed(void *data, enum pw_stream_state old, enum pw_stream_state state, const char *error) {
	if (state == PW_STREAM_STATE_ERROR || (state == PW_STREAM_STATE_UNCONNECTED && old != PW_STREAM_STATE_UNCONNECTED)) g_dead = 1;
}

static const struct pw_stream_events stream_events = {
	PW_VERSION_STREAM_EVENTS, .state_changed = on_state_changed, .param_changed = on_param_changed, .process = on_process,
};

static int vs_pw_start(uint32_t node_id) {
	if (vs_pw_load() != 0) return -3;
	pw_init(NULL, NULL);
	g_loop = pw_thread_loop_new("vs-capture", NULL);
	g_ctx = pw_context_new(pw_thread_loop_get_loop(g_loop), NULL, 0);
	pw_thread_loop_lock(g_loop);
	if (pw_thread_loop_start(g_loop) < 0) { pw_thread_loop_unlock(g_loop); return -1; }
	g_core = pw_context_connect(g_ctx, NULL, 0);
	if (g_core == NULL) { pw_thread_loop_unlock(g_loop); return -2; }
	struct pw_properties *props = pw_properties_new(
		PW_KEY_MEDIA_TYPE, "Video", PW_KEY_MEDIA_CATEGORY, "Capture", PW_KEY_MEDIA_ROLE, "Screen", NULL);
	g_stream = pw_stream_new(g_core, "vs-capture", props);
	pw_stream_add_listener(g_stream, &g_listener, &stream_events, NULL);
	uint8_t bm[1024];
	struct spa_pod_builder b = SPA_POD_BUILDER_INIT(bm, sizeof(bm));
	const struct spa_pod *params[1];
	params[0] = spa_pod_builder_add_object(&b,
		SPA_TYPE_OBJECT_Format, SPA_PARAM_EnumFormat,
		SPA_FORMAT_mediaType, SPA_POD_Id(SPA_MEDIA_TYPE_video),
		SPA_FORMAT_mediaSubtype, SPA_POD_Id(SPA_MEDIA_SUBTYPE_raw),
		SPA_FORMAT_VIDEO_format, SPA_POD_CHOICE_ENUM_Id(4,
			SPA_VIDEO_FORMAT_BGRx, SPA_VIDEO_FORMAT_BGRx, SPA_VIDEO_FORMAT_BGRA, SPA_VIDEO_FORMAT_RGBx),
		SPA_FORMAT_VIDEO_size, SPA_POD_CHOICE_RANGE_Rectangle(
			&SPA_RECTANGLE(1920,1080), &SPA_RECTANGLE(1,1), &SPA_RECTANGLE(8192,8192)),
		SPA_FORMAT_VIDEO_framerate, SPA_POD_CHOICE_RANGE_Fraction(
			&SPA_FRACTION(30,1), &SPA_FRACTION(0,1), &SPA_FRACTION(120,1)));
	int r = pw_stream_connect(g_stream, PW_DIRECTION_INPUT, node_id,
		PW_STREAM_FLAG_AUTOCONNECT | PW_STREAM_FLAG_MAP_BUFFERS, params, 1);
	pw_thread_loop_unlock(g_loop);
	return r;
}

static int vs_pw_w() { return g_w; }
static int vs_pw_h() { return g_h; }
static int vs_pw_have() { return g_have; }
static int vs_pw_dead() { return g_dead; }

// vs_pw_grab copies the newest frame out under the loop lock, so a frame being
// written on the PipeWire thread is never read half-updated.
static int vs_pw_grab(unsigned char *dst, int max) {
	int n = 0;
	pw_thread_loop_lock(g_loop);
	if (g_have && g_buf) { n = g_buflen < max ? g_buflen : max; memcpy(dst, g_buf, n); }
	pw_thread_loop_unlock(g_loop);
	return n;
}

// Teardown order matters: stop the loop thread first, then destroy what it was
// driving. Destroying the stream while the thread still ran (and only stopping
// after) left the next session's stream attached to a torn-down loop, so it
// negotiated but never delivered a frame -- capture worked once, then not.
static void vs_pw_stop() {
	if (g_loop) pw_thread_loop_stop(g_loop);
	if (g_stream) { pw_stream_destroy(g_stream); g_stream = NULL; }
	if (g_core) { pw_core_disconnect(g_core); g_core = NULL; }
	if (g_ctx) { pw_context_destroy(g_ctx); g_ctx = NULL; }
	if (g_loop) { pw_thread_loop_destroy(g_loop); g_loop = NULL; }
	free(g_buf); g_buf = NULL; g_buflen = 0; g_w = g_h = g_have = g_dead = 0;
}
*/
import "C"

// pipewireGrabber is a grabber (see capture.go) whose pixels come from the
// compositor's PipeWire node rather than an X11 or GDI copy. The scaling, tile
// diffing and JPEG encoding above it are the same on every platform.
type pipewireGrabber struct {
	w, h int
	buf  []byte
}

func newPipewireGrabber() (grabber, error) {
	s, err := wayland.Acquire()
	if err != nil {
		return nil, err
	}
	if r := C.vs_pw_start(C.uint32_t(s.NodeID)); r != 0 {
		C.vs_pw_stop()
		wayland.Release()
		return nil, wire.Failed("screen_unreachable", "Screen capture", "PipeWire stream not started")
	}
	// Wait for the format and a first frame, so origin() has a real size.
	deadline := time.Now().Add(5 * time.Second)
	for C.vs_pw_have() == 0 {
		if time.Now().After(deadline) {
			C.vs_pw_stop()
			wayland.Release()
			return nil, wire.Failed("no_frame", "Screen capture", "no PipeWire frame in 5 seconds")
		}
		time.Sleep(30 * time.Millisecond)
	}
	g := &pipewireGrabber{w: int(C.vs_pw_w()), h: int(C.vs_pw_h())}
	g.buf = make([]byte, g.w*g.h*4)
	s.SetSize(g.w, g.h)
	return g, nil
}

func (g *pipewireGrabber) Origin() (int, int, int, int) { return 0, 0, g.w, g.h }

func (g *pipewireGrabber) Grab() ([]byte, error) {
	// A resized desktop renegotiates the format; a changed size reads as access
	// lost so the capture rebuilds at the new size.
	// A stream that ended reads the same, so a session gone is not shown
	// as its last frame.
	if C.vs_pw_dead() != 0 || int(C.vs_pw_w()) != g.w || int(C.vs_pw_h()) != g.h {
		return nil, bridge.ErrAccessLost
	}
	n := int(C.vs_pw_grab((*C.uchar)(unsafe.Pointer(&g.buf[0])), C.int(len(g.buf))))
	if n < g.w*g.h*4 {
		return nil, bridge.ErrAccessLost
	}
	return g.buf, nil
}

func (g *pipewireGrabber) Release() {
	C.vs_pw_stop()
	wayland.Release()
}
