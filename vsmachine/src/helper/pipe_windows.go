package helper

import (
	"crypto/rand"
	"encoding/hex"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"net"
	"os"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"golang.org/x/sys/windows"
)

// ---- the transport ---- A copy links back over a named pipe whose security
// descriptor lets SYSTEM, which every copy runs as, open it and nobody else.
// What links is checked again by its process, which the kernel names: it must
// be this program, and the session it is in is read from it, not from what it
// says.

// pipeSecurity is SYSTEM, and nobody else, with nothing inherited.
const pipeSecurity = "D:P(A;;GA;;;SY)"

// pipeListener is the service's pipe, with an instance always waiting for the
// next copy.
type pipeListener struct {
	name    string
	mu      sync.Mutex
	closed  bool
	pending windows.Handle
}

// listenPipe makes the service's pipe, under a name nobody else has made:
// FILE_FLAG_FIRST_PIPE_INSTANCE refuses one that already exists.
func listenPipe() (*pipeListener, error) {
	raw := make([]byte, 8)
	rand.Read(raw)
	l := &pipeListener{name: `\\.\pipe\vsmachine-` + store.Instance + "-" + hex.EncodeToString(raw)}
	h, err := l.instance(windows.FILE_FLAG_FIRST_PIPE_INSTANCE)
	if err != nil {
		return nil, err
	}
	l.pending = h
	return l, nil
}

func (l *pipeListener) instance(flags uint32) (windows.Handle, error) {
	sd, err := windows.SecurityDescriptorFromString(pipeSecurity)
	if err != nil {
		return 0, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	name, err := windows.UTF16PtrFromString(l.name)
	if err != nil {
		return 0, err
	}
	return windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED|flags,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		windows.PIPE_UNLIMITED_INSTANCES, 64<<10, 64<<10, 0, &sa)
}

// accept waits for the next copy and answers its link and the session its
// process is in. Anything that is not this program is closed.
func (l *pipeListener) accept() (net.Conn, uint32, error) {
	for {
		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			return nil, 0, net.ErrClosed
		}
		h := l.pending
		l.mu.Unlock()
		err := connectPipe(h)
		l.mu.Lock()
		if l.closed {
			// Close closed h.
			l.mu.Unlock()
			return nil, 0, net.ErrClosed
		}
		// The next instance waits before this one is handed out, so a copy
		// dialing meanwhile finds one.
		next, nextErr := l.instance(0)
		l.pending = next
		l.mu.Unlock()
		if nextErr != nil {
			windows.CloseHandle(h)
			return nil, 0, nextErr
		}
		if err != nil {
			windows.CloseHandle(h)
			continue
		}
		session, ok := ourCopy(h)
		if !ok {
			windows.CloseHandle(h)
			continue
		}
		return pipeConn{os.NewFile(uintptr(h), l.name)}, session, nil
	}
}

// connectPipe waits for a client on one instance.
func connectPipe(h windows.Handle) error {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(event)
	overlapped := windows.Overlapped{HEvent: event}
	switch err := windows.ConnectNamedPipe(h, &overlapped); err {
	case nil, windows.ERROR_PIPE_CONNECTED:
		return nil
	case windows.ERROR_IO_PENDING:
		windows.WaitForSingleObject(event, windows.INFINITE)
		var n uint32
		return windows.GetOverlappedResult(h, &overlapped, &n, false)
	default:
		return err
	}
}

func (l *pipeListener) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	if l.pending != 0 {
		windows.CancelIoEx(l.pending, nil)
		windows.CloseHandle(l.pending)
		l.pending = 0
	}
}

// ourCopy is the session of the process at the far end of a pipe, when it is
// this program.
func ourCopy(h windows.Handle) (session uint32, ok bool) {
	var pid uint32
	if windows.GetNamedPipeClientProcessId(h, &pid) != nil {
		return 0, false
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(process)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(process, 0, &buf[0], &n) != nil {
		return 0, false
	}
	self, err := host.SelfPath()
	if err != nil || !strings.EqualFold(windows.UTF16ToString(buf[:n]), self) {
		return 0, false
	}
	if windows.ProcessIdToSessionId(pid, &session) != nil {
		return 0, false
	}
	return session, true
}

// pipeConn is a pipe as a net.Conn: os.File reads, writes and keeps
// deadlines on a handle opened for overlapped I/O.
type pipeConn struct{ *os.File }

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

func (c pipeConn) LocalAddr() net.Addr  { return pipeAddr(c.Name()) }
func (c pipeConn) RemoteAddr() net.Addr { return pipeAddr(c.Name()) }

// dialLink opens the service's pipe, waiting a moment if every instance is
// taken. The service is SYSTEM too, so it is let identify this copy and do no
// more as it.
func dialLink(link string) (net.Conn, error) {
	name, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return nil, err
	}
	for tries := 0; ; tries++ {
		h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err == windows.ERROR_PIPE_BUSY && tries < 20 {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if err != nil {
			return nil, err
		}
		return pipeConn{os.NewFile(uintptr(h), link)}, nil
	}
}
