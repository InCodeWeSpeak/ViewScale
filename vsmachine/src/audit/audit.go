package audit

import (
	"sync/atomic"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ---- the Device's log ----
//
// audit.log beside the credentials, which the tray's Local audit log opens: chat,
// commands and their answers, files, the screen and the sound being taken up,
// who joined and left, and the Device's own starts, updates and
// errors. A line is the local time, who, and what happened, separated by tabs;
// who is an account's address, "<address> (agent)" for its agent, the
// computer's name for what was typed at it, or System:
//
//	2026-10-05 09:15:03	kevinduarte2007@gmail.com	Command: ipconfig /all

// The log rolls over by day: the first line of a day moves the day before to
// audit.log.<its date> and starts audit.log afresh, and of those AuditDays are
// kept. A roll removes the oldest day at most, so no amount of writing in one
// day erases more than one day's history. A day is held to auditDayCap, past
// which its lines are dropped, after one saying so, rather than filling the
// disk.
const (
	AuditDays   = 30
	auditDayCap = 64 << 20
	AuditDate   = "2006-01-02"
)

type Log struct {
	mu    sync.Mutex
	Path  string
	notes func(string)
	// full is the day this process found the log full on and said so.
	full string
}

// device is the log every copy of this Device writes to: the daemon, and
// the session helper and the tray, which have no daemon of their own to reach.
// Each process sets it once as it starts (Use); it is read from everywhere.
var device atomic.Pointer[Log]

// Use makes l the log every line goes to; nil writes none.
func Use(l *Log) { device.Store(l) }

// Device is the log in use, or nil.
func Device() *Log { return device.Load() }

func Open(dir string, notes func(string)) *Log {
	log := &Log{notes: notes}
	if dir != "" {
		log.Path = filepath.Join(dir, "audit.log")
	}
	return log
}

// Line writes one line.
func Line(who, what string) {
	if l := device.Load(); l != nil {
		l.Add(who, what)
	}
}

// System is a line about the Device itself: a start, an update, an error.
func System(what string) { Line("System", what) }

func (l *Log) Add(who, what string) {
	now := time.Now()
	// Who is one field of a tab-separated line, and what is the rest of it: a
	// tab or a line break in either would make a line, or a field, that nobody
	// wrote.
	line := now.Format("2006-01-02 15:04:05") + "\t" + strings.Join(strings.Fields(strings.Map(spaced, who)), " ") +
		"\t" + strings.Map(spaced, what)
	l.mu.Lock()
	// Written under the lock, so two lines cannot both decide to roll it over.
	if l.Path != "" {
		l.write(now, line)
	}
	l.mu.Unlock()
	if l.notes != nil {
		l.notes(line)
	}
}

// spaced turns a control character into a space.
func spaced(r rune) rune {
	if unicode.IsControl(r) {
		return ' '
	}
	return r
}

// write appends one line, rolling the log over first when it was last written
// on another day. Under l.mu.
func (l *Log) write(now time.Time, line string) {
	os.MkdirAll(filepath.Dir(l.Path), 0o700)
	today := now.Format(AuditDate)
	if info, err := os.Stat(l.Path); err == nil {
		switch day := info.ModTime().Format(AuditDate); {
		case day != today:
			l.roll(day)
		case info.Size() < auditDayCap:
		case l.full == today:
			return
		default:
			l.full = today
			line = now.Format("2006-01-02 15:04:05") + "\tSystem\tLog full until tomorrow."
		}
	}
	if file, err := os.OpenFile(l.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		file.WriteString(line + "\n")
		file.Close()
	}
}

// roll moves the log of an earlier day aside under that day's date, and
// removes the oldest day kept once more than AuditDays are. A day already set
// aside -- another copy of this Device rolled it first, or the clock went
// back -- is never written over: the log is left as it is and written on.
func (l *Log) roll(day string) {
	aside := l.Path + "." + day
	if _, err := os.Stat(aside); err == nil || os.Rename(l.Path, aside) != nil {
		return
	}
	days, _ := filepath.Glob(l.Path + ".????-??-??")
	if len(days) > AuditDays {
		// Dates sort as they read.
		os.Remove(slices.Min(days))
	}
}

// OneLine is text as a line of the log holds it: on one line, and cut where it
// runs long, so nobody fills the disk by sending a lot of it.
func OneLine(text string, keep int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > keep {
		return string(r[:keep]) + "…"
	}
	return text
}

// SizeOf is a file's size the way a person reads it.
func SizeOf(n int64) string {
	switch {
	case n >= 1<<30:
		return strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64) + " GB"
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
	case n >= 1<<10:
		return strconv.Itoa(int(n>>10)) + " KB"
	}
	return strconv.Itoa(int(n)) + " B"
}

// HostName is the computer's own name, which what is typed at it is under.
func HostName() string {
	if name, err := os.Hostname(); err == nil && name != "" {
		return name
	}
	return "This computer"
}
