//go:build linux

package screen

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"encoding/binary"
	"errors"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
	"golang.org/x/sys/unix"
)

// A wlroots desktop -- Hyprland (Omarchy's), Sway, river, Wayfire -- has no
// Mutter to ask for a PipeWire stream, but copies its screen into a buffer for
// any client that asks over wlr-screencopy, the protocol grim and every
// screenshot tool on those desktops use. Like Mutter's path it puts up no
// consent dialog, so a share there is unattended too. The frame is copied into
// shared memory this side makes, over the Wayland client in
// waylandwire_linux.go.

// Shared-memory pixel formats. The two oldest have their own numbers; every
// other is named by its DRM fourcc. All are read as 32-bit little-endian words.
const (
	ShmARGB8888    = 0
	ShmXRGB8888    = 1
	ShmXBGR8888    = 0x34324258
	ShmABGR8888    = 0x34324241
	ShmXRGB2101010 = 0x30335258
	ShmARGB2101010 = 0x30335241
	ShmXBGR2101010 = 0x30334258
	ShmABGR2101010 = 0x30334241
)

// ErrNoScreencopy is a compositor that offers no wlr-screencopy -- GNOME's does
// not -- so the capture goes through Mutter and PipeWire instead.
var ErrNoScreencopy = errors.New("no wlr-screencopy")

type WlrGrabber struct {
	W              *wayland.Conn
	registry       uint32
	shm, manager   uint32
	managerVersion uint32
	// The output captured, and its registry name, which is how its unplugging is
	// announced.
	output, outputName uint32

	// The shared memory the compositor copies each frame into, kept from frame to
	// frame while the shape it asks for holds.
	pool, buffer                  uint32
	mem                           []byte
	Format, width, height, Stride uint32
	inverted                      bool

	// pixels is the frame as tight BGRA, for a format or a row padding the capture
	// cannot read where the compositor put it.
	pixels []byte
}

func NewWlrGrabber() (grabber, error) {
	w, err := wayland.Dial()
	if err != nil {
		return nil, wire.Failed("screen_unreachable", "Screen capture", err.Error())
	}
	g := &WlrGrabber{W: w}
	if err := g.open(); err != nil {
		g.Release()
		return nil, err
	}
	return g, nil
}

// open binds what a capture needs, picks the output, and takes a first frame so
// origin() has a real size.
func (g *WlrGrabber) open() error {
	g.registry = g.W.NewID()
	if err := g.W.Request(wayland.DisplayID, 1, g.registry); err != nil { // get_registry
		return wire.Failed("screen_unreachable", "Screen capture", err.Error())
	}
	var shm, manager wayland.Global
	var outputs []wayland.Global
	err := g.W.Roundtrip(func(ev wayland.Event) {
		if ev.Obj != g.registry || ev.Op != 0 { // global
			return
		}
		gl := wayland.Global{Name: ev.Args.Uint(), Iface: ev.Args.String(), Version: ev.Args.Uint()}
		switch gl.Iface {
		case "wl_shm":
			shm = gl
		case "wl_output":
			outputs = append(outputs, gl)
		case "zwlr_screencopy_manager_v1":
			manager = gl
		}
	})
	if err != nil {
		return wire.Failed("screen_unreachable", "Screen capture", err.Error())
	}
	if manager.Iface == "" {
		return ErrNoScreencopy
	}
	if shm.Iface == "" || len(outputs) == 0 {
		return wire.FeatureUnavailable("no_screen", "Screen capture", "compositor offers no wl_output or wl_shm")
	}

	// From version 3 a frame can offer GPU buffers as well as shared memory, and
	// says when it has finished offering.
	g.managerVersion = min(manager.Version, 3)
	if g.shm, err = g.W.Bind(g.registry, shm, 1); err != nil {
		return wire.Failed("screen_unreachable", "Screen capture", err.Error())
	}
	if g.manager, err = g.W.Bind(g.registry, manager, g.managerVersion); err != nil {
		return wire.Failed("screen_unreachable", "Screen capture", err.Error())
	}
	if g.output, g.outputName, err = g.W.MainOutput(g.registry, outputs); err != nil {
		return wire.Failed("screen_unreachable", "Screen capture", err.Error())
	}
	return g.capture()
}

// capture asks for one frame of the output, with the pointer drawn in, and waits
// for it to land in the shared buffer.
func (g *WlrGrabber) capture() error {
	frame := g.W.NewID()
	if err := g.W.Request(g.manager, 0, frame, int32(1), g.output); err != nil { // capture_output
		return bridge.ErrAccessLost
	}
	defer g.W.Request(frame, 1) // destroy
	g.inverted = false
	offered := false
	var format, width, height, stride uint32
	deadline := time.Now().Add(wayland.Timeout)
	for {
		ev, err := g.W.Event(deadline)
		if err != nil {
			return bridge.ErrAccessLost
		}
		if ev.Obj == g.registry && ev.Op == 1 && ev.Args.Uint() == g.outputName { // global_remove
			return bridge.ErrAccessLost
		}
		if ev.Obj != frame {
			continue
		}
		switch ev.Op {
		case 0: // buffer: the shared memory this frame wants
			format, width, height, stride = ev.Args.Uint(), ev.Args.Uint(), ev.Args.Uint(), ev.Args.Uint()
			offered = true
			// Before version 3 nothing more is offered; from 3, buffer_done says so.
			if g.managerVersion < 3 {
				if err := g.copy(frame, format, width, height, stride); err != nil {
					return err
				}
			}
		case 6: // buffer_done
			// A compositor offering only GPU buffers has nothing this side can read.
			if !offered {
				return wire.FeatureUnavailable("screen_format_unsupported", "Screen capture", "compositor offers GPU buffers only")
			}
			if err := g.copy(frame, format, width, height, stride); err != nil {
				return err
			}
		case 1: // flags
			g.inverted = ev.Args.Uint()&1 != 0 // y_invert
		case 2: // ready
			return nil
		case 3: // failed
			return wire.Failed("no_frame", "Screen capture", "zwlr_screencopy_frame_v1 failed")
		}
	}
}

