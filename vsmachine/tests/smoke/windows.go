package main

import (
	"errors"
	"fmt"
	"image"
	"strings"
	"time"
)

// ---- Which screen, and Elevation, on Windows ----

// Two RDP sessions are opened beside the console, each at a size of its own,
// so a picture's size says which session it is of: the console is whatever it
// is, the standard account's session 1024x768, the second administrator's
// 1152x864.

const (
	rdpW, rdpH   = 1024, 768
	rdp2W, rdp2H = 1152, 864
)

// shows waits for a picture of this size, not blank, on a Device.
func (x *target) shows(device string, w, h int) error {
	return x.acc.person.openDevice(device, func(c *channel) error {
		s, err := c.watch(45*time.Second, func(p *image.RGBA) bool { return sized(w, h)(p) && !blank(p) })
		if err != nil {
			got := "none"
			if s != nil {
				got = fmt.Sprintf("%dx%d", s.Bounds().Dx(), s.Bounds().Dy())
			}
			return fmt.Errorf("no %dx%d picture (last %s): %v", w, h, got, err)
		}
		return nil
	})
}

// consoleSize is the install's picture size now.
func (x *target) consoleSize() (int, int, error) {
	var w, h int
	err := x.open(func(c *channel) error {
		s, _, err := c.screen(1, 20*time.Second)
		if err == nil {
			w, h = s.Bounds().Dx(), s.Bounds().Dy()
		}
		return err
	})
	return w, h, err
}

