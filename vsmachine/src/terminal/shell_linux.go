package terminal

import (
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

func diskRoot() string { return "/" }

// bash where there is one, as a person at a Linux prompt would expect; sh
// otherwise.
func shellPath() string {
	if _, err := os.Stat("/bin/bash"); err == nil {
		return "/bin/bash"
	}
	return "/bin/sh"
}

type ptyShell struct {
	master *os.File
	cmd    *exec.Cmd
	once   sync.Once
	size   size
}

// shellFailed is the shell not started, and why.
func shellFailed(err error) error {
	return wire.Failed("terminal_not_started", "Shell start", err.Error())
}

// openShell starts the shell on a terminal of its own: the master side kept
// here, the other side the shell's controlling terminal, in a session of its
// own so a hang-up reaches everything it started.
func openShell(dir string, cols, rows int, out func([]byte), gone func(error)) (Session, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, shellFailed(err)
	}
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		master.Close()
		return nil, shellFailed(err)
	}
	n, err := unix.IoctlGetUint32(fd, unix.TIOCGPTN)
	if err != nil {
		master.Close()
		return nil, shellFailed(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, shellFailed(err)
	}
	unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
	cmd := exec.Command(shellPath(), "-l")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		slave.Close()
		master.Close()
		return nil, shellFailed(err)
	}
	slave.Close()
	s := &ptyShell{master: master, cmd: cmd}
	s.size.set(cols, rows)
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				out(append([]byte(nil), buf[:n]...))
			}
			if err != nil {
				break
			}
		}
		cmd.Wait()
		ended := false
		s.once.Do(func() { ended = true; master.Close() })
		if ended {
			gone(errEnded)
		}
	}()
	return s, nil
}

func (s *ptyShell) Write(b []byte) error {
	_, err := s.master.Write(b)
	return err
}

func (s *ptyShell) Resize(cols, rows int) {
	if cols > 0 && rows > 0 {
		unix.IoctlSetWinsize(int(s.master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
		s.size.set(cols, rows)
	}
}

func (s *ptyShell) Size() (cols, rows int) { return s.size.get() }

// Close hangs up: the shell and what it started are sent SIGHUP, as when a
// terminal window is closed.
func (s *ptyShell) Close() {
	s.once.Do(func() {
		if s.cmd.Process != nil {
			syscall.Kill(-s.cmd.Process.Pid, syscall.SIGHUP)
		}
		s.master.Close()
	})
}