// copy points the frame at a buffer of the shape it asked for, making the buffer
// the first time. A changed shape is a resized or rotated screen, which the
// capture is rebuilt for.
func (g *WlrGrabber) copy(frame, format, width, height, stride uint32) error {
	if g.buffer == 0 {
		if !Readable(format) || width == 0 || height == 0 || stride < width*4 {
			return wire.FeatureUnavailable("screen_format_unsupported", "Screen capture", "unsupported pixel format")
		}
		if err := g.allocate(format, width, height, stride); err != nil {
			return err
		}
	} else if format != g.Format || width != g.width || height != g.height || stride != g.Stride {
		return bridge.ErrAccessLost
	}
	return g.W.Request(frame, 0, g.buffer) // copy
}

// allocate makes the shared memory and hands it to the compositor as a pool
// holding one buffer. The compositor maps its own copy of the descriptor, so
// this side's is closed once sent.
func (g *WlrGrabber) allocate(format, width, height, stride uint32) error {
	size := int(stride) * int(height)
	fd, err := unix.MemfdCreate("viewscale-screen", unix.MFD_CLOEXEC)
	if err != nil {
		return wire.Failed("screen_unreachable", "Screen capture", "memfd_create: "+err.Error())
	}
	defer unix.Close(fd)
	if err := unix.Ftruncate(fd, int64(size)); err != nil {
		return wire.Failed("screen_unreachable", "Screen capture", "ftruncate: "+err.Error())
	}
	mem, err := unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		return wire.Failed("screen_unreachable", "Screen capture", "mmap: "+err.Error())
	}
	g.mem = mem
	g.pool = g.W.NewID()
	if err := g.W.Request(g.shm, 0, g.pool, wayland.FD(fd), int32(size)); err != nil { // create_pool
		return bridge.ErrAccessLost
	}
	g.buffer = g.W.NewID()
	if err := g.W.Request(g.pool, 0, g.buffer, int32(0), int32(width), int32(height), int32(stride), format); err != nil { // create_buffer
		return bridge.ErrAccessLost
	}
	g.Format, g.width, g.height, g.Stride = format, width, height, stride
	return nil
}

func (g *WlrGrabber) Origin() (int, int, int, int) { return 0, 0, int(g.width), int(g.height) }

func (g *WlrGrabber) Grab() ([]byte, error) {
	if err := g.capture(); err != nil {
		return nil, err
	}
	w, h := int(g.width), int(g.height)
	// Already tight BGRA, top-down: read where it lies. The compositor writes
	// there only between a copy and its ready, inside capture.
	if (g.Format == ShmARGB8888 || g.Format == ShmXRGB8888) && int(g.Stride) == w*4 && !g.inverted {
		return g.mem[:w*h*4], nil
	}
	if g.pixels == nil {
		g.pixels = make([]byte, w*h*4)
	}
	ToBGRA(g.pixels, g.mem, g.Format, w, h, int(g.Stride), g.inverted)
	return g.pixels, nil
}

// Release closes the connection, which ends every object on it at the
// compositor, then unmaps this side's view of the buffer.
func (g *WlrGrabber) Release() {
	if g.W != nil {
		g.W.Close()
		g.W = nil
	}
	if g.mem != nil {
		unix.Munmap(g.mem)
		g.mem = nil
	}
}

func Readable(format uint32) bool {
	switch format {
	case ShmARGB8888, ShmXRGB8888, ShmXBGR8888, ShmABGR8888,
		ShmXRGB2101010, ShmARGB2101010, ShmXBGR2101010, ShmABGR2101010:
		return true
	}
	return false
}

// ToBGRA copies a frame in one of the readable formats into dst as tight BGRA,
// top-down, turning it over if the compositor drew it bottom-up. Ten-bit
// channels keep their top eight bits.
func ToBGRA(dst, src []byte, format uint32, w, h, stride int, inverted bool) {
	for y := 0; y < h; y++ {
		sy := y
		if inverted {
			sy = h - 1 - y
		}
		in := src[sy*stride : sy*stride+w*4]
		out := dst[y*w*4 : (y+1)*w*4]
		switch format {
		case ShmARGB8888, ShmXRGB8888:
			copy(out, in)
		case ShmXBGR8888, ShmABGR8888:
			for i := 0; i < len(in); i += 4 {
				out[i], out[i+1], out[i+2], out[i+3] = in[i+2], in[i+1], in[i], 0xff
			}
		case ShmXRGB2101010, ShmARGB2101010:
			for i := 0; i < len(in); i += 4 {
				v := binary.LittleEndian.Uint32(in[i:])
				out[i], out[i+1], out[i+2], out[i+3] = byte(v>>2), byte(v>>12), byte(v>>22), 0xff
			}
		case ShmXBGR2101010, ShmABGR2101010:
			for i := 0; i < len(in); i += 4 {
				v := binary.LittleEndian.Uint32(in[i:])
				out[i], out[i+1], out[i+2], out[i+3] = byte(v>>22), byte(v>>12), byte(v>>2), 0xff
			}
		}
	}
}
