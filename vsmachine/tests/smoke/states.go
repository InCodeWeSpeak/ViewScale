package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"strconv"
	"strings"
	"time"
)

// ---- the console in its other states ----

// Each check here puts the VM's console in a state -- locked, signed out,
// another size -- from the computer's side, watches the install's screen
// through ViewScale, and puts the console back as it was, pass or fail.

// input sends pointer and keyboard events on a channel whose screen is on.
func (c *channel) input(events ...map[string]any) error {
	raw, _ := json.Marshal(events)
	return c.send("channel.input", map[string]any{"events": json.RawMessage(raw)})
}

// ---- Linux: the seat's GNOME session ----

// seatUser is the account signed in on seat0 and its uid, or "" when the
// greeter is up.
func (x *target) seatUser() (session, user string, uid int, err error) {
	out, err := x.v.ssh(`s=$(loginctl show-seat seat0 -p ActiveSession --value); [ -n "$s" ] && loginctl show-session "$s" -p Id -p Name -p User -p Class`)
	said := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			said[k] = v
		}
	}
	if said["Id"] == "" {
		return "", "", 0, err
	}
	if said["Class"] != "user" {
		return said["Id"], "", 0, nil
	}
	uid, _ = strconv.Atoi(said["User"])
	return said["Id"], said["Name"], uid, nil
}

// asSeat runs a command as the seat's user, on their session bus.
func (x *target) asSeat(command string) (string, error) {
	_, user, uid, err := x.seatUser()
	if err != nil || user == "" {
		return "", fmt.Errorf("nobody is signed in on the seat: %v", err)
	}
	return x.v.ssh(fmt.Sprintf("sudo -n -u %s env XDG_RUNTIME_DIR=/run/user/%d DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/%d/bus %s", user, uid, uid, command))
}

// mutterMode sets the seat's monitor to a mode of that size for now, or with
// "show" says the size it is at. GNOME on Wayland takes it from Mutter alone.
const mutterMode = `python3 - "$0" <<'PY'
import sys, gi
gi.require_version("Gio", "2.0")
from gi.repository import Gio, GLib
p = Gio.DBusProxy.new_sync(Gio.bus_get_sync(Gio.BusType.SESSION, None), 0, None, "org.gnome.Mutter.DisplayConfig",
    "/org/gnome/Mutter/DisplayConfig", "org.gnome.Mutter.DisplayConfig", None)
serial, monitors, logical, props = p.call_sync("GetCurrentState", None, 0, -1, None).unpack()
connector, modes = monitors[0][0][0], monitors[0][1]
current = next(m for m in modes if m[6].get("is-current"))
if sys.argv[1] == "show":
    print("%dx%d" % (current[1], current[2])); sys.exit()
target = next(m for m in modes if "%dx%d" % (m[1], m[2]) == sys.argv[1])
lm = logical[0]
config = [(lm[0], lm[1], 1.0, lm[3], True, [(connector, target[0], {})])]
p.call_sync("ApplyMonitorsConfig", GLib.Variant("(uua(iiduba(ssa{sv}))a{sv})", (serial, 1, config, {})), 0, -1, None)
print("%dx%d" % (target[1], target[2]))
PY`

// ---- Windows: the console session ----

// changeDisplay is a desk script setting the console's resolution.
func changeDisplay(w, h int) string {
	return fmt.Sprintf(`Add-Type -TypeDefinition @'
using System; using System.Runtime.InteropServices;
public static class SmokeDisplay {
  [StructLayout(LayoutKind.Sequential, CharSet=CharSet.Unicode)]
  public struct DEVMODE {
    [MarshalAs(UnmanagedType.ByValTStr, SizeConst=32)] public string dmDeviceName;
    public short dmSpecVersion, dmDriverVersion, dmSize, dmDriverExtra; public int dmFields;
    public int dmPositionX, dmPositionY, dmDisplayOrientation, dmDisplayFixedOutput;
    public short dmColor, dmDuplex, dmYResolution, dmTTOption, dmCollate;
    [MarshalAs(UnmanagedType.ByValTStr, SizeConst=32)] public string dmFormName;
    public short dmLogPixels; public int dmBitsPerPel, dmPelsWidth, dmPelsHeight, dmDisplayFlags, dmDisplayFrequency;
    public int dmICMMethod, dmICMIntent, dmMediaType, dmDitherType, dmReserved1, dmReserved2, dmPanningWidth, dmPanningHeight;
  }
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern bool EnumDisplaySettings(string d, int n, ref DEVMODE m);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int ChangeDisplaySettings(ref DEVMODE m, int f);
  public static int Set(int w, int h) {
    var m = new DEVMODE(); m.dmSize = (short)Marshal.SizeOf(typeof(DEVMODE));
    EnumDisplaySettings(null, -1, ref m);
    m.dmPelsWidth = w; m.dmPelsHeight = h; m.dmFields = 0x80000 | 0x100000;
    return ChangeDisplaySettings(ref m, 0);
  }
}
'@
"CHANGED " + [SmokeDisplay]::Set(%d, %d)`, w, h)
}

