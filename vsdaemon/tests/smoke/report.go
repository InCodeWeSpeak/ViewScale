package main

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// A check returns nil to pass, skip(why) when something it needs is missing,
// note(what) to pass with something worth reading, and any other error to fail.
type skipped string

func (s skipped) Error() string { return string(s) }
func skip(why string) error     { return skipped(why) }

type noted string

func (n noted) Error() string { return string(n) }
func note(what string) error  { return noted(what) }

type result struct {
	group, name, status, reason string
	took                        time.Duration
}

// table is one set of results: the fast tier's, or one lab VM's. Each check
// prints its line as it ends, and the whole table is printed again at the end.
type table struct {
	title string
	mu    sync.Mutex
	rows  []result
}

// only is -run: the checks whose group and name match it. The checks that
// find what the others need -- the sign-in, the VM over ssh, its Device --
// run whatever it says.
var only *regexp.Regexp

var setup = map[string]bool{
	"the run signs in with an address and password":     true,
	"ssh reaches the VM":                                true,
	"its Device is found on the app server by hostname": true,
}

// check runs one check and records its result. Checks may run at once.
func (t *table) check(group, name string, test func() error) {
	if only != nil && !setup[name] && !only.MatchString(group+" "+name) {
		return
	}
	start := time.Now()
	err := func() (err error) {
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("panicked: %v", p)
			}
		}()
		return test()
	}()
	r := result{group: group, name: name, status: "PASS", took: time.Since(start)}
	switch e := err.(type) {
	case nil:
	case skipped:
		r.status, r.reason = "SKIP", string(e)
	case noted:
		r.reason = string(e)
	default:
		r.status, r.reason = "FAIL", err.Error()
	}
	t.mu.Lock()
	t.rows = append(t.rows, r)
	t.mu.Unlock()
	line := fmt.Sprintf("%-4s %-14s %-12s %s (%.1fs)", r.status, t.title, group, name, r.took.Seconds())
	if r.reason != "" {
		line += " -- " + r.reason
	}
	fmt.Println(line)
}

// skipAll records every check named as skipped for one reason.
func (t *table) skipAll(group, why string, names ...string) {
	for _, n := range names {
		t.check(group, n, func() error { return skip(why) })
	}
}

// print writes the table: one row a check, in the order they ended.
func (t *table) print() {
	t.mu.Lock()
	defer t.mu.Unlock()
	pass, fail, skips := 0, 0, 0
	groupWidth, nameWidth := len("Group"), len("Check")
	for _, r := range t.rows {
		groupWidth = max(groupWidth, len(r.group))
		nameWidth = max(nameWidth, min(len(r.name), 70))
	}
	fmt.Printf("\n== %s\n", t.title)
	format := fmt.Sprintf("%%-%ds  %%-%ds  %%-4s  %%s\n", groupWidth, nameWidth)
	fmt.Printf(format, "Group", "Check", "", "Reason")
	for _, r := range t.rows {
		name := r.name
		if len(name) > 70 {
			name = name[:67] + "..."
		}
		reason := r.reason
		if len(reason) > 160 {
			reason = reason[:157] + "..."
		}
		fmt.Printf(format, r.group, name, r.status, strings.ReplaceAll(reason, "\n", " "))
		switch r.status {
		case "PASS":
			pass++
		case "FAIL":
			fail++
		case "SKIP":
			skips++
		}
	}
	fmt.Printf("%d passed, %d failed, %d skipped\n", pass, fail, skips)
}

// failed is how many checks of the table failed.
func (t *table) failed() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 0
	for _, r := range t.rows {
		if r.status == "FAIL" {
			n++
		}
	}
	return n
}

// together runs each of these at once and waits for all of them.
func together(fns ...func()) {
	var wg sync.WaitGroup
	for _, f := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f()
		}()
	}
	wg.Wait()
}

// parallel runs fn for 0..n-1, width at a time.
func parallel(width, n int, fn func(int)) {
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(width, n) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				fn(i)
			}
		}()
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
}
