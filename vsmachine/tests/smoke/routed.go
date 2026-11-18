package main

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

)

var (
	routeTo  = flag.String("route", "", "an SSH server the Devices in -devices reach, user@address:port, signed in to with -ssh-key")
	routeWeb = flag.String("route-web", "", "a web page the Devices in -devices reach, address:port")
)

// routedSuite is a real SSH session through a real Device: an Appliance added
// and connected to as a person would, and what comes back read off the channel.
func routedSuite(s *session) {
	const suite = "routed"
	if *routeTo == "" && *routeWeb == "" {
		check(suite, "a session through a Device", func() error { return skip("no -route or -route-web") })
		return
	}
	list, err := labDevices(s)
	if err != nil {
		check(suite, "list the Devices", func() error { return err })
		return
	}
	for _, n := range list {
		if !n.Online {
			continue
		}
		if *routeTo != "" {
			check(suite, n.Name+": SSH through it, and nothing else of it", func() error { return routedSession(s, n) })
		}
		if *routeWeb != "" {
			check(suite, n.Name+": a page through it, as pictures", func() error { return routedPage(s, n) })
		}
		return
	}
	check(suite, "a session through a Device", func() error { return skip("none online") })
}

func routedSession(s *session, n device) error {
	user, where, ok := strings.Cut(*routeTo, "@")
	if !ok {
		return errors.New("-route is user@address:port")
	}
	address, portText, err := net.SplitHostPort(where)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return err
	}
	keyPath := *sshKey
	if rest, home := strings.CutPrefix(keyPath, "~/"); home {
		dir, _ := os.UserHomeDir()
		keyPath = filepath.Join(dir, rest)
	}
	key, err := os.ReadFile(keyPath)
	if err != nil {
		return err
	}

	row, err := deviceRow(s, n.ID)
	if err != nil {
		return err
	}
	carrying := fmt.Sprint(row["policy_id"])
	restore, err := carryRoutes(s, carrying)
	if err != nil {
		return err
	}
	defer restore()
	made, err := s.want(201, "POST", "/api/policies", map[string]any{"name": "smoke routed " + lower(6), "person_connect": "allow", "person_commands": "allow"})
	if err != nil {
		return err
	}
	policy := fmt.Sprint(made["id"])
	defer s.call("DELETE", "/api/policies/"+policy, nil)
	name := "smoke-routed-" + lower(6)
	added, err := s.want(201, "POST", "/api/devices", map[string]any{
		"name": name, "route_id": n.ID, "address": address, "port": port, "protocol": "ssh"})
	if err != nil {
		return err
	}
	id := fmt.Sprint(added["id"])
	defer func() {
		s.call("PATCH", "/api/devices/"+id, map[string]any{"archived": true})
		s.call("DELETE", "/api/devices/"+id, map[string]any{"confirm": name})
	}()
	if _, err := s.want(204, "PATCH", "/api/devices/"+id, map[string]any{"policy_id": policy}); err != nil {
		return err
	}

	// Online is the carrying Device finding the port open, once it holds the
	// Route Appliances just written, which is pushed to it at once.
	for deadline := time.Now().Add(150 * time.Second); ; time.Sleep(time.Second) {
		row, err := deviceRow(s, id)
		if err != nil {
			return err
		}
		if on, _ := row["online_since"].(float64); on > 0 {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("never came online")
		}
	}

	return s.channel(device{ID: id}, func(c *channel) error {
		// Nothing asked of the carrying Device is let through on this channel:
		// each is answered as no such method.
		refused := map[int64]string{}
		for _, method := range []string{"chat.say", "files.list", "screen.start"} {
			id, err := c.call(method, map[string]any{"command": "whoami", "run_id": "smoke", "path": ""})
			if err != nil {
				return err
			}
			refused[id] = method
		}
		if err := c.routeOpen(map[string]any{"user": user, "key": string(key), "cols": 80, "rows": 24}, 20*time.Second, refused); err != nil {
			return err
		}
		if err := c.lanes.Bulk(wire.SessionFrame([]byte("whoami\r"))); err != nil {
			return err
		}
		var got strings.Builder
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
			f, err := c.read(time.Until(deadline))
			if err != nil {
				return fmt.Errorf("%v, after %q", err, got.String())
			}
			switch {
			case f.kind == wire.FrameSession:
				got.Write(f.body)
				if strings.Contains(strings.ToLower(got.String()), strings.ToLower(user)) {
					// Leaving signs nobody out: the login stays for whoever comes next.
					return c.send("session.leave", nil)
				}
			case strings.HasPrefix(f.Method, "files.") || strings.HasPrefix(f.Method, "screen."):
				return fmt.Errorf("the carrying Device answered %s", f.Method)
			}
		}
		return fmt.Errorf("whoami never answered: %q", got.String())
	})
}