// winUnlock signs the console's account back in at the lock or sign-in
// screen through the install's own screen, as a person at the keyboard
// would: Ctrl+Alt+Delete, the password, Enter. The password is the lab
// account's, from the env file.
func (x *target) winUnlock() error {
	account := x.v.SSHUser
	a, err := x.v.labAccountOf(account)
	if err != nil {
		return err
	}
	return x.open(func(c *channel) error {
		if _, _, err := c.screen(1, 20*time.Second); err != nil {
			return err
		}
		if err := c.input(map[string]any{"type": "key", "key": "ctrl+alt+delete"}); err != nil {
			return err
		}
		time.Sleep(4 * time.Second)
		if err := c.input(map[string]any{"type": "type", "text": secretOf(a.PasswordEnv)}, map[string]any{"type": "key", "key": "enter"}); err != nil {
			return err
		}
		if _, err := x.v.sessionOf(account, 60*time.Second); err != nil {
			return err
		}
		for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(2 * time.Second) {
			if !x.winLocked() {
				return nil
			}
			if time.Now().After(deadline) {
				return errors.New("still at the lock screen 60s after the password was typed")
			}
		}
	})
}

// winLocked is whether a lock or sign-in screen is up: LogonUI runs while
// one is, and only then.
func (x *target) winLocked() bool {
	out, _ := x.v.powershell(`@(Get-Process LogonUI -ErrorAction SilentlyContinue).Count`)
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	return n > 0
}

// consoleBack puts the console's account back on the desktop: signed in,
// unlocked, desktop up.
func (x *target) consoleBack() error {
	if x.v.windows() {
		if s, err := x.v.sessionOf(x.v.SSHUser, time.Second); err == nil && !x.winLocked() {
			return x.v.desktopUp(s.id, 30*time.Second)
		}
		return x.winUnlock()
	}
	if _, user, _, _ := x.seatUser(); user != "" {
		if _, err := x.v.ssh(`s=$(loginctl show-seat seat0 -p ActiveSession --value); sudo -n loginctl unlock-session "$s"`); err != nil {
			return err
		}
		return x.screenBack()
	}
	// GDM signs its automatic login in again when it starts.
	if _, err := x.v.ssh("sudo -n systemctl restart gdm3 || sudo -n systemctl restart gdm"); err != nil {
		return err
	}
	for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(3 * time.Second) {
		if _, user, _, _ := x.seatUser(); user != "" {
			return x.screenBack()
		}
		if time.Now().After(deadline) {
			return errors.New("nobody signed in on the seat 90s after GDM restarted")
		}
	}
}

// screenBack waits until the install's screen sends a picture again, as it
// does once the desktop it follows is back.
func (x *target) screenBack() error {
	var err error
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Second) {
		err = x.open(func(c *channel) error {
			s, _, err := c.screen(1, 15*time.Second)
			if err == nil && blank(s) {
				err = errors.New("blank")
			}
			return err
		})
		if err == nil {
			return nil
		}
	}
	return fmt.Errorf("the install's screen did not come back within 90s: %v", err)
}

