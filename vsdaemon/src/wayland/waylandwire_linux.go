//go:build linux

package wayland

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// A Wayland client of our own, just large enough to ask a compositor for a copy
// of its screen. libwayland-client would be a second C library to link for what
// is a small wire protocol: every message is the object it is addressed to, an
// opcode and the message's length, then its arguments as 32-bit words, with any
// file descriptor passed beside it on the socket. Wayland is spoken in host byte
// order, which is little-endian on every Linux this daemon is built for.

// DisplayID is wl_display, the one object that exists before anything is
// asked for.
const DisplayID = 1

// Timeout bounds every wait on the compositor, so a desktop that stops
// answering reads as a lost screen rather than hanging the capture.
const Timeout = 3 * time.Second

// FD is a request argument that travels as a file descriptor beside the
// message rather than in it.
type FD int

// Event is one message from the compositor: the object it is for, its opcode
// and its arguments, read in order with wlArgs' methods.
type Event struct {
	Obj  uint32
	Op   uint16
	Args wlArgs
}

// Global is something the compositor offers, as its registry names it.
type Global struct {
	Name    uint32
	Iface   string
	Version uint32
}

type Conn struct {
	C *net.UnixConn
	// Object ids are the client's to hand out. The compositor keeps a table
	// indexed by id, so an id it has deleted is used again rather than counting
	// up for ever: every captured frame is an object, and fresh ids would grow
	// that table by millions a day. The injector reads its events on a
	// goroutine of their own while it makes objects, so ids are taken and given
	// back under ids.
	ids  sync.Mutex
	Next uint32
	free []uint32
	in   []byte
	Buf  []byte
}

// Dial connects to the session's compositor, found the way any Wayland
// client finds it: WAYLAND_DISPLAY, relative to XDG_RUNTIME_DIR unless it is a
// path.
func Dial() (*Conn, error) {
	name := os.Getenv("WAYLAND_DISPLAY")
	if name == "" {
		name = "wayland-0"
	}
	if !filepath.IsAbs(name) {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			dir = "/run/user/" + strconv.Itoa(os.Getuid())
		}
		name = filepath.Join(dir, name)
	}
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: name, Net: "unix"})
	if err != nil {
		return nil, err
	}
	return &Conn{C: c, Next: DisplayID, Buf: make([]byte, 4096)}, nil
}

func (w *Conn) Close() { w.C.Close() }

// NewID is the id for an object about to be made.
func (w *Conn) NewID() uint32 {
	w.ids.Lock()
	defer w.ids.Unlock()
	if n := len(w.free); n > 0 {
		id := w.free[n-1]
		w.free = w.free[:n-1]
		return id
	}
	w.Next++
	return w.Next
}

// Request sends one message. Each argument is a uint32 (uint, object or new_id),
// an int32 (int), a string, or a FD.
func (w *Conn) Request(obj uint32, op uint16, args ...any) error {
	msg := make([]byte, 8, 64)
	var fds []int
	for _, a := range args {
		switch v := a.(type) {
		case uint32:
			msg = binary.LittleEndian.AppendUint32(msg, v)
		case int32:
			msg = binary.LittleEndian.AppendUint32(msg, uint32(v))
		case string:
			// Length counts the terminating NUL; the bytes are padded to a word.
			msg = binary.LittleEndian.AppendUint32(msg, uint32(len(v)+1))
			msg = append(msg, v...)
			msg = append(msg, 0)
			for len(msg)%4 != 0 {
				msg = append(msg, 0)
			}
		case FD:
			fds = append(fds, int(v))
		default:
			panic(fmt.Sprintf("wayland request argument of type %T", a))
		}
	}
	binary.LittleEndian.PutUint32(msg[0:], obj)
	binary.LittleEndian.PutUint32(msg[4:], uint32(len(msg))<<16|uint32(op))
	var oob []byte
	if len(fds) > 0 {
		oob = unix.UnixRights(fds...)
	}
	_, _, err := w.C.WriteMsgUnix(msg, oob, nil)
	return err
}

