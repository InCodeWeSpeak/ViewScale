// vsmachine is what a device runs to be reachable.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/direct"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/helper"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/device"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/service"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
)

// Both are set at build time with -X main.version and -X main.appServerDefault.
var (
	version          = "dev"
	appServerDefault = "https://app.view-scale.com"
)

func main() {
	service.BuildVersion = version
	words, flags := host.Split(os.Args[1:])
	// A command word means somebody is at a prompt waiting to read an answer. A
	// window started with flags alone -- the join script's --code -- is not
	// attached: a copy attached to a console ends when that console is closed,
	// and closing the prompt that started a session is not ending it.
	if len(words) > 0 || slices.Contains(flags, "--version") || slices.Contains(flags, "-version") {
		host.AttachParentConsole()
	}
	set := flag.NewFlagSet("vsmachine", flag.ExitOnError)
	code := set.String("code", "", "the join code")
	appServer := set.String("app-server", appServerDefault, "where it dials")
	console := set.Bool("console", true, "set the computer up for console access (Xorg, no idle suspend)")
	showVersion := set.Bool("version", false, "print the version and stop")
	// What the service launches its own copy with, and nobody types: the socket
	// or pipe it links back on, which only that copy can open.
	link := set.String("link", "", "where the service is listening")
	secure := set.Bool("secure", false, "the copy follows the console secure desktop")
	device := set.String("device", "", "the Device whose install this acts on")
	adopt := set.String("adopt", "", "a hand-off file an elevated copy reads its identity from")
	elevatedSession := set.Bool("session", false, "the install is an elevated session, removed when it ends")
	// What a temporary session at a Linux terminal hands itself to, the Device
	// on its standard input. Nobody types this either.
	detached := set.Bool("detached", false, "the session goes on in its window, without its terminal")
	set.Parse(flags)
	// An install asks about console access only where it was not told.
	consoleGiven := false
	set.Visit(func(f *flag.Flag) { consoleGiven = consoleGiven || f.Name == "console" })
	// Which install this copy is: named, or the folder it runs from.
	store.SetInstance(*device)
	if store.Instance == "" {
		store.SetInstance(store.InstanceFromSelf())
	}

	if *showVersion {
		fmt.Println(version)
		return
	}
	command := ""
	if len(words) > 0 {
		command = words[0]
		words = words[1:]
	}
	self = roleOf(command)
	window.Start(self)
	switch command {
	case "":
		if *detached {
			go endEarly()
			os.Exit(service.RunDetached(serveTemporary))
		} else {
			windowMode(*appServer, *code)
		}
	case "install":
		installMode(*appServer, *code, *console, consoleGiven, *adopt, *elevatedSession)
	case "uninstall":
		uninstallMode(*appServer)
	case "run":
		runMode(*appServer)
	// The copy that draws the window in somebody's session, for the service.
	case "agent":
		os.Exit(window.RunCopy(*link, *secure))
	// The window in a session other than the one being drawn.
	case "chat":
		window.RunChatOnly(*link)
	case "policy":
		policyCommand(words)
	// What a copy about to end for an update leaves behind. Nobody types this.
	case "restart-service":
		if err := service.StartService(); err != nil {
			stop(err.Error())
		}
	case "secure-attention":
		if err := input.SecureAttentionCommand(words); err != nil {
			stop(err.Error())
		}
	default:
		stop("vsmachine: " + command + " is not a command")
	}
}

// self is what this process is, decided once from how it was started.
var self role.Role

// kids are the copies of this program the service runs in people's sessions.
var kids = helper.NewSupervisor()

// stop says why nothing more can be done, and ends the process. Only main
// ends the process.
// endEarly stops the process when its window closes before the session joined:
// there is no Device to end.
func endEarly() {
	if why, ok := <-window.EndedEarly(); ok {
		stop(why)
	}
}

func stop(why string) {
	fmt.Fprintln(os.Stderr, why)
	os.Exit(1)
}

// roleOf is the role a command word starts: a copy started with none is a
// temporary session, run is the computer's service, and agent and chat are
// copies the service starts in a session. Anything else is a command. Whether
// it runs as SYSTEM or root is read from the account here, once.
func roleOf(command string) role.Role {
	r := role.Role{Kind: role.CLI, System: host.IsSystem()}
	switch command {
	case "":
		r.Kind = role.Session
	case "run":
		r.Kind = role.Service
	case "agent":
		r.Kind = role.Helper
	case "chat":
		r.Kind = role.Chat
	}
	return r
}

// ---- the three ways it runs ----

