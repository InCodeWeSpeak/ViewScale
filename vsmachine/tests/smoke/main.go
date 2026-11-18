// smoke checks that what already works still works, against the live app server,
// and the lab Devices. It is run from the repository root.
//
//	go -C vsmachine run ./tests/smoke                          the fast tier
//	go -C vsmachine run ./tests/smoke -tier full               everything, Devices too
//	go -C vsmachine run ./tests/smoke -tier full -idle         and the checks that wait twelve minutes
//	go -C vsmachine run ./tests/smoke -suite roles,security    some suites of a tier
//	go -C vsmachine run ./tests/smoke -tier full -run "T9"     only the checks whose name matches
//
// Two tiers. fast is the app server, its API and MCP over HTTP: no channel to a
// Device and no ssh, and it takes about a minute. It runs after every push
// that deploys. full is fast and everything else: every lab Device's channel
// and ssh to the lab Devices. -idle adds to full
// the checks that wait out the idle timers.
//
// The suites: app-server (pages, sign-in, every list and the records a person
// makes), roles (both permissions tables for every role below the owner, by
// the route and over MCP), mcp (the agent endpoint as the owner's agent),
// security (credentials, refusals, headers and the probes a stranger makes),
// overload (hostile input on every route, and how long each list takes),
// pushes (what a write pushes to the Devices it changes, on a stand-in
// Device the run connects itself), daemon (the real daemon, run in this process against the
// app server); then, in the full tier, devices (each lab
// Device's channel) and connect (the Connect page's features, over ssh too).
//
// Every run names where, with no default: -app-server, -email and -devices.
// An app server is its address and, with -sqlite, which every run gives, its
// database file, which -app-server-bin's sql command reads.
// A channel is opened, and a Device changed, only on the Devices -devices
// names.
//
// It signs in by writing Sessions straight into the database for the
// person named by -email and for the roles subject, and ends them at the end: no
// password or browser is involved, but for the member of its own that the
// sign-in checks add. Everything else it makes -- a join
// code, a Group, a Policy, a stand-in Device -- is named smoke- and deleted
// again, and every role, switch and setting it changes is put back, pass or fail.
// What a run that never reached its end left behind is cleared an hour on. Two
// runs at once against one app server would change the same subject: run one at a
// time.
package main

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"flag"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

)

var (
	appServer    = flag.String("app-server", "", "the app server")
	email        = flag.String("email", "owner@smoke.test", "whose Session to test as: the owner")
	subject      = flag.String("subject", "subject@smoke.test", "the member whose role the roles suite changes")
	tier         = flag.String("tier", "fast", "fast or full")
	suites       = flag.String("suite", "", "suites to run within the tier, comma separated; empty for all of them")
	idle         = flag.Bool("idle", false, "with -tier full, also the idle-timer checks (about twelve minutes)")
	allowed      = flag.String("devices", "lab-windows,lab-debian,lab-ubuntu,lab-omarchy,lab-debian-cli", "the only Devices a check may open a channel to or change, by name")
	wayland      = flag.String("wayland", "lab-ubuntu", "a Device in -devices installed for the computer on a GNOME Wayland desktop somebody is signed in to, whose screen has to be a picture")
	sshHosts     = flag.String("ssh", "lab-windows=lab-vm-02,lab-debian=root@10.0.0.226,lab-ubuntu=root@10.0.4.4,lab-omarchy=root@10.0.4.22,lab-debian-cli=root@10.0.4.89", "name=ssh target for each lab Device, for the full tier")
	sshKey       = flag.String("ssh-key", "~/.ssh/lab-vm-02", "the key the ssh targets take")
	only         = flag.String("run", "", "only the checks whose suite and name match this regular expression, and what they need before them")
	sqlite       = flag.String("sqlite", "", "the app server's SQLite file, read and written through -app-server-bin")
	appServerBin = flag.String("app-server-bin", "app-server", "the app server's program, whose sql command runs the statements")
)