// Event is the next message for an object of ours. The display's own events are
// dealt with here: an id the compositor has deleted is free to use again, and a
// protocol error ends the connection. Nothing this client binds sends a file
// descriptor, so the socket is read without room for one and the kernel closes
// any that arrive.
func (w *Conn) Event(deadline time.Time) (Event, error) {
	for {
		if len(w.in) >= 8 {
			size := int(binary.LittleEndian.Uint32(w.in[4:]) >> 16)
			if size < 8 {
				return Event{}, fmt.Errorf("wayland message of %d bytes", size)
			}
			if len(w.in) >= size {
				ev := Event{
					Obj:  binary.LittleEndian.Uint32(w.in),
					Op:   uint16(binary.LittleEndian.Uint32(w.in[4:])),
					Args: wlArgs(w.in[8:size]),
				}
				w.in = w.in[size:]
				if ev.Obj != DisplayID {
					return ev, nil
				}
				switch ev.Op {
				case 0: // error: object, code, message
					ev.Args.Uint()
					code := ev.Args.Uint()
					return Event{}, fmt.Errorf("wayland error %d: %s", code, ev.Args.String())
				case 1: // delete_id
					w.ids.Lock()
					w.free = append(w.free, ev.Args.Uint())
					w.ids.Unlock()
				}
				continue
			}
		}
		w.C.SetReadDeadline(deadline)
		n, err := w.C.Read(w.Buf)
		if err != nil {
			return Event{}, err
		}
		if n == 0 {
			return Event{}, io.EOF
		}
		w.in = append(w.in, w.Buf[:n]...)
	}
}

// Roundtrip waits until the compositor has handled everything sent so far,
// handing it each event that arrives meanwhile.
func (w *Conn) Roundtrip(on func(Event)) error {
	done := w.NewID()
	if err := w.Request(DisplayID, 0, done); err != nil { // sync
		return err
	}
	deadline := time.Now().Add(Timeout)
	for {
		ev, err := w.Event(deadline)
		if err != nil {
			return err
		}
		if ev.Obj == done {
			return nil
		}
		on(ev)
	}
}

// Bind makes an object of a global the registry offered, at the version asked
// for or the compositor's own if that is older.
func (w *Conn) Bind(registry uint32, g Global, version uint32) (uint32, error) {
	id := w.NewID()
	return id, w.Request(registry, 0, g.Name, g.Iface, min(version, g.Version), id)
}

// wlArgs reads an event's arguments in order. A short message reads as zeros
// rather than out of bounds.
type wlArgs []byte

func (a *wlArgs) Uint() uint32 {
	if len(*a) < 4 {
		*a = nil
		return 0
	}
	v := binary.LittleEndian.Uint32(*a)
	*a = (*a)[4:]
	return v
}

func (a *wlArgs) Int() int32 { return int32(a.Uint()) }

func (a *wlArgs) String() string {
	n := int(a.Uint())
	if n == 0 || n > len(*a) {
		*a = nil
		return ""
	}
	s := string((*a)[:n-1])
	*a = (*a)[min((n+3)&^3, len(*a)):]
	return s
}

// MainOutput binds every output the registry offered and picks the one at the
// desktop's origin, which is the main one where a compositor has any notion of
// it, or else the first offered. The capture and the pointer both take it, so a
// click lands on the screen being watched. It is the output's object and its
// registry name, which is how its unplugging is announced.
func (w *Conn) MainOutput(registry uint32, outputs []Global) (uint32, uint32, error) {
	ids := make([]uint32, len(outputs))
	for i, o := range outputs {
		var err error
		if ids[i], err = w.Bind(registry, o, 1); err != nil {
			return 0, 0, err
		}
	}
	id, name := ids[0], outputs[0].Name
	err := w.Roundtrip(func(ev Event) {
		if ev.Op != 0 { // geometry: x, y, ...
			return
		}
		for i, o := range ids {
			if o != ev.Obj {
				continue
			}
			if x, y := ev.Args.Int(), ev.Args.Int(); x == 0 && y == 0 {
				id, name = o, outputs[i].Name
			}
		}
	})
	return id, name, err
}
