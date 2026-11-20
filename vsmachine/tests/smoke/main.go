// smoke checks that what already works still works, end to end. It is run
// from the repository root:
//
//	go -C vsmachine run ./tests/smoke                     the fast tier, against the dev app server
//	go -C vsmachine run ./tests/smoke -scratch            the fast tier, against an app server it starts itself
//	go -C vsmachine run ./tests/smoke -tier full          the fast tier, then every lab VM
//	go -C vsmachine run ./tests/smoke -run 'Policy|MCP'   only the checks whose group and name match
//
// The fast tier is the app server, its API and MCP over HTTP: pages, headers,
// every route's door, the database answering, the signed manifest, OAuth, and
// a real daemon run in this process. It needs no database and no ssh, takes
// about a minute, and runs after every deploy. -scratch builds the app server
// from this repository and starts it on a fresh database, which adds the
// checks that need the database, read through the app server's own sql
// command.
//
// The full tier adds the feature groups of docs/full-test.md, run against each
// VM in the lab file (-lab, lab.example.json shows its shape), one table a VM.
// Each Device is found by its hostname at run time, since reinstalls change
// the ids. The full tier changes the VMs and puts them back: it locks and
// signs out their consoles, reboots them, drops their network for half a
// minute, and installs a second Device beside each VM's own and removes it
// again. Its RDP sessions come from xfreerdp in tests/xvfb's container, so it
// needs podman or docker for the Windows "Which screen" checks.
//
// The run signs in with an address and password, as the sign-in page does,
// and signs an agent in through OAuth from that Session. Against a scratch
// app server the owner is made with a password only the run knows. Against
// any other, they come from VIEWSCALE_EMAIL and VIEWSCALE_PASSWORD, in the
// environment or the env file (-env); without them, the checks that need a
// Session are skipped. Secrets are never printed.
//
// Everything the run makes is named smoke- and deleted again, and every
// Policy it moves a Device off is put back, pass or fail.
package main

import (
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

var (
	appServer = flag.String("app-server", "https://localhost:8080", "the app server, unless -scratch: the local one by default")
	scratchOn = flag.Bool("scratch", false, "build the app server from this repository and run against it, database checks included")
	tierFlag  = flag.String("tier", "fast", "fast, or full for the lab VMs too")
	labPath   = flag.String("lab", "~/.config/viewscale-lab.json", "the lab file, for -tier full")
	envPath   = flag.String("env", "~/.config/viewscale-lab.env", "the env file secrets are read from when the environment lacks them")
	runFlag   = flag.String("run", "", "only the checks whose group and name match this regular expression")
)

func main() {
	flag.Parse()
	if *tierFlag != "fast" && *tierFlag != "full" {
		fmt.Println("-tier is fast or full")
		os.Exit(2)
	}
	if *runFlag != "" {
		only = regexp.MustCompile(*runFlag)
	}
	loadEnv(*envPath)
	started := time.Now()

	var lab *labFile
	if *tierFlag == "full" {
		var err error
		if lab, err = readLab(*labPath); err != nil {
			fmt.Println("the lab file:", err)
			os.Exit(2)
		}
		sshKey = lab.SSHKey
	}

	var scr *scratch
	email, password := secretOf("VIEWSCALE_EMAIL"), secretOf("VIEWSCALE_PASSWORD")
	server = strings.TrimRight(*appServer, "/")
	if *scratchOn {
		var err error
		if scr, err = startScratch(); err != nil {
			fmt.Println("FAIL the scratch app server:", err)
			os.Exit(1)
		}
		defer scr.stop()
		email, password = scr.email, scr.password
	}
	fmt.Println("app server", server)

	fast := &table{title: "fast"}
	var acc *account
	fast.check("Sign-in", "the run signs in with an address and password", func() error {
		if email == "" || password == "" {
			return skip("no VIEWSCALE_EMAIL and VIEWSCALE_PASSWORD in the environment or " + *envPath)
		}
		var err error
		acc, err = signIn(email, password)
		return err
	})
	if acc != nil {
		defer acc.signOut()
	}

	fastTier(fast, acc, scr)
	tables := []*table{fast}
	if lab != nil {
		tables = append(tables, fullTier(lab, acc)...)
	}

	failed := 0
	for _, t := range tables {
		t.print()
		failed += t.failed()
	}
	fmt.Printf("\n%d failed. %.0fs in all.\n", failed, time.Since(started).Seconds())
	if acc != nil {
		acc.signOut()
	}
	if scr != nil {
		scr.stop()
	}
	if failed > 0 {
		os.Exit(1)
	}
}
