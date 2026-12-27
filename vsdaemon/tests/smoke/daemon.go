package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	daemon "github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/device"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/ws"
)

// daemonChecks run the real daemon in this process against the app server:
// joined with a permanent code of the run's own, holding its key in a folder of
// the run's, asking nobody anything, and with a service manager that only notes
// what it is asked. Nothing on this computer is installed, drawn or captured,
// and no lab VM is reached, which keeps it in the fast tier.
func daemonChecks(t *table, acc *account) {
	const group = "Daemon"
	names := []string{
		"a daemon joins with a permanent code",
		"it comes online holding the Policy it joined with",
		"a person's channel opens, answers a ping and hears its own chat line",
		"Connect off in its Policy refuses the next channel",
		"an agent's channel opens sealed and a sealed ask is answered",
		"a page's call said as an agent is held to the agent levels",
		"a socket cut under it is dialled again",
		"an RDP Jump Device through it is on 3389, asks for a user, and says what refused it",
		"a socket for its id without its key is closed 4401 and takes nothing",
		"deleted, it is told so, forgets its key, removes its service and ends",
	}
	if acc == nil {
		t.skipAll(group, "not signed in", names...)
		return
	}
	var d *inProcess
	t.check(group, names[0], func() (err error) {
		d, err = startInProcess(acc)
		return err
	})
	if d == nil {
		t.skipAll(group, "the daemon did not join", names[1:]...)
		return
	}
	defer d.remove()

	t.check(group, names[1], func() error {
		return d.until(30*time.Second, "online and holding its Policy", func(row map[string]any) bool {
			return online(row) && row["compliant"] == float64(1)
		})
	})

	t.check(group, names[2], func() error {
		return acc.person.openDevice(d.id, func(c *channel) error {
			if _, err := c.request("channel.ping", map[string]any{}, 10*time.Second); err != nil {
				return err
			}
			line := "smoke chat " + lower(6)
			// Said, not called: the line can come back ahead of a reply, which
			// request would read past.
			if err := c.send("chat.create", map[string]any{"text": line}); err != nil {
				return fmt.Errorf("chat.create: %v", err)
			}
			return c.until("chat.said with the line", 10*time.Second, func(f frame) (bool, error) {
				m, _ := f.params["message"].(map[string]any)
				return f.method == "chat.said" && m != nil && m["text"] == line, nil
			})
		})
	})

	t.check(group, names[3], func() error {
		if _, err := acc.person.want(204, "PATCH", "/api/policies/"+d.policy, map[string]any{"person_connect": "disabled"}); err != nil {
			return err
		}
		defer acc.person.do("PATCH", "/api/policies/"+d.policy, map[string]any{"person_connect": "allow"})
		for deadline := time.Now().Add(30 * time.Second); ; {
			err := acc.person.openDevice(d.id, func(*channel) error { return nil })
			if err != nil {
				if !strings.Contains(err.Error(), "person_connect is disabled") {
					return fmt.Errorf("refused, but not by the Policy: %v", err)
				}
				return nil
			}
			if time.Now().After(deadline) {
				return errors.New("channels still opened 30s after Connect was turned off")
			}
			time.Sleep(time.Second)
		}
	})

	t.check(group, names[4], func() error {
		if _, err := acc.person.want(204, "PATCH", "/api/policies/"+d.policy, map[string]any{"agent_connect": "allow"}); err != nil {
			return err
		}
		agent, err := acc.agentOf()
		if err != nil {
			return err
		}
		rules, err := agent.tool("instructions_list", map[string]any{"device": d.id})
		if err != nil {
			return err
		}
		handle, _ := rules["handle"].(string)
		if handle == "" {
			return fmt.Errorf("instructions_list answered no handle: %v", rules)
		}
		if _, err := agent.tool("connect", map[string]any{"device": d.id, "handle": handle}); err != nil {
			return fmt.Errorf("connect: %w", err)
		}
		_, err = agent.tool("chat_list", map[string]any{"device": d.id, "handle": handle})
		return err
	})

	t.check(group, names[5], func() error {
		if _, err := acc.person.want(204, "PATCH", "/api/policies/"+d.policy, map[string]any{"person_connect": "allow", "agent_connect": "allow", "person_commands": "allow", "agent_commands": "disabled"}); err != nil {
			return err
		}
		return acc.person.openDevice(d.id, func(c *channel) error {
			if _, err := c.requestAs(wire.AudienceAgent, "terminal.read", map[string]any{}, 10*time.Second); err == nil || !strings.Contains(err.Error(), "agent_commands is disabled") {
				return fmt.Errorf("terminal.read as an agent answered %v, not agent_commands is disabled", err)
			}
			if _, err := c.requestAs(wire.AudienceAgent, "chat.list", map[string]any{}, 10*time.Second); err != nil {
				return fmt.Errorf("chat.list as an agent: %w", err)
			}
			_, err := c.request("channel.ping", map[string]any{}, 10*time.Second)
			return err
		})
	})

	t.check(group, names[6], func() error {
		if d.relay == nil {
			return skip("the app server is reached by name, through a proxy a relay cannot stand in for")
		}
		if _, err := acc.person.want(204, "PATCH", "/api/policies/"+d.policy, map[string]any{"person_connect": "allow"}); err != nil {
			return err
		}
		before := d.relay.accepted()
		d.relay.cut()
		for deadline := time.Now().Add(30 * time.Second); d.relay.accepted() == before; {
			if time.Now().After(deadline) {
				return errors.New("not dialled again within 30s")
			}
			time.Sleep(200 * time.Millisecond)
		}
		if err := d.until(30*time.Second, "online again", online); err != nil {
			return err
		}
		return acc.person.openDevice(d.id, func(*channel) error { return nil })
	})

	t.check(group, names[7], func() error { return rdpThrough(acc, d) })

	t.check(group, names[8], func() error {
		before, err := d.onlineSince()
		if err != nil {
			return err
		}
		// A one-time key of its own, but not the Device's key: the hello
		// cannot be sealed as the app server expects, so it opens nothing.
		once, _ := ecdh.X25519().GenerateKey(rand.Reader)
		h := http.Header{}
		h.Set("X-Device-Key", wire.B64.EncodeToString(once.PublicKey().Bytes()))
		c, _, err := ws.Dial(context.Background(), d.address+"/api/daemon/"+d.id+"/connect", h)
		if err != nil {
			return fmt.Errorf("the upgrade itself: %w", err)
		}
		defer c.Close(1000, "")
		hello := make([]byte, 64)
		rand.Read(hello)
		c.WriteMessage(ws.OpText, hello)
		c.ReadWithin(10 * time.Second)
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				var closed *ws.CloseError
				if !errors.As(err, &closed) || closed.Code != 4401 {
					return fmt.Errorf("closed with %v, not 4401", err)
				}
				break
			}
		}
		after, err := d.onlineSince()
		if err != nil {
			return err
		}
		if after != before {
			return fmt.Errorf("its socket was replaced: online since %v, then %v", before, after)
		}
		return nil
	})

	t.check(group, names[9], func() error {
		if _, err := acc.person.want(204, "DELETE", "/api/devices/"+d.id, nil); err != nil {
			return err
		}
		select {
		case code := <-d.ended:
			d.stop = nil
			if code != 0 {
				return fmt.Errorf("ended %d", code)
			}
		case <-time.After(30 * time.Second):
			return errors.New("still running 30s after it was deleted")
		}
		if d.keys.Installed() {
			return errors.New("its key outlived it")
		}
		if asked := d.services.calls(); !slices.Contains(asked, "Uninstall") {
			return fmt.Errorf("its service was not removed: asked %v", asked)
		}
		return nil
	})
}