func (x *target) windowsScreens() {
	const group = "Which screen"
	names := []string{
		"a temporary session started inside RDP shows that RDP session",
		"two RDP users at once: each temporary session shows its own",
		"an install shows the console whoever is signed in over RDP",
		"console locked while RDP is active: the install shows the lock screen",
		"an elevated session stays in its RDP session, then follows the console",
	}
	elevation := []string{
		"from a standard user (UAC)",
		"an elevated session survives a reboot",
		"an elevated session ends cleanly and leaves nothing",
	}
	x.check(group, "an account signs in over RDP from this computer's own client", []string{"rdp", "ssh"}, func() error {
		r, err := openRDP(x.v, "vs-standard", rdpW, rdpH)
		if err != nil {
			return err
		}
		defer r.close()
		return note(fmt.Sprintf("vs-standard in session %d", r.session))
	})
	skipAll := func(why string) {
		x.t.skipAll(group, why, names...)
		x.t.skipAll("Elevation", why, elevation...)
	}
	if err := x.needs("device", "rdp", "ssh"); err != nil {
		skipAll(err.Error())
		return
	}
	if err := x.allowed("person_screen_view"); err != nil {
		skipAll(err.Error())
		return
	}
	if why := x.v.quarantined(x.id); why != "" {
		x.t.check(group, names[0], func() error { return errors.New(why) })
		x.t.skipAll(group, "Microsoft Defender takes vsmachine away", names[1:]...)
		x.t.skipAll("Elevation", "Microsoft Defender takes vsmachine away", elevation...)
		return
	}
	cw, ch, err := x.consoleSize()
	if err != nil {
		skipAll("the install's screen: " + err.Error())
		return
	}
	defer x.v.endTasks()

	var standard, second *rdp
	var ts, t2 *temp
	defer func() {
		for _, t := range []*temp{ts, t2} {
			if t != nil {
				t.end()
			}
		}
		for _, r := range []*rdp{standard, second} {
			if r != nil {
				r.close()
			}
		}
	}()
	policy := fmt.Sprint(x.row["policy_id"])
	x.t.check(group, names[0], func() error {
		var err error
		if standard, err = openRDP(x.v, "vs-standard", rdpW, rdpH); err != nil {
			return err
		}
		if ts, err = x.startTemp("vs-standard", policy); err != nil {
			return err
		}
		return x.shows(ts.id, rdpW, rdpH)
	})
	x.t.check(group, names[1], func() (err error) {
		if ts == nil {
			return skip("no temporary session in the first RDP session")
		}
		// Two sessions are all a VM without the Session Host role takes, and
		// the console's is one: it is signed out for this check, and back in
		// after it once vs-admin2's is gone.
		if !x.v.sessionHost() {
			if c, err := x.v.sessionOf(x.v.SSHUser, 5*time.Second); err == nil {
				if _, err := x.v.ssh(fmt.Sprintf("logoff %d", c.id)); err != nil {
					return err
				}
			}
			defer func() {
				if second != nil {
					second.close()
					second = nil
				}
				x.putBack(&err)
			}()
		}
		if second, err = openRDP(x.v, "vs-admin2", rdp2W, rdp2H); err != nil {
			return err
		}
		if t2, err = x.startTemp("vs-admin2", policy); err != nil {
			return err
		}
		if err := x.shows(t2.id, rdp2W, rdp2H); err != nil {
			return fmt.Errorf("vs-admin2's session: %v", err)
		}
		if err := x.shows(ts.id, rdpW, rdpH); err != nil {
			return fmt.Errorf("vs-standard's session, with vs-admin2's open too: %v", err)
		}
		return nil
	})
	x.t.check(group, names[2], func() error {
		if standard == nil {
			return skip("no RDP session")
		}
		return x.shows(x.id, cw, ch)
	})
	x.t.check(group, names[3], func() (err error) {
		if standard == nil {
			return skip("no RDP session")
		}
		defer x.putBack(&err)
		return x.open(func(c *channel) error {
			shot, _, err := c.screen(2, 20*time.Second)
			if err != nil {
				return err
			}
			if _, err := x.v.inSession(x.v.SSHUser, `rundll32.exe user32.dll,LockWorkStation`, 30*time.Second); err != nil {
				return err
			}
			if _, err := c.watch(45*time.Second, func(p *image.RGBA) bool { return sized(cw, ch)(p) && differs(shot, 0.2)(p) }); err != nil {
				return fmt.Errorf("no picture of the console's lock screen: %v", err)
			}
			if !x.winLocked() {
				return errors.New("the picture changed, but the console is not locked")
			}
			return nil
		})
	})

	// Elevated from the standard account's RDP session, with an
	// administrator's name and password, as a person at the Connect page
	// gives them.
	elevated := false
	x.t.check("Elevation", elevation[0], func() error {
		if ts == nil {
			return skip("no temporary session in an RDP session")
		}
		if err := x.allowed("person_elevate"); err != nil {
			return err
		}
		a, err := x.v.labAccountOf(x.v.SSHUser)
		if err != nil {
			return err
		}
		// The session hands its Device to the service as it is elevated, and
		// the channel closes under the answer: the service coming up is what
		// says it was.
		var answered error
		err = ts.open(func(c *channel) error {
			got, err := c.request("elevation.create", map[string]any{"mode": "credentials", "username": a.Name, "password": secretOf(a.PasswordEnv)}, 90*time.Second)
			if err != nil && strings.HasPrefix(err.Error(), "closed") {
				answered = err
				return nil
			}
			if err != nil {
				return err
			}
			if got["active"] != true {
				return fmt.Errorf("elevation.create answered %v", got)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if err := x.onlineWithin(ts.id, 2*time.Minute); err != nil {
			return err
		}
		if state, err := x.serviceState(ts.id); err != nil || state != "running" {
			return fmt.Errorf("the elevated session's service vsmachine-%s is %q: %v", ts.id, state, err)
		}
		elevated = true
		err = ts.open(func(c *channel) error {
			out, err := c.run("whoami", 60*time.Second)
			if err != nil {
				return err
			}
			if !strings.Contains(strings.ToLower(out), "system") {
				return fmt.Errorf("whoami in the elevated session printed %q", out)
			}
			return nil
		})
		if err == nil && answered != nil {
			return note(fmt.Sprintf("elevated, but elevation.create's answer was lost: %v", answered))
		}
		return err
	})
	x.t.check(group, names[4], func() error {
		if !elevated {
			return skip("no elevated session")
		}
		if err := x.shows(ts.id, rdpW, rdpH); err != nil {
			return fmt.Errorf("in its RDP session: %v", err)
		}
		standard.close()
		if err := x.shows(ts.id, cw, ch); err != nil {
			return fmt.Errorf("once its RDP session ended: %v", err)
		}
		return nil
	})
	x.t.check("Elevation", elevation[1], func() error {
		if !elevated {
			return skip("no elevated session")
		}
		x.v.ssh("shutdown /r /t 0")
		if err := x.sshBack(10 * time.Minute); err != nil {
			return err
		}
		if err := x.onlineWithin(x.id, 5*time.Minute); err != nil {
			return err
		}
		x.refresh()
		if err := x.onlineWithin(ts.id, 5*time.Minute); err != nil {
			x.consoleBack()
			return fmt.Errorf("the elevated session after the reboot: %v", err)
		}
		return x.consoleBack()
	})
	x.t.check("Elevation", elevation[2], func() error {
		if !elevated {
			return skip("no elevated session")
		}
		if err := ts.open(func(c *channel) error {
			_, err := c.request("elevation.delete", map[string]any{}, 20*time.Second)
			return err
		}); err != nil {
			return err
		}
		for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(3 * time.Second) {
			state, err := x.serviceState(ts.id)
			program, data, err2 := x.leftOf(ts.id)
			if err == nil && err2 == nil && state == "" && !program && (len(data) == 0 || len(data) == 1 && data[0] == "audit.log") {
				ts.id = ""
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("2m after elevation.delete: service %q, program folder %v, data %v", state, program, data)
			}
		}
	})
}
