package main

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
)

// rdpJumpDevice is an RDP Jump Device carried by another lab Device, signing
// in to this Windows VM: the RDP client in the carrier's daemon draws the
// desktop, and its picture arrives on a channel like any Device's. The account
// is signed out afterwards, and the Jump Device and its Policy deleted.
func (x *target) rdpJumpDevice() {
	x.check("Jump Devices", "RDP: a Jump Device on another lab Device draws this desktop", []string{"device", "ssh", "rdp"}, func() error {
		carrier, carrierPolicy, err := x.carrier()
		if err != nil {
			return err
		}
		a, err := x.v.labAccountOf("vs-standard")
		if err != nil {
			return err
		}
		p := x.acc.person
		// The carrier carries Jump Devices only where its Policy lets it: on
		// for this check, put back as it was after.
		if rows, err := p.list("/api/policies?id="+url.QueryEscape(carrierPolicy), "policies"); err != nil {
			return err
		} else if len(rows) == 1 && rows[0]["jump_server"] != "allow" {
			was := rows[0]["jump_server"]
			if _, err := p.want(204, "PATCH", "/api/policies/"+carrierPolicy, map[string]any{"jump_server": "allow"}); err != nil {
				return err
			}
			defer p.do("PATCH", "/api/policies/"+carrierPolicy, map[string]any{"jump_server": was})
		}
		made, err := p.want(201, "POST", "/api/policies", map[string]any{"name": "smoke-rdp-" + lower(6),
			"person_connect": "allow", "person_screen_view": "allow", "person_screen_control": "allow"})
		if err != nil {
			return err
		}
		policy := fmt.Sprint(made["id"])
		defer p.do("DELETE", "/api/policies/"+policy, nil)
		name := "smoke-rdp-" + lower(6)
		added, err := p.do("POST", "/api/devices", map[string]any{"name": name, "jump_server_id": carrier,
			"address": x.v.Address, "protocol": "rdp", "policy_id": policy})
		if err != nil {
			return err
		}
		if added.status != 201 {
			return fmt.Errorf("POST /api/devices answered %d: %s", added.status, added.said())
		}
		id := fmt.Sprint(added.body["id"])
		defer p.do("DELETE", "/api/devices/"+id, nil)
		defer x.signOutRDP(a.Name)

		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(time.Second) {
			rows, err := p.list("/api/devices?id="+url.QueryEscape(id), "devices")
			if err != nil {
				return err
			}
			if len(rows) == 1 && online(rows[0]) {
				break
			}
			if time.Now().After(deadline) {
				return errors.New("the RDP Jump Device not online 30s after it was added")
			}
		}
		return p.openDevice(id, func(c *channel) error {
			start := map[string]any{"width": 1280, "height": 800,
				"user": a.Name, "password": secretOf(a.PasswordEnv)}
			// A new Jump Device has no host key kept: the first start is
			// refused with the key received, and trusting it lets the next in.
			_, err := c.request("screen.start", start, 60*time.Second)
			var r replyError
			if !errors.As(err, &r) || r.reason != wire.CodeHostKeyNew || r.received == "" {
				return fmt.Errorf("screen.start as %s, no host key trusted: want %s, got %v", a.Name, wire.CodeHostKeyNew, err)
			}
			start["host_key"] = r.received
			if _, err := c.request("screen.start", start, 60*time.Second); err != nil {
				return fmt.Errorf("screen.start as %s: %v", a.Name, err)
			}
			return c.picturedDesktop(90 * time.Second)
		})
	})
}

// picturedDesktop waits for a picture with something on it, asking for the
// next after each.
func (c *channel) picturedDesktop(wait time.Duration) error {
	var pictures int
	var last error
	err := c.until("a picture that is not blank", wait, func(f frame) (bool, error) {
		switch {
		case f.method == "screen.stopped":
			return true, fmt.Errorf("screen.stopped: %v", f.params["reason"])
		case f.kind == wire.FramePicture:
			pictures++
			shown, err := drawPicture(nil, f.body)
			if err != nil {
				last = err
			} else if !blank(shown) {
				return true, note(fmt.Sprintf("%dx%d after %d pictures", shown.Bounds().Dx(), shown.Bounds().Dy(), pictures))
			}
			c.send("screen.ask", map[string]any{"n": 1})
		}
		return false, nil
	})
	if err == nil && last != nil {
		return last
	}
	return err
}

// carrier is the Device of a Linux lab VM, online, to carry the Jump Device,
// and its Policy.
func (x *target) carrier() (string, string, error) {
	for _, v := range x.lab.VMs {
		if v.windows() || v.Hostname == "" {
			continue
		}
		rows, err := x.acc.person.list("/api/devices?session=false&limit=50&q="+url.QueryEscape(v.Hostname), "devices")
		if err != nil {
			return "", "", err
		}
		for _, r := range rows {
			if strings.EqualFold(fmt.Sprint(r["hostname"]), v.Hostname) && online(r) {
				return fmt.Sprint(r["id"]), fmt.Sprint(r["policy_id"]), nil
			}
		}
	}
	return "", "", skip("no Linux lab Device online to carry an RDP Jump Device")
}

// signOutRDP signs account out of the session the Jump Device left on the VM.
func (x *target) signOutRDP(account string) {
	if s, err := x.v.sessionOf(account, 5*time.Second); err == nil {
		x.v.ssh(fmt.Sprintf("logoff %d", s.id))
	}
}