// inProcess is the daemon this run started, and what it made for it.
type inProcess struct {
	acc              *account
	id, policy, code string
	// address is where it dials.
	address  string
	keys     store.Folder
	services *notedServices
	relay    *relay
	ended    chan int
	stop     context.CancelFunc
}

func startInProcess(acc *account) (*inProcess, error) {
	d := &inProcess{acc: acc, ended: make(chan int, 1)}
	segments, err := acc.person.list("/api/segments?limit=1", "segments")
	if err != nil {
		return nil, err
	}
	if len(segments) == 0 {
		return nil, skip("no Segment to join into")
	}
	made, err := acc.person.want(201, "POST", "/api/policies", map[string]any{"name": "smoke-daemon-" + lower(6), "person_connect": "allow"})
	if err != nil {
		return nil, err
	}
	d.policy = fmt.Sprint(made["id"])
	code, err := acc.person.want(201, "POST", "/api/join-codes", map[string]any{"label": "smoke-daemon", "kind": "permanent",
		"segment_id": segments[0]["id"], "policy_id": d.policy})
	if err != nil {
		d.remove()
		return nil, err
	}
	d.code = joinCodeOf(code["code"])

	seed, err := store.NewSeed()
	if err != nil {
		d.remove()
		return nil, err
	}
	ident, err := store.IdentityFrom(seed)
	if err != nil {
		d.remove()
		return nil, err
	}
	joined, err := nobody.do("POST", "/api/daemon", map[string]any{
		"code": d.code, "publicKey": ident.Public(), "hostname": "smoke-daemon", "os": "windows",
		"osVersion": "smoke", "arch": "amd64", "vsdaemonVersion": "0.0.0", "installed": true, "runAs": "user"})
	if err != nil {
		d.remove()
		return nil, err
	}
	d.id, _ = joined.body["deviceId"].(string)
	serverKey, _ := joined.body["serverPublicKey"].(string)
	if (joined.status != 200 && joined.status != 201) || d.id == "" {
		d.remove()
		return nil, fmt.Errorf("the join answered %d: %s", joined.status, joined.said())
	}
	dir, err := os.MkdirTemp("", "smoke-daemon-")
	if err != nil {
		d.remove()
		return nil, err
	}
	d.keys = store.Folder{Dir: dir}
	// What an install keeps beside its key; the daemon is handed its identity,
	// and this is only what it forgets.
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{}"), 0o600); err != nil {
		d.remove()
		return nil, err
	}
	target, err := url.Parse(server)
	if err != nil {
		d.remove()
		return nil, err
	}
	// A relay the run can cut stands between the daemon and an app server
	// reached at an address and port, such as a scratch one. One reached by
	// name sits behind a proxy that reads the name, so it is dialled direct.
	d.address = server
	if ip := net.ParseIP(target.Hostname()); ip != nil && target.Port() != "" {
		if d.relay, err = newRelay(target.Host); err != nil {
			d.remove()
			return nil, err
		}
		d.address = target.Scheme + "://" + d.relay.address()
	}
	d.services = &notedServices{}
	ctx, stop := context.WithCancel(context.Background())
	d.stop = stop
	go func() {
		d.ended <- daemon.RunDaemon(daemon.Config{
			Version: "smoke", Keys: d.keys, Held: &store.Config{DeviceID: d.id, ServerPublicKey: serverKey}, Seed: seed,
			AppServer: d.address, Mode: daemon.Installed,
			UI: silentUI{}, Services: d.services, Context: ctx,
		})
	}()
	return d, nil
}

