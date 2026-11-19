//go:build linux

package helper

import (
	"net"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// ---- the transport ---- A copy links back over a Unix socket made for it, in
// a folder of its own that only root and the account the copy runs as can
// open, so the kernel keeps every other account out. What links is checked
// again by its credentials, which the kernel gives and nobody can say for
// themselves.

// socketListener is a copy's socket, and the folder that goes with it.
type socketListener struct {
	net.Listener
	dir string
}

func (l socketListener) Close() error {
	err := l.Listener.Close()
	os.RemoveAll(l.dir)
	return err
}

// listenFor makes the socket for a copy that runs as uid. Its address is the
// socket's path.
func listenFor(uid int) (net.Listener, error) {
	dir, err := os.MkdirTemp("/run", "vsmachine-")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "link")
	listener, err := net.Listen("unix", path)
	if err == nil {
		err = os.Chown(path, uid, 0)
	}
	if err == nil {
		err = os.Chown(dir, uid, 0)
	}
	if err != nil {
		if listener != nil {
			listener.Close()
		}
		os.RemoveAll(dir)
		return nil, err
	}
	return socketListener{listener, dir}, nil
}

// fromUID is whether the far end of conn runs as uid.
func fromUID(conn net.Conn, uid int) bool {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return false
	}
	var cred *unix.Ucred
	var credErr error
	if raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}) != nil || credErr != nil {
		return false
	}
	return int(cred.Uid) == uid
}

func dialLink(link string) (net.Conn, error) { return net.Dial("unix", link) }