func (x *target) consoleStates() {
	const group = "Screen"
	desk := []string{"device", "desktop", "ssh"}
	gnome := !x.v.windows() && x.v.has("gnome")
	// view is what each check needs first: the Policy's leave to watch, and a
	// screen that sends pictures, so one check's failure is not the next's.
	view := func() error {
		if err := x.allowed("person_screen_view"); err != nil {
			return err
		}
		if err := x.screenBack(); err != nil {
			return fmt.Errorf("before the check: %v", err)
		}
		return nil
	}

	// before is the desktop as the install shows it now.
	before := func(c *channel) (*image.RGBA, error) {
		s, _, err := c.screen(3, 30*time.Second)
		if err == nil && blank(s) {
			err = errors.New("the desktop is blank before the check")
		}
		return s, err
	}

	x.check(group, "a resolution change is sent at the new size", desk, func() error {
		if err := view(); err != nil {
			return err
		}
		if !x.v.windows() && !gnome {
			return skip("lab: no way to change this desktop's resolution")
		}
		return x.open(func(c *channel) error {
			s, err := before(c)
			if err != nil {
				return err
			}
			w, h := s.Bounds().Dx(), s.Bounds().Dy()
			nw, nh := 1024, 768
			if w == nw && h == nh {
				nw, nh = 1280, 800
			}
			set := func(w, h int) error {
				var out string
				var err error
				if x.v.windows() {
					out, err = x.v.inSession(x.v.SSHUser, changeDisplay(w, h), 60*time.Second)
					if err == nil && !strings.Contains(out, "CHANGED 0") {
						err = fmt.Errorf("ChangeDisplaySettings answered %q", out)
					}
				} else {
					out, err = x.asSeat(fmt.Sprintf("sh -c %s %dx%d", shQuote(mutterMode), w, h))
					if err == nil && strings.TrimSpace(out) != fmt.Sprintf("%dx%d", w, h) {
						err = fmt.Errorf("Mutter set %q", out)
					}
				}
				return err
			}
			if err := set(nw, nh); err != nil {
				return err
			}
			defer set(w, h)
			if _, err := c.watch(30*time.Second, sized(nw, nh)); err != nil {
				return fmt.Errorf("no %dx%d picture after the change from %dx%d: %v", nw, nh, w, h, err)
			}
			if err := set(w, h); err != nil {
				return err
			}
			if _, err := c.watch(30*time.Second, sized(w, h)); err != nil {
				return fmt.Errorf("no %dx%d picture after the change back: %v", w, h, err)
			}
			return note(fmt.Sprintf("%dx%d, %dx%d, back", w, h, nw, nh))
		})
	})

	x.check(group, "the lock screen", desk, func() error {
		if err := view(); err != nil {
			return err
		}
		if !x.v.windows() && !gnome {
			return skip("lab: no way to lock this desktop")
		}
		defer x.consoleBack()
		return x.open(func(c *channel) error {
			s, err := before(c)
			if err != nil {
				return err
			}
			if x.v.windows() {
				_, err = x.v.inSession(x.v.SSHUser, `rundll32.exe user32.dll,LockWorkStation`, 30*time.Second)
			} else {
				_, err = x.v.ssh(`s=$(loginctl show-seat seat0 -p ActiveSession --value); sudo -n loginctl lock-session "$s"`)
			}
			if err != nil {
				return err
			}
			if _, err := c.watch(45*time.Second, differs(s, 0.2)); err != nil {
				return fmt.Errorf("no picture of the lock screen: %v", err)
			}
			if x.v.windows() && !x.winLocked() {
				return errors.New("the picture changed, but the console is not locked")
			}
			return nil
		})
	})

	// Signing the console's account out, then in again: the screen the open
	// channel shows as it goes, the sign-in screen on a channel opened there,
	// and the clipboard there.
	type signedOut struct{ name, group string }
	steps := []signedOut{
		{"after logout", group},
		{"the login screen", group},
		{"at the login screen", "Clipboard"},
	}
	var why error
	switch {
	case !x.v.Desktop:
		why = skip("headless")
	case !x.v.windows() && !gnome:
		why = skip("lab: no way to sign this desktop out and in again")
	default:
		if why = x.needs(desk...); why == nil {
			why = view()
		}
	}
	if why != nil {
		for _, s := range steps {
			x.t.check(s.group, s.name, func() error { return why })
		}
	} else {
		x.signOutAndIn(steps[0].name, steps[1].name, steps[2].name)
	}

	if x.v.windows() {
		x.check(group, "fast user switching", desk, func() error {
			if err := view(); err != nil {
				return err
			}
			s, err := x.v.sessionOf(x.v.SSHUser, 5*time.Second)
			if err != nil {
				return err
			}
			defer x.consoleBack()
			return x.open(func(c *channel) error {
				shot, err := before(c)
				if err != nil {
					return err
				}
				// Disconnected, not signed out: the session goes on behind the
				// sign-in screen, as Switch user leaves it.
				if _, err := x.v.ssh(fmt.Sprintf("tsdiscon %d", s.id)); err != nil {
					return err
				}
				if _, err := c.watch(45*time.Second, differs(shot, 0.2)); err != nil {
					return fmt.Errorf("no picture of the sign-in screen after the switch: %v", err)
				}
				if err := x.winUnlock(); err != nil {
					return fmt.Errorf("signing back in to the session left running: %v", err)
				}
				back, err := x.v.sessionOf(x.v.SSHUser, 30*time.Second)
				if err != nil {
					return err
				}
				if back.id != s.id {
					return fmt.Errorf("signed back in to session %d, not the one left running, %d", back.id, s.id)
				}
				if _, err := c.watch(45*time.Second, func(p *image.RGBA) bool { return !blank(p) && changed(shot, p) < 0.5 }); err != nil {
					return fmt.Errorf("the desktop did not come back on the screen: %v", err)
				}
				return nil
			})
		})
		x.check("Clipboard", "during a UAC prompt", append(desk, "uac"), func() error {
			if err := x.allowed("person_screen_control"); err != nil {
				return err
			}
			defer x.consoleBack()
			return x.open(func(c *channel) error {
				shot, err := before(c)
				if err != nil {
					return err
				}
				if _, err := x.v.inSession(x.v.SSHUser, `Start-Process cmd.exe -ArgumentList '/c exit' -Verb RunAs`, 5*time.Second); err != nil &&
					!strings.Contains(err.Error(), "did not run") {
					return err
				}
				secure := false
				if _, err := c.watch(45*time.Second, func(p *image.RGBA) bool { secure = changed(shot, p) > 0.2; return secure }); err != nil {
					return fmt.Errorf("no picture of the UAC prompt: %v", err)
				}
				mark := "smoke" + lower(6)
				got, err := c.request("channel.clipboard", map[string]any{"text": mark}, 20*time.Second)
				// Answered, the prompt is let go: Escape is No.
				c.input(map[string]any{"type": "key", "key": "ctrl+a"}, map[string]any{"type": "key", "key": "backspace"}, map[string]any{"type": "key", "key": "escape"})
				if err != nil {
					return fmt.Errorf("channel.clipboard on the UAC prompt: %v", err)
				}
				if got["typed"] != true {
					return fmt.Errorf("channel.clipboard on the UAC prompt answered %v, wanted typed", got)
				}
				return nil
			})
		})
	}
}