// onlineSince is when the Device's socket came online; it fails when the
// Device is not online.
func (d *inProcess) onlineSince() (float64, error) {
	rows, err := d.acc.person.list("/api/devices?id="+d.id, "devices")
	if err != nil {
		return 0, err
	}
	if len(rows) != 1 || !online(rows[0]) {
		return 0, errors.New("not online")
	}
	since, _ := firstConnection(rows[0])["online_since"].(float64)
	return since, nil
}

// until waits for the Device's row to be ok.
func (d *inProcess) until(within time.Duration, what string, ok func(row map[string]any) bool) error {
	var last map[string]any
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		rows, err := d.acc.person.list("/api/devices?id="+d.id, "devices")
		if err == nil && len(rows) == 1 {
			last = rows[0]
			if ok(last) {
				return nil
			}
		}
	}
	return fmt.Errorf("not %s within %v: online_since %v, offline_since %v, compliant %v",
		what, within, firstConnection(last)["online_since"], firstConnection(last)["offline_since"], last["compliant"])
}

// remove stops the daemon and deletes what the run made for it, through the
// API: the Device, its join code and its Policy.
func (d *inProcess) remove() {
	if d.stop != nil {
		d.stop()
		select {
		case <-d.ended:
		case <-time.After(10 * time.Second):
		}
	}
	if d.relay != nil {
		d.relay.close()
	}
	p := d.acc.person
	if d.id != "" {
		p.do("DELETE", "/api/devices/"+d.id, nil)
	}
	if d.code != "" {
		p.do("DELETE", "/api/join-codes/"+d.code, nil)
	}
	if d.policy != "" {
		p.do("DELETE", "/api/policies/"+d.policy, nil)
	}
	if d.keys.Dir != "" {
		os.RemoveAll(d.keys.Dir)
	}
}