// Window mode: consent, then join if needed, then a temporary session whose key
// lives in memory only. Its log is kept in a folder of its own. On a Linux
// desktop the session then goes on in its window, without the terminal it was
// started from (service/detach_linux.go). The code decides, not how this copy was
// started: given a permanent code it installs instead.
func windowMode(appServer, code string) {
	if code == "" {
		code = givenCode()
	}
	if permanentCode(code) {
		installFromWindow(appServer, code)
		return
	}
	go endEarly()
	if !window.Consent() {
		stop("Nothing was allowed, so nothing is running.")
	}
	held, seed := joinSession(appServer, code)
	if service.HandToWindow(self, held, seed) {
		return
	}
	os.Exit(serve(store.Folder{Logs: store.SessionLogDir(held.DeviceID)}, held, seed, appServer, device.Temporary))
}

func installMode(appServer, code string, console, consoleGiven bool, adopt string, session bool) {
	// An elevated copy is handed its identity in a file: it reads it, writes it
	// to the computer's store -- as an elevated session, or as an install for
	// good -- and installs the service.
	if adopt != "" {
		handed, seed, err := service.ReadAdopt(adopt)
		if err != nil {
			stop(err.Error())
		}
		held := &handed.Held
		held.ElevatedSession = handed.Session || session
		host.ElevatedInstall.Store(held.ElevatedSession)
		keys := store.Folder{Dir: store.SystemDir()}
		if err := keys.Save(*held, seed); err != nil {
			stop(err.Error())
		}
		// The copy that asked wrote Elevated. into a log of its own; the
		// elevated session's log, which its service writes from here on, says
		// it too, under whoever asked.
		if held.ElevatedSession {
			by := handed.By
			if by == "" {
				by = "System"
			}
			audit.Open(keys.Dir, nil).Add(by, "Elevated.")
		}
		if err := service.Install(console); err != nil {
			stop(err.Error())
		}
		fmt.Println("Installed. This device is " + held.DeviceID + ".")
		return
	}
	// Refused before anything is asked, as installWith refuses it.
	if code != "" && !permanentCode(code) {
		stop(errTemporaryCode.Error())
	}
	if err := service.MayInstall(); err != nil {
		stop(err.Error())
	}
	if !service.AskInstall() {
		stop("Install cancelled.")
	}
	if !consoleGiven {
		if yes, asked := service.AskConsole(); asked {
			console = yes
		}
	}
	if err := installWith(appServer, code, console); err != nil {
		stop(err.Error())
	}
	service.OfferReboot()
}

// installWith joins with a permanent code and installs the service, or
// without a code installs the Device already here. A temporary code is
// refused before anything else: it only ever starts a session.
func installWith(appServer, code string, console bool) error {
	if code != "" && !permanentCode(code) {
		return errTemporaryCode
	}
	// Before a code is spent on a computer this cannot install on.
	if err := service.MayInstall(); err != nil {
		return err
	}
	// Without a code this installs a Device already here, so it is that one's.
	if code == "" {
		if err := store.PickInstance(); err != nil {
			return err
		}
	}
	held, seed, err := enrol(store.Folder{Dir: store.SystemDir()}, appServer, code, true)
	if err != nil {
		return err
	}
	// Joining is what told a fresh copy which Device it is.
	keys := store.Folder{Dir: store.SystemDir()}
	if err := keys.Save(*held, seed); err != nil {
		return err
	}
	if err := service.Install(console); err != nil {
		return err
	}
	fmt.Println("Installed. This device is " + held.DeviceID + ".")
	return nil
}

// installFromWindow is a permanent code given to a copy started with no
// command -- by the join script, or a download named for its code: it
// installs, as install does. A copy that is not an administrator yet asks
// Windows for one, and the copy Windows starts installs. What happened is said
// in a box, since a copy started this way has no console to print to.
func installFromWindow(appServer, code string) {
	err := service.MayInstall()
	if err == nil {
		err = installWith(appServer, code, true)
	} else {
		err = service.AsAdmin(appServer, code)
	}
	if err != nil {
		window.ShowError(err.Error())
		stop(err.Error())
	}
	window.ShowNote("Installed.")
}

// Uninstalling removes the service, tells the app server, and forgets the key -- of
// this install only.
func uninstallMode(appServer string) {
	if err := store.PickInstance(); err != nil {
		stop(err.Error())
	}
	if store.Instance == "" {
		stop("Nothing is installed here.")
	}
	keys, held, seed := store.Find()
	if err := service.Uninstall(); err != nil {
		stop(err.Error())
	}
	if held == nil {
		// Nothing could be read, but something may still be on disk, and it must
		// not be left behind for the next install to adopt.
		if s := (store.Folder{Dir: store.SystemDir()}); s.Installed() {
			if err := s.Forget(); err != nil {
				stop("Could not remove " + s.Dir + ": " + err.Error())
			}
			fmt.Println("Removed unreadable " + store.ConfigFile + " in " + s.Dir + ".")
		}
		fmt.Println("Uninstalled.")
		return
	}
	os.Exit(serve(keys, held, seed, appServer, device.Uninstalling))
}

