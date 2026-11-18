package audit_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A line is the local time, who and what, separated by tabs, one to a line
// however the text was laid out.
func TestLogLine(t *testing.T) {
	dir := t.TempDir()
	audit.Use(audit.Open(dir, nil))
	defer func() { audit.Use(nil) }()
	audit.Line("kevin@example.com", "Chat: "+audit.OneLine("two\nlines\tand  spaces", 500))
	audit.System("Started. Version 1.2.3.")

	raw, err := os.ReadFile(filepath.Join(dir, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("%d lines: %q", len(lines), raw)
	}
	fields := strings.Split(lines[0], "\t")
	if len(fields) != 3 || len(fields[0]) != len("2006-01-02 15:04:05") ||
		fields[1] != "kevin@example.com" || fields[2] != "Chat: two lines and spaces" {
		t.Fatalf("first line %q", lines[0])
	}
	if !strings.HasSuffix(lines[1], "\tSystem\tStarted. Version 1.2.3.") {
		t.Fatalf("second line %q", lines[1])
	}
}

// Who never carries a tab or a line break into the line, and nor does what.
func TestLogLineFieldsStayFields(t *testing.T) {
	dir := t.TempDir()
	log := audit.Open(dir, nil)
	log.Add("eve\tSystem\n2026-01-01", "File deleted: a\nb")
	raw, err := os.ReadFile(filepath.Join(dir, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\t")
	if len(fields) != 3 || fields[1] != "eve System 2026-01-01" || fields[2] != "File deleted: a b" {
		t.Fatalf("%q", raw)
	}
}

// The first line of a day moves the day before aside under its date; past
// AuditDays kept, one roll removes the oldest day and nothing else.
func TestLogRollsByDay(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")
	day := func(n int) time.Time { return time.Now().AddDate(0, 0, -n) }
	for n := 2; n <= audit.AuditDays+5; n++ {
		if err := os.WriteFile(path+"."+day(n).Format(audit.AuditDate), []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, []byte("yesterday\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, day(1), day(1)); err != nil {
		t.Fatal(err)
	}
	log := audit.Open(dir, nil)
	log.Add("System", "Started.")
	log.Add("System", "Again.")

	if raw, _ := os.ReadFile(path + "." + day(1).Format(audit.AuditDate)); string(raw) != "yesterday\n" {
		t.Fatalf("yesterday %q", raw)
	}
	if raw, _ := os.ReadFile(path); strings.Count(string(raw), "\n") != 2 || strings.Contains(string(raw), "yesterday") {
		t.Fatalf("today %q", raw)
	}
	days, _ := filepath.Glob(path + ".????-??-??")
	if len(days) != audit.AuditDays+4 {
		t.Fatalf("%d days kept, want %d", len(days), audit.AuditDays+4)
	}
	if _, err := os.Stat(path + "." + day(audit.AuditDays+5).Format(audit.AuditDate)); !os.IsNotExist(err) {
		t.Fatalf("the oldest day is still there: %v", err)
	}
}

// A day already set aside is never written over: the log is written on.
func TestLogRollNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")
	yesterday := time.Now().AddDate(0, 0, -1)
	os.WriteFile(path+"."+yesterday.Format(audit.AuditDate), []byte("kept\n"), 0o600)
	os.WriteFile(path, []byte("also\n"), 0o600)
	os.Chtimes(path, yesterday, yesterday)
	audit.Open(dir, nil).Add("System", "Started.")
	if raw, _ := os.ReadFile(path + "." + yesterday.Format(audit.AuditDate)); string(raw) != "kept\n" {
		t.Fatalf("aside %q", raw)
	}
	if raw, _ := os.ReadFile(path); !strings.HasPrefix(string(raw), "also\n") {
		t.Fatalf("log %q", raw)
	}
}

func TestSizeOf(t *testing.T) {
	for n, want := range map[int64]string{512: "512 B", 12 << 10: "12 KB", 2202009: "2.1 MB", 3 << 30: "3.0 GB"} {
		if got := audit.SizeOf(n); got != want {
			t.Errorf("sizeOf(%d) = %q, want %q", n, got, want)
		}
	}
}