// joinCodeOf is a join code as a path or a query names it: the number written
// out whole.
func joinCodeOf(v any) string {
	if n, ok := v.(float64); ok {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// firstConnection is a Device row's first connection: its daemon, or a Jump
// Device's first. Only a connection has a status.
func firstConnection(row map[string]any) map[string]any {
	list, _ := row["connections"].([]any)
	if len(list) == 0 {
		return map[string]any{}
	}
	c, _ := list[0].(map[string]any)
	if c == nil {
		return map[string]any{}
	}
	return c
}

// online is a Device row's first connection connected now.
func online(row map[string]any) bool {
	c := firstConnection(row)
	on, _ := c["online_since"].(float64)
	off, _ := c["offline_since"].(float64)
	return on > 0 && on >= off
}

// silentUI is nobody at the computer: nothing is ever answered.
type silentUI struct{}

func (silentUI) Ask(_ wire.Question, wait time.Duration, gone <-chan struct{}) (wire.Choice, string) {
	select {
	case <-time.After(wait):
	case <-gone:
	}
	return wire.ChoiceNone, ""
}
func (silentUI) Status(string) {}
func (silentUI) Log(string)    {}

// notedServices is a service manager that only notes what it was asked.
type notedServices struct {
	mu    sync.Mutex
	asked []string
}

func (n *notedServices) note(what string) {
	n.mu.Lock()
	n.asked = append(n.asked, what)
	n.mu.Unlock()
}

func (n *notedServices) calls() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.asked)
}

func (n *notedServices) Uninstall() error   { n.note("Uninstall"); return nil }
func (n *notedServices) UninstallSelf()     { n.note("UninstallSelf") }
func (n *notedServices) KeepService() error { n.note("KeepService"); return nil }
func (n *notedServices) Restart() int       { n.note("Restart"); return 0 }
func (n *notedServices) UpdateTo(_, _, _ string) bool {
	n.note("UpdateTo")
	return false
}
func (n *notedServices) Elevate(_, _, _, adopt string) error {
	n.note("Elevate")
	os.Remove(adopt)
	return wire.FeatureUnavailable("elevation_unavailable", "Elevation", "not supported in smoke")
}
func (n *notedServices) Elevated(adopt, _ string) error {
	n.note("Elevated")
	os.Remove(adopt)
	return wire.Failed(wire.CodeNotInstalled, "Install", "smoke")
}

// relay carries the daemon's connections to the app server byte for byte, TLS
// and all, so cutting them is the network dropping under it.
type relay struct {
	listener net.Listener
	target   string
	mu       sync.Mutex
	conns    []net.Conn
	count    int
}

func newRelay(target string) (*relay, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	r := &relay{listener: listener, target: target}
	go r.accept()
	return r, nil
}