// run is the service's entry point, and an install's foreground run for
// whoever is looking at one by hand. It runs a Device installed here; joining
// is install's, or a temporary session's.
func runMode(appServer string) {
	if err := store.PickInstance(); err != nil {
		stop(err.Error())
	}
	keys, held, seed := store.Find()
	if held == nil {
		stop("Nothing is installed here.")
	}
	keepCrashes(keys.Dir)
	// An elevated session's service, before it starts drawing anything: it
	// stays in the session it was elevated from.
	if held.ElevatedSession {
		host.ElevatedInstall.Store(true)
		kids.Pin(held.SessionID, held.ElevatedAt)
	}
	// The computer's service asks for the .local name a browser on its network
	// gives as its address, so a phone beside it goes direct. Its firewall rule
	// lets the answers in; a temporary session does not ask.
	direct.AskLocalNames()
	work := func() { os.Exit(serve(keys, held, seed, appServer, device.Installed)) }
	if !service.RunAsService(work, kids) {
		work()
	}
}

// keepCrashes has a crash's stack written to crash.log in dir. A service's
// stderr goes nowhere, so without it a crash leaves only "terminated
// unexpectedly" in the system's log. Each start is a line, and a file grown
// past 1 MB starts over.
func keepCrashes(dir string) {
	if dir == "" {
		return
	}
	path, flags := filepath.Join(dir, "crash.log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND
	if info, err := os.Stat(path); err == nil && info.Size() > 1<<20 {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "%s vsmachine %s started\n", time.Now().Format(time.RFC3339), version)
	if debug.SetCrashOutput(f, debug.CrashOptions{}) != nil {
		f.Close()
	}
}

// serve runs this Device, on the app server it joined unless told otherwise,
// in mode. It answers the code the process ends with.
func serve(keys store.Folder, held *store.Config, seed []byte, appServer string, mode device.Mode) int {
	if appServer == appServerDefault && held.AppServer != "" {
		appServer = held.AppServer
	}
	return device.RunDaemon(device.Config{Role: self, Children: kids, Desktop: kids.Desktop(self), Version: version, Keys: keys, Held: held, Seed: seed,
		AppServer: appServer, Mode: mode, Window: func(c device.Controls) device.UI { return window.NewUI(c) }})
}

// serveTemporary is serve for a temporary session handed to its own copy.
func serveTemporary(keys store.Folder, held *store.Config, seed []byte, appServer string) int {
	return serve(keys, held, seed, appServer, device.Temporary)
}

// ---- joining ----

// joinSession enrols with nothing on disk: the key lasts as long as the window.
func joinSession(appServer, code string) (*store.Config, []byte) {
	held, seed, err := enrol(store.Folder{}, appServer, code, false)
	if err != nil {
		// A session started from a download has no console to print to: closing
		// without a word looked like the window had simply gone away.
		window.ShowError(err.Error())
		stop(err.Error())
	}
	return held, seed
}

// enrol turns a join code into a Device, and this copy into that Device's
// install. installed says it will run as the computer's service.
func enrol(keys store.Folder, appServer, code string, installed bool) (*store.Config, []byte, error) {
	if held, seed, err := keys.Load(); err == nil {
		// A code given on the command line is an instruction to join, not a
		// suggestion: adopting the old identity instead would report success for a
		// Device the app server never heard of, and leave the code unspent.
		if code != "" && held.DeviceID != "" {
			return nil, nil, errors.New("this install is already " + held.DeviceID +
				"; run its 'vsmachine uninstall' before joining with a new code")
		}
		return held, seed, nil
	}
	// A config.json that is there but unreadable is worse than none: this
	// account cannot use it and cannot replace it either.
	if keys.Installed() {
		return nil, nil, errors.New(store.ConfigFile + " in " + keys.Dir +
			" cannot be read by this account; run 'vsmachine uninstall' as an administrator first")
	}
	if code == "" {
		code = codeFromName()
	}
	if code == "" {
		code = os.Getenv("VSMACHINE_CODE")
	}
	if code == "" {
		code = ask("Join code: ")
	}
	if code == "" {
		return nil, nil, errors.New("no join code, so there is nothing to join")
	}
	// The code's kind decides what joining is: a temporary code only ever
	// starts a session, and a permanent one only ever installs. The app server
	// refuses a mismatch as well.
	if permanentCode(code) != installed {
		if installed {
			return nil, nil, errTemporaryCode
		}
		return nil, nil, errPermanentCode
	}

	seed, err := store.NewSeed()
	if err != nil {
		return nil, nil, err
	}
	ident, err := store.IdentityFrom(seed)
	if err != nil {
		return nil, nil, err
	}
	facts := host.Gather(self)
	// An install is joined by an administrator; the service will run as SYSTEM.
	if installed {
		facts.RunAs = "system"
	}
	body, err := json.Marshal(map[string]any{
		"code":             code,
		"publicKey":        ident.Public(),
		"hostname":         facts.Hostname,
		"os":               facts.OS,
		"osVersion":        facts.OSVersion,
		"arch":             facts.Arch,
		"vsmachineVersion": version,
		"installed":        installed,
		"runAs":            facts.RunAs,
	})
	if err != nil {
		return nil, nil, err
	}
	response, err := (&http.Client{Timeout: 30 * time.Second, Transport: ws.AnyCertificateTransport}).Post(appServer+"/api/daemon", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	defer response.Body.Close()
	var joined struct {
		DeviceID        string `json:"deviceId"`
		ServerPublicKey string `json:"serverPublicKey"`
		Error           string `json:"error"`
	}
	json.NewDecoder(response.Body).Decode(&joined)
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
		if joined.Error != "" {
			return nil, nil, errors.New(joined.Error)
		}
		return nil, nil, errors.New("that join code was not taken: " + response.Status)
	}
	if joined.DeviceID == "" {
		return nil, nil, errors.New("the app server answered the join without a Device")
	}
	store.SetInstance(joined.DeviceID)
	return &store.Config{DeviceID: joined.DeviceID, AppServer: appServer, ServerPublicKey: joined.ServerPublicKey}, seed, nil
}

// The download link names the file after the code.
var namedCode = regexp.MustCompile(`-(\d{3}-\d{3}(?:-\d{3})?)(\.exe)?$`)

// What joining with the wrong kind of code is refused with, here and by the
// app server in the same words.
var (
	errTemporaryCode = errors.New("Temporary codes start a session.")
	errPermanentCode = errors.New("Permanent codes install.")
)

// permanentCode is whether a code is a permanent one: nine digits, where a
// temporary code has six.
func permanentCode(code string) bool {
	n := 0
	for _, r := range code {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n == 9
}

// givenCode is a code given other than on the command line: in the file's
// name, or in the environment. Nothing is asked.
func givenCode() string {
	if code := codeFromName(); code != "" {
		return code
	}
	return os.Getenv("VSMACHINE_CODE")
}

func codeFromName() string {
	self, err := os.Executable()
	if err != nil {
		return ""
	}
	if found := namedCode.FindStringSubmatch(filepath.Base(self)); found != nil {
		return found[1]
	}
	return ""
}

func ask(question string) string {
	t := host.Terminal()
	if t == nil {
		t = os.Stdin
	}
	fmt.Print(question)
	line, err := bufio.NewReader(t).ReadString('\n')
	if err != nil {
		return ""
	}
	return strings.TrimSpace(line)
}

// ---- the switches, from the command line ----

func settings() *store.Policy {
	if err := store.PickInstance(); err != nil {
		stop(err.Error())
	}
	keys, _, _ := store.Find()
	if keys.Dir == "" {
		stop("Nothing is installed here.")
	}
	return store.OpenPolicy(keys.Dir)
}

func policyCommand(words []string) {
	if len(words) == 0 {
		held := settings().Get()
		if held.Policy == nil {
			fmt.Println("No Policy held, so nothing runs.")
			return
		}
		shown, _ := json.MarshalIndent(held.Policy, "", "  ")
		fmt.Println(string(shown))
		fmt.Println("hash " + held.Hash)
		return
	}
	switch words[0] {
	case "updates":
		on := onOff(words, 1)
		settings().Change(func(f *store.PolicyFile) { f.AcceptsUpdates = on })
	case "get":
		// The running Device sees this within two seconds and asks the app server.
		settings().Change(func(f *store.PolicyFile) { f.GetPolicy = true })
		fmt.Println("Asked.")
	default:
		stop("vsmachine policy [updates on|off | get]")
	}
}

func onOff(words []string, at int) bool {
	if len(words) <= at {
		stop("say on or off")
	}
	switch words[at] {
	case "on":
		return true
	case "off":
		return false
	}
	stop("say on or off, not " + words[at])
	return false
}