// routeOpen asks for the connection and waits for it to open. Each call in
// refused, made before it, has to have been answered as no such method by
// then: the carrying Device let none of its own through.
func (c *channel) routeOpen(params map[string]any, wait time.Duration, refused map[int64]string) error {
	id, err := c.call("session.open", params)
	if err != nil {
		return err
	}
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); {
		f, err := c.read(time.Until(deadline))
		if err != nil {
			return err
		}
		if f.Method == "channel.close" {
			return fmt.Errorf("closed: %v", f.Params["reason"])
		}
		if strings.HasPrefix(f.Method, "files.") || strings.HasPrefix(f.Method, "screen.") {
			return fmt.Errorf("the carrying Device answered %s", f.Method)
		}
		if !f.reply {
			continue
		}
		if method, ok := refused[f.id]; ok {
			if f.errCode != wire.CodeNoMethod {
				return fmt.Errorf("the carrying Device answered %s: %v %v", method, f.Params, f.failed())
			}
			delete(refused, f.id)
			continue
		}
		if f.id != id {
			continue
		}
		if err := f.failed(); err != nil {
			return fmt.Errorf("refused: %v", err)
		}
		for _, method := range refused {
			return fmt.Errorf("%s was not answered as no such method", method)
		}
		return nil
	}
	return errNothingArrived
}

// routedPage is a real page through a real Device, on the Screen: it starts,
// it is seen, and what is done on it, as a desktop is driven, changes the
// picture.
func routedPage(s *session, n device) error {
	address, portText, err := net.SplitHostPort(*routeWeb)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return err
	}
	row, err := deviceRow(s, n.ID)
	if err != nil {
		return err
	}
	carrying := fmt.Sprint(row["policy_id"])
	restore, err := carryRoutes(s, carrying)
	if err != nil {
		return err
	}
	defer restore()
	made, err := s.want(201, "POST", "/api/policies", map[string]any{"name": "smoke routed " + lower(6),
		"person_connect": "allow", "person_screen_view": "allow", "person_screen_control": "allow"})
	if err != nil {
		return err
	}
	policy := fmt.Sprint(made["id"])
	defer s.call("DELETE", "/api/policies/"+policy, nil)
	name := "smoke-page-" + lower(6)
	added, err := s.want(201, "POST", "/api/devices", map[string]any{
		"name": name, "route_id": n.ID, "address": address, "port": port, "protocol": "web"})
	if err != nil {
		return err
	}
	id := fmt.Sprint(added["id"])
	defer func() {
		s.call("PATCH", "/api/devices/"+id, map[string]any{"archived": true})
		s.call("DELETE", "/api/devices/"+id, map[string]any{"confirm": name})
	}()
	if _, err := s.want(204, "PATCH", "/api/devices/"+id, map[string]any{"policy_id": policy}); err != nil {
		return err
	}
	for deadline := time.Now().Add(150 * time.Second); ; time.Sleep(time.Second) {
		row, err := deviceRow(s, id)
		if err != nil {
			return err
		}
		if on, _ := row["online_since"].(float64); on > 0 {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("never came online")
		}
	}
	return s.channel(device{ID: id}, func(c *channel) error {
		// The first page on a Linux Device may install its browser first.
		started, err := c.request("screen.start", map[string]any{"width": 900, "height": 600}, 10*time.Minute)
		if err != nil {
			return err
		}
		if started["input"] != true {
			return fmt.Errorf("started without Control: %v", started)
		}
		picture := func() ([]byte, error) {
			for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
				f, err := c.read(time.Until(deadline))
				if err != nil {
					return nil, err
				}
				if f.kind == wire.FramePicture {
					if len(f.body) < 2 || f.body[0] != 0xFF || f.body[1] != 0xD8 {
						return nil, errors.New("a frame that is not a JPEG")
					}
					return f.body, nil
				}
			}
			return nil, errors.New("no picture")
		}
		first, err := picture()
		if err != nil {
			return err
		}
		if out := os.Getenv("SMOKE_PICTURE"); out != "" {
			// The page settles after its first picture; the last one is the one to look at.
			last := first
			for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
				f, err := c.read(time.Until(end))
				if err != nil {
					break
				}
				if f.kind == wire.FramePicture {
					last = f.body
				}
			}
			os.WriteFile(out, last, 0o644)
		}
		// A desktop's events: a click, typing, a key and a drag. Typing into a
		// field changes the page, so a new picture has to come.
		if err := c.send("channel.input", map[string]any{"events": []map[string]any{
			{"type": "click", "x": 0.5, "y": 0.5}, {"type": "type", "text": "abc"}, {"type": "key", "key": "ctrl+a"},
			{"type": "drag", "from": map[string]any{"x": 0.2, "y": 0.2}, "to": map[string]any{"x": 0.6, "y": 0.6}},
		}}); err != nil {
			return err
		}
		if err := c.send("session.size", map[string]any{"cols": 800, "rows": 500}); err != nil {
			return err
		}
		if _, err := picture(); err != nil {
			return fmt.Errorf("after a resize: %v", err)
		}
		return c.send("screen.stop", nil)
	})
}

// carryRoutes sets the carrying Policy's route to allow, and restore sets it
// back to what it was: a lab Policy that already carried Appliances keeps
// carrying them after the suite.
func carryRoutes(s *session, policy string) (restore func(), err error) {
	got, err := s.want(200, "GET", "/api/policies", nil)
	if err != nil {
		return nil, err
	}
	was := ""
	rows, _ := got["policies"].([]any)
	for _, r := range rows {
		if row, _ := r.(map[string]any); fmt.Sprint(row["id"]) == policy {
			was, _ = row["route"].(string)
		}
	}
	if was == "" {
		return nil, fmt.Errorf("Policy %s is not listed with a route", policy)
	}
	if _, err := s.want(204, "PATCH", "/api/policies/"+policy, map[string]any{"route": "allow"}); err != nil {
		return nil, err
	}
	return func() { s.call("PATCH", "/api/policies/"+policy, map[string]any{"route": was}) }, nil
}