func (r *relay) address() string { return r.listener.Addr().String() }

func (r *relay) accept() {
	for {
		near, err := r.listener.Accept()
		if err != nil {
			return
		}
		far, err := net.DialTimeout("tcp", r.target, 10*time.Second)
		if err != nil {
			near.Close()
			continue
		}
		r.mu.Lock()
		r.conns = append(r.conns, near, far)
		r.count++
		r.mu.Unlock()
		go func() { io.Copy(far, near); far.Close(); near.Close() }()
		go func() { io.Copy(near, far); far.Close(); near.Close() }()
	}
}

func (r *relay) accepted() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}

func (r *relay) cut() {
	r.mu.Lock()
	conns := r.conns
	r.conns = nil
	r.mu.Unlock()
	for _, c := range conns {
		c.Close()
	}
}

func (r *relay) close() {
	r.listener.Close()
	r.cut()
}

// rdpThrough adds an RDP Jump Device carried by the run's daemon, at a port
// that answers and speaks no RDP, and opens its Screen: with no user it asks
// for one, and signed in it says the connection failed. The Jump Server is
// this process, so the Jump Device is 127.0.0.1.
func rdpThrough(acc *account, d *inProcess) error {
	p := acc.person
	if _, err := p.want(204, "PATCH", "/api/policies/"+d.policy, map[string]any{"jump_server": "allow",
		"person_screen_view": "allow", "person_screen_control": "allow"}); err != nil {
		return err
	}
	if err := p.refused(400, "protocol must be one of ssh, http, https or rdp.", "POST", "/api/devices",
		map[string]any{"name": "smoke-gopher", "jump_server_id": d.id, "address": "127.0.0.1", "protocol": "gopher"}); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	name := "smoke-rdp-" + lower(6)
	made, err := p.want(201, "POST", "/api/devices", map[string]any{"name": name, "jump_server_id": d.id,
		"address": "127.0.0.1", "protocol": "rdp"})
	if err != nil {
		return err
	}
	id := fmt.Sprint(made["id"])
	defer func() {
		p.do("DELETE", "/api/devices/"+id, nil)
	}()
	row := func() (map[string]any, error) {
		rows, err := p.list("/api/devices?q="+url.QueryEscape(name), "devices")
		if err != nil {
			return nil, err
		}
		if len(rows) != 1 {
			return nil, fmt.Errorf("%d rows named %s", len(rows), name)
		}
		return rows[0], nil
	}
	r, err := row()
	if err != nil {
		return err
	}
	conns, _ := r["connections"].([]any)
	if len(conns) != 1 {
		return fmt.Errorf("the RDP Jump Device reads %v", r)
	}
	conn, _ := conns[0].(map[string]any)
	if conn["protocol"] != "rdp" || conn["port"] != float64(3389) || conn["name"] != "RDP" {
		return fmt.Errorf("the RDP Jump Device reads %v", r)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if _, err := p.want(204, "PATCH", "/api/devices/"+id+"/connections/"+conn["id"].(string), map[string]any{"port": port}); err != nil {
		return err
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(time.Second) {
		if r, err = row(); err != nil {
			return err
		}
		if online(r) {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("not online 30s after its port answered")
		}
	}
	return p.openDevice(id, func(c *channel) error {
		_, err := c.request("screen.start", map[string]any{"width": 800, "height": 600}, 10*time.Second)
		var said replyError
		if !errors.As(err, &said) || said.reason != wire.CodeSignIn {
			return fmt.Errorf("the Screen with no user answered %v", err)
		}
		_, err = c.request("screen.start", map[string]any{"width": 800, "height": 600, "user": "smoke", "password": "not a password"}, 40*time.Second)
		if err == nil || !strings.HasPrefix(err.Error(), "RDP connection failed: ") {
			return fmt.Errorf("the Screen on a port that speaks no RDP answered %v", err)
		}
		return note(err.Error())
	})
}
