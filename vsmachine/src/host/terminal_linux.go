package host

import (
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

var terminal struct {
	once sync.Once
	file *os.File
}

// Terminal is where a question to the person at this process's terminal is
// read from, or nil where standard input is no terminal. Usually that is
// standard input itself. The join script piped into sudo -- curl ... | sudo
// sh -- is the exception: sudo runs the command on a terminal of its own, in
// the background there because sudo's own input was the pipe, and the two
// sudos then part ways.
//
//   - sudo-rs (Ubuntu's sudo since 25.10) still hands what is typed on to its
//     terminal, but a command reading from the background is stopped, and
//     sudo-rs kills it: the session ended "Killed" at its first question. So
//     this process takes that terminal's foreground, as a shell hands every
//     job it starts the terminal.
//   - sudo itself hands nothing typed on while its input is a pipe, so a read
//     from its terminal gets nothing. The person's own terminal -- the one
//     sudo was started on -- is read instead; sudo is not reading it.
//
// It is decided once, and the same answer kept for every question after.
func Terminal() *os.File {
	terminal.once.Do(func() { terminal.file = findTerminal() })
	return terminal.file
}

func findTerminal() *os.File {
	fd := int(os.Stdin.Fd())
	group, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	if err != nil {
		return nil
	}
	if group == unix.Getpgrp() {
		return os.Stdin
	}
	if leader, ok := sudoLeader(); ok && !sudoRS(leader) {
		if f := startedOn(leader); f != nil {
			return f
		}
	}
	// SIGTTOU is held off for the call, as a shell holds it off: a group in
	// the background is otherwise stopped for asking.
	signal.Ignore(syscall.SIGTTOU)
	defer signal.Reset(syscall.SIGTTOU)
	unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, unix.Getpgrp())
	return os.Stdin
}

// sudoLeader is the leader of this process's session when it is sudo: the
// copy of sudo that holds the terminal it made for the command.
func sudoLeader() (int, bool) {
	sid, err := unix.Getsid(0)
	if err != nil {
		return 0, false
	}
	comm, err := os.ReadFile("/proc/" + strconv.Itoa(sid) + "/comm")
	return sid, err == nil && strings.TrimSpace(string(comm)) == "sudo"
}

// sudoRS is whether pid runs sudo-rs, which names itself so in its version.
func sudoRS(pid int) bool {
	exe, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return false
	}
	out, _ := exec.Command(exe, "--version").Output()
	return strings.HasPrefix(string(out), "sudo-rs")
}

// startedOn is the terminal the sudo that started leader runs on, opened
// without making it this process's own.
func startedOn(leader int) *os.File {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(leader) + "/stat")
	if err != nil {
		return nil
	}
	// pid (comm) state ppid ...: comm may hold spaces, so read after its ")".
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	if len(fields) < 2 {
		return nil
	}
	for _, n := range []string{"0", "2", "1"} {
		path, err := os.Readlink("/proc/" + fields[1] + "/fd/" + n)
		if err != nil || !(strings.HasPrefix(path, "/dev/pts/") || strings.HasPrefix(path, "/dev/tty")) {
			continue
		}
		if f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY, 0); err == nil {
			return f
		}
	}
	return nil
}
