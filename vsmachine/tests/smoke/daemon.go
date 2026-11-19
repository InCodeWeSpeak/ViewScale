package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	daemon "github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/device"
)

// The real daemon against the app server, in this process: the device
// package itself, joined with a permanent code of the run's own, dialling
// through a relay the run can cut. It holds its key in a folder of the run's,
// asks nobody anything and has a service manager that only notes what it is
// asked, so nothing on this computer is installed, drawn or captured. That
// keeps it in the fast tier: no lab Device is reached.
//
// It connects; its Policy is the one it was joined with, and it says it
// holds it; a person's channel opens while Connect
// allows it, and a Policy narrowed to Connect off reaches it and refuses the
// next one; a socket cut under it is dialled again; and archived, it is closed
// with 4410, forgets its key and removes its service, and ends.
func daemonSuite(s *session) {
	const suite = "daemon"
	var d *realDaemon
	check(suite, "set up: a real daemon joins with a permanent code and runs", func() (err error) {
		d, err = startDaemon(s)
		return err
	})
	if d == nil {
		return
	}
	defer d.remove()

	check(suite, "it connects and holds the Policy it was joined with", func() error {
		return d.until(20*time.Second, "online and holding its Policy", func(row map[string]any) bool {
			return rowOnline(row) && row["compliant"] == float64(1)
		})
	})

	check(suite, "a person's channel opens while its Policy allows Connect", func() error {
		conn, _, err := openViewer(s.caller, d.id)
		if err != nil {
			return err
		}
		conn.Close(1000, "done")
		return nil
	})

	check(suite, "a Policy narrowed to Connect off reaches it, and the next channel is refused not_allowed", func() error {
		if _, err := s.want(204, "PATCH", "/api/policies/"+d.policy, map[string]any{"person_connect": "off"}); err != nil {
			return err
		}
		defer s.call("PATCH", "/api/policies/"+d.policy, map[string]any{"person_connect": "allow"})
		deadline := time.Now().Add(20 * time.Second)
		for {
			conn, _, err := openViewer(s.caller, d.id)
			if err != nil {
				if !strings.Contains(err.Error(), "("+string(wire.CodeNotAllowed)+")") {
					return fmt.Errorf("refused, but not by the Policy: %v", err)
				}
				return nil
			}
			conn.Close(1000, "done")
			if time.Now().After(deadline) {
				return errors.New("channels still opened twenty seconds after Connect was turned off")
			}
			time.Sleep(500 * time.Millisecond)
		}
	})

	check(suite, "a socket cut under it is dialled again", func() error {
		if _, err := s.want(204, "PATCH", "/api/policies/"+d.policy, map[string]any{"person_connect": "allow"}); err != nil {
			return err
		}
		before := d.relay.accepted()
		d.relay.cut()
		deadline := time.Now().Add(20 * time.Second)
		for d.relay.accepted() == before {
			if time.Now().After(deadline) {
				return errors.New("not dialled again within twenty seconds")
			}
			time.Sleep(200 * time.Millisecond)
		}
		if err := d.until(20*time.Second, "online again", rowOnline); err != nil {
			return err
		}
		conn, _, err := openViewer(s.caller, d.id)
		if err != nil {
			return fmt.Errorf("a channel after the redial: %v", err)
		}
		conn.Close(1000, "done")
		return nil
	})

	check(suite, "archived, it is closed with 4410, forgets its key, removes its service and ends", func() error {
		if _, err := s.want(204, "PATCH", "/api/devices/"+d.id, map[string]any{"archived": true}); err != nil {
			return err
		}
		select {
		case code := <-d.ended:
			d.stop = nil
			if code != 0 {
				return fmt.Errorf("ended %d", code)
			}
		case <-time.After(30 * time.Second):
			return errors.New("still running thirty seconds after it was archived")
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

// realDaemon is the daemon this run started, and what it made for it.
type realDaemon struct {
	s                *session
	id, policy, code string
	keys             store.Folder
	services         *notedServices
	relay            *relay
	ended            chan int
	stop             context.CancelFunc
}

func startDaemon(s *session) (*realDaemon, error) {
	segment, err := aSegment(s)
	if err != nil {
		return nil, err
	}
	d := &realDaemon{s: s, ended: make(chan int, 1)}
	made, err := s.want(201, "POST", "/api/policies", map[string]any{"name": "smoke-daemon-" + lower(6), "person_connect": "allow"})
	if err != nil {
		return nil, err
	}
	d.policy = fmt.Sprint(made["id"])
	code, err := s.want(201, "POST", "/api/join-codes", map[string]any{"label": "smoke-daemon", "kind": "permanent", "segment_id": segment, "policy_id": d.policy})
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
	joined, err := (caller{who: "the daemon"}).do("POST", "/api/daemon", map[string]any{
		"code": d.code, "publicKey": ident.SigningPublic(), "hostname": "smoke-daemon", "os": "windows",
		"osVersion": "smoke", "arch": "amd64", "vsmachineVersion": "0.0.0", "installed": true, "runAs": "user"})
	if err != nil {
		d.remove()
		return nil, err
	}
	if joined.status != 200 && joined.status != 201 {
		d.remove()
		return nil, fmt.Errorf("the join answered %d %q", joined.status, joined.said())
	}
	d.id = fmt.Sprint(joined.body["deviceId"])
	if d.id == "" || d.id == "<nil>" {
		d.remove()
		return nil, fmt.Errorf("the join answered no Device: %v", joined)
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
	target, err := url.Parse(*appServer)
	if err != nil {
		d.remove()
		return nil, err
	}
	if d.relay, err = newRelay(target.Host); err != nil {
		d.remove()
		return nil, err
	}
	d.services = &notedServices{}
	ctx, stop := context.WithCancel(context.Background())
	d.stop = stop
	go func() {
		d.ended <- daemon.RunDaemon(daemon.Config{
			Version: "smoke", Keys: d.keys, Held: &store.Config{DeviceID: d.id}, Seed: seed,
			AppServer: target.Scheme + "://" + d.relay.address(), Mode: daemon.Installed,
			UI: silentUI{}, Services: d.services, Context: ctx,
		})
	}()
	return d, nil
}

// until waits for the Device's row to be ok.
func (d *realDaemon) until(within time.Duration, what string, ok func(row map[string]any) bool) error {
	deadline := time.Now().Add(within)
	var last map[string]any
	for time.Now().Before(deadline) {
		if row, err := deviceRow(d.s, d.id); err == nil {
			last = row
			if ok(row) {
				return nil
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("not %s within %v: online_since %v, offline_since %v, compliant %v, policy_hash %v",
		what, within, last["online_since"], last["offline_since"], last["compliant"], last["policy_hash"])
}

// remove stops the daemon and deletes what the run made for it.
func (d *realDaemon) remove() {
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
	if d.id != "" {
		sql(fmt.Sprintf("DELETE FROM audit WHERE device_id=%s;\nDELETE FROM devices WHERE id=%s", quote(d.id), quote(d.id)))
	}
	if d.code != "" {
		sql("DELETE FROM join_codes WHERE code=" + d.code)
	}
	if d.policy != "" {
		sql("DELETE FROM policies WHERE id=" + quote(d.policy))
	}
	if d.keys.Dir != "" {
		os.RemoveAll(d.keys.Dir)
	}
}

// rowOnline is a row saying its Device is connected now.
func rowOnline(row map[string]any) bool {
	on, _ := row["online_since"].(float64)
	off, _ := row["offline_since"].(float64)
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

// notedServices is a service manager that does nothing but note what it was
// asked.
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
// and all, so cutting them is a network dropping under it.
type relay struct {
	listener net.Listener
	target   string

	mu    sync.Mutex
	conns []net.Conn
	count int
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

// accepted is how many connections the relay has carried.
func (r *relay) accepted() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}

// cut drops every connection the relay carries.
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