// signOutAndIn signs the console's account out and back in, checking the
// screen on the way.
func (x *target) signOutAndIn(afterLogout, loginScreen, clipboard string) {
	signedOut := false
	var desktop *image.RGBA
	x.t.check("Screen", afterLogout, func() error {
		return x.open(func(c *channel) error {
			s, _, err := c.screen(3, 30*time.Second)
			if err != nil {
				return err
			}
			desktop = s
			if x.v.windows() {
				w, err := x.v.sessionOf(x.v.SSHUser, 5*time.Second)
				if err != nil {
					return err
				}
				_, err = x.v.ssh(fmt.Sprintf("logoff %d", w.id))
			} else {
				_, err = x.v.ssh(`s=$(loginctl show-seat seat0 -p ActiveSession --value); sudo -n loginctl terminate-session "$s"`)
			}
			if err != nil {
				return err
			}
			signedOut = true
			if _, err := c.watch(60*time.Second, differs(desktop, 0.2)); err != nil {
				return fmt.Errorf("no picture of the sign-in screen on the channel open across the logout: %v", err)
			}
			return nil
		})
	})
	x.t.check("Screen", loginScreen, func() error {
		if !signedOut {
			return skip("the console was not signed out")
		}
		// The sign-in screen takes a moment to come up after a logout.
		time.Sleep(5 * time.Second)
		return x.open(func(c *channel) error {
			s, err := c.watch(45*time.Second, differs(desktop, 0.2))
			if err != nil {
				return err
			}
			return note(fmt.Sprintf("%dx%d", s.Bounds().Dx(), s.Bounds().Dy()))
		})
	})
	x.t.check("Clipboard", clipboard, func() error {
		if !signedOut {
			return skip("the console was not signed out")
		}
		if err := x.allowed("person_screen_control"); err != nil {
			return err
		}
		return x.open(func(c *channel) error {
			if _, _, err := c.screen(1, 20*time.Second); err != nil {
				return err
			}
			mark := "smoke" + lower(6)
			got, err := c.request("channel.clipboard", map[string]any{"text": mark}, 20*time.Second)
			if err != nil {
				return fmt.Errorf("writing: %v", err)
			}
			if got["typed"] == true {
				// Typed into the field that had the keyboard: take it out again.
				c.input(map[string]any{"type": "key", "key": "ctrl+a"}, map[string]any{"type": "key", "key": "backspace"})
				return note("typed: the sign-in screen takes no paste")
			}
			if got["written"] != true {
				return fmt.Errorf("writing answered %v", got)
			}
			read, err := c.request("channel.clipboard", map[string]any{}, 20*time.Second)
			if err != nil {
				return fmt.Errorf("reading back: %v", err)
			}
			if read["text"] != mark {
				return fmt.Errorf("read back %q, wrote %q", read["text"], mark)
			}
			return nil
		})
	})
	if signedOut {
		x.t.check("Screen", "the console's account signs in again", func() error {
			if err := x.consoleBack(); err != nil {
				return err
			}
			return x.open(func(c *channel) error {
				if _, err := c.watch(60*time.Second, func(p *image.RGBA) bool { return !blank(p) }); err != nil {
					return err
				}
				return nil
			})
		})
	}
}

// shQuote is a shell word.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