// Every suite, the tier it belongs to, and what it covers.
var catalogue = []struct {
	name, tier string
	run        func(*session)
}{
	{"app-server", "fast", appServerSuite},
	{"roles", "fast", rolesSuite},
	{"mcp", "fast", mcpSuite},
	{"security", "fast", securitySuite},
	{"overload", "fast", overloadSuite},
	{"pushes", "fast", pushesSuite},
	{"daemon", "fast", daemonSuite},
	{"devices", "full", deviceSuite},
	{"connect", "full", connectSuite},
	{"routed", "full", routedSuite},
}

// full is whether this run is the full tier.
func full() bool { return *tier == "full" }

type result struct {
	suite, name, status, detail string
	took                        time.Duration
}

var (
	resultsMu sync.Mutex
	results   []result
)

// check runs one test and prints its line as soon as it ends. A test returns
// an error to fail, skip() to skip and warn() to warn. Checks may run at the
// same time; each is one line.
func check(suite, name string, test func() error) {
	if *only != "" && !onlyRun(suite+" "+name) {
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
	r := result{suite: suite, name: name, status: "PASS", took: time.Since(start)}
	if err != nil {
		r.status, r.detail = "FAIL", err.Error()
		if s, ok := err.(skipped); ok {
			r.status, r.detail = "SKIP", string(s)
		}
		if w, ok := err.(warned); ok {
			r.status, r.detail = "WARN", string(w)
		}
		if n, ok := err.(noted); ok {
			r.status, r.detail = "PASS", string(n)
		}
	}
	line := fmt.Sprintf("%-4s %-8s %s (%.1fs)", r.status, suite, name, r.took.Seconds())
	if r.detail != "" {
		line += " -- " + r.detail
	}
	resultsMu.Lock()
	results = append(results, r)
	fmt.Println(line)
	resultsMu.Unlock()
}

type skipped string

func (s skipped) Error() string { return string(s) }
func skip(why string) error     { return skipped(why) }

// A warning is something to know that is not broken: a Device that has not
// yet taken a release it will take when it next connects, or a known open finding.
type warned string

func (w warned) Error() string { return string(w) }
func warn(why string) error    { return warned(why) }

// A note is a pass that says something worth reading: a number measured.
type noted string

func (n noted) Error() string { return string(n) }
func note(what string) error  { return noted(what) }

// together runs each of these at once and waits for all of them. A step that
// panics is a failure of its own rather than the end of the run.
func together(fns ...func()) {
	var wg sync.WaitGroup
	for _, f := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if p := recover(); p != nil {
					check("smoke", "a step run alongside others", func() error { return fmt.Errorf("panicked: %v", p) })
				}
			}()
			f()
		}()
	}
	wg.Wait()
}

// releaseSubject lets the roles suite change the subject: once the security
// suite has finished disabling it, or straight away when that suite is not run.
var releaseSubject = sync.OnceFunc(func() { close(subjectFirst) })

// Every request goes through one client, so the connections to the app server are
// kept and reused by the checks that run at the same time.
var web = &http.Client{
	Timeout:   60 * time.Second,
	Transport: &http.Transport{MaxIdleConnsPerHost: 64, IdleConnTimeout: 90 * time.Second, TLSClientConfig: ws.AnyCertificate},
}

// noFollow is the same client, answering a redirect rather than following it.
var noFollow = &http.Client{
	Timeout:       60 * time.Second,
	Transport:     web.Transport,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func main() {
	flag.Parse()
	if *only != "" {
		onlyPattern = regexp.MustCompile(*only)
	}
	if *tier != "fast" && *tier != "full" {
		fmt.Println("-tier is fast or full")
		os.Exit(2)
	}
	if *idle && !full() {
		fmt.Println("-idle goes with -tier full")
		os.Exit(2)
	}
	if *sqlite == "" {
		fmt.Println("give -sqlite: the app server's database file, which a run signs in through")
		os.Exit(2)
	}
	// Every flag that says where is given, so nothing lands anywhere by way of
	// a default.
	given := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { given[f.Name] = true })
	var missing []string
	for _, f := range []string{"app-server", "email", "devices"} {
		if !given[f] {
			missing = append(missing, "-"+f)
		}
	}
	if len(missing) > 0 {
		fmt.Printf("give %s: where the run goes\n", strings.Join(missing, ", "))
		os.Exit(2)
	}
	want := map[string]bool{}
	for _, s := range strings.Split(*suites, ",") {
		if s = strings.TrimSpace(s); s != "" {
			want[s] = true
		}
	}
	for s := range want {
		known := false
		for _, c := range catalogue {
			known = known || c.name == s
		}
		if !known {
			fmt.Printf("no suite %q\n", s)
			os.Exit(2)
		}
	}
	runs := func(name, inTier string) bool {
		return (len(want) == 0 || want[name]) && (inTier == "fast" || full())
	}

	started := time.Now()
	s, err := signIn()
	if err != nil {
		fmt.Println("FAIL setup    sign in --", err)
		os.Exit(1)
	}
	// However the run ends, what it made is ended.
	defer s.signOut()

	took := map[string]time.Duration{}
	var tookMu sync.Mutex
	timed := func(name string, run func(*session)) func() {
		return func() {
			at := time.Now()
			defer func() {
				if p := recover(); p != nil {
					check(name, "suite", func() error { return fmt.Errorf("panicked: %v", p) })
				}
				tookMu.Lock()
				took[name] = time.Since(at)
				tookMu.Unlock()
			}()
			run(s)
		}
	}

	// The fast suites run at the same time: none of them shares state another
	// changes, and the one member whose role changes is held by one at a time.
	if !runs("security", "fast") {
		releaseSubject()
	}
	var fast []func()
	for _, c := range catalogue {
		if c.tier == "fast" && runs(c.name, c.tier) {
			fast = append(fast, timed(c.name, c.run))
		}
	}
	together(fast...)
	// Read once every fast suite has made its requests: each 403 any of them
	// was answered.
	if runs("security", "fast") {
		check("security", "every 403 is said in one of a 403's sentences", forbiddenWords)
	}
	fastTook := time.Since(started)

	// The full suites one after another: each opens channels to the same lab
	// Devices, and a check that counts connections or pictures there would read
	// another suite's.
	for _, c := range catalogue {
		if c.tier != "full" || !runs(c.name, c.tier) {
			continue
		}
		timed(c.name, c.run)()
	}
	// Last of all: it uses the join limit up for a minute.
	if runs("security", "fast") {
		check("security", "one rate limit crossed once gives 429 in its words", joinLimitCrossed)
	}

	s.signOut()
	summary(took, fastTook, time.Since(started))
}

// summary prints each suite's count and time, and the run's.
func summary(took map[string]time.Duration, fastTook, total time.Duration) {
	type tally struct{ pass, fail, warn, skip int }
	by := map[string]*tally{}
	failed := 0
	for _, r := range results {
		t := by[r.suite]
		if t == nil {
			t = &tally{}
			by[r.suite] = t
		}
		switch r.status {
		case "PASS":
			t.pass++
		case "FAIL":
			t.fail++
			failed++
		case "WARN":
			t.warn++
		case "SKIP":
			t.skip++
		}
	}
	names := make([]string, 0, len(by))
	for n := range by {
		names = append(names, n)
	}
	order := map[string]int{}
	for i, c := range catalogue {
		order[c.name] = i
	}
	sort.Slice(names, func(i, j int) bool { return order[names[i]] < order[names[j]] })
	fmt.Printf("\n%-9s %5s %5s %5s %5s %8s\n", "suite", "pass", "fail", "warn", "skip", "time")
	for _, n := range names {
		t := by[n]
		fmt.Printf("%-9s %5d %5d %5d %5d %7.1fs\n", n, t.pass, t.fail, t.warn, t.skip, took[n].Seconds())
	}
	fmt.Printf("\n%d checks, %d failed. Fast suites %.1fs; whole run %.1fs, sign-in and clean-up included.\n",
		len(results), failed, fastTook.Seconds(), total.Seconds())
	if failed > 0 {
		os.Exit(1)
	}
}

var onlyPattern *regexp.Regexp

// onlyRun is whether -run asks for this check. A check that only finds what
// later ones need -- a lab Device's computer over ssh -- always runs.
func onlyRun(name string) bool {
	return onlyPattern.MatchString(name) || strings.Contains(name, "its computer over ssh")
}
