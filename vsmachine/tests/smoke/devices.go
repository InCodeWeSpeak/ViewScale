package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/terminal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/tests/viewer"
)

type device struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	OS      string `json:"os"`
	Version string `json:"vsmachine_version"`
	Online  bool
	Comply  bool
}

// The Devices online, each asked the things a person asks from
// the Connect page: a command, its output as it is read, the screen, chat and
// files. The same checks run on every OS; a Device that is offline is
// skipped, not failed.
func deviceSuite(s *session) {
	const suite = "devices"
	list, err := labDevices(s)
	if err != nil {
		check(suite, "list the Devices", func() error { return err })
		return
	}
	m, _ := manifest()
	for _, n := range list {
		n := n
		label := n.Name + " (" + n.OS + ")"
		if !n.Online {
			check(suite, label, func() error { return skip("offline") })
			continue
		}
		check(suite, label+": runs the released build", func() error {
			if n.Version != m.Version {
				return warn(fmt.Sprintf("runs %s, the release is %s (it updates when it next connects)", n.Version, m.Version))
			}
			return nil
		})
		check(suite, label+": holds its Policy", func() error {
			if !n.Comply {
				return errors.New("out of compliance: not running the Policy it was assigned")
			}
			return nil
		})
		check(suite, label+": runs a command, sealed", func() error {
			out, err := s.run(n, "hostname", 30*time.Second, nil)
			if err != nil {
				return err
			}
			if strings.TrimSpace(out) == "" {
				return errors.New("hostname printed nothing")
			}
			return nil
		})
		// Output has to arrive while the command is still running: a ping that
		// is never answered printed nothing at all once, until it was stopped.
		check(suite, label+": prints while running", func() error {
			command := "ping -c 30 127.0.0.1"
			if n.OS == "windows" {
				command = "ping -n 30 127.0.0.1"
			}
			early := false
			_, err := s.run(n, command, 8*time.Second, func(out string, running bool) {
				if running && strings.Contains(strings.ToLower(out), "ping") {
					early = true
				}
			})
			if err != nil && strings.Contains(err.Error(), "refused") {
				return skip("the Policy does not allow ping")
			}
			if !early {
				return errors.New("nothing printed in the first eight seconds")
			}
			return nil
		})
		// Everybody on a Device sees who else is: this run's own channel is on the
		// list the Device sends, under this person and as a browser.
		check(suite, label+": People lists this channel", func() error {
			return s.channel(n, func(c *channel) error {
				for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
					said, err := c.await("channel.people", time.Until(deadline))
					if err != nil {
						return err
					}
					list, _ := said["people"].([]any)
					for _, entry := range list {
						p, _ := entry.(map[string]any)
						if p["user_id"] == s.userID && p["client"] == "browser" && fmt.Sprint(p["who"]) != "" {
							return nil
						}
					}
				}
				return errors.New("this channel was not on the list")
			})
		})
		// A person arriving is said in the chat, ahead of the list that has them on
		// it -- unless the account was already here, on a page left open.
		check(suite, label+": chat says who joined", func() error {
			return s.channel(n, func(c *channel) error {
				joined := false
				for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
					f, err := c.read(time.Until(deadline))
					if err != nil {
						return err
					}
					switch f.Method {
					case "chat.said":
						// Said under the account's name and address, or the address alone.
						if message, _ := f.Params["message"].(map[string]any); isWho(strings.TrimSuffix(fmt.Sprint(message["text"]), " joined."), *email) {
							joined = true
						}
					case "channel.people":
						if joined {
							return nil
						}
						mine := 0
						list, _ := f.Params["people"].([]any)
						for _, entry := range list {
							if p, _ := entry.(map[string]any); p["user_id"] == s.userID && p["client"] != "agent" {
								mine++
							}
						}
						if mine > 1 {
							return skip("this account was already on the Device")
						}
						return errors.New("no line saying " + *email + " joined")
					}
				}
				return errors.New("no channel.people")
			})
		})
		check(suite, label+": screen starts and sends a picture", func() error {
			return s.channel(n, func(c *channel) error {
				if err := c.screenStart(); err != nil {
					return err
				}
				return c.picture(15 * time.Second)
			})
		})
		check(suite, label+": screen pauses, and chat carries on", func() error {
			return s.channel(n, func(c *channel) error {
				if err := c.screenStart(); err != nil {
					return err
				}
				if err := c.picture(15 * time.Second); err != nil {
					return err
				}
				if err := c.send("screen.stop", map[string]any{}); err != nil {
					return err
				}
				// Pictures already on their way when it stopped may still land; none
				// after that.
				c.drain(time.Second)
				late := 0
				for until := time.Now().Add(2 * time.Second); time.Now().Before(until); {
					f, err := c.read(time.Until(until))
					if err != nil {
						break
					}
					if f.kind == wire.FramePicture {
						late++
					}
				}
				if late > 0 {
					return fmt.Errorf("%d pictures came after the stop", late)
				}
				return c.chatRound()
			})
		})
		// The computer's sound, one way. A Device with no sound device says so,
		// and that is a skip. Windows sends nothing while the computer is silent,
		// so a start with no block after it passes; a block that does come must be
		// whole.
		check(suite, label+": sound starts", func() error {
			return s.channel(n, func(c *channel) error {
				id, err := c.call("audio.start", map[string]any{})
				if err != nil {
					return err
				}
				started := false
				for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
					f, err := c.read(time.Until(deadline))
					if started && errors.Is(err, errNothingArrived) {
						return nil
					}
					if err != nil {
						return fmt.Errorf("no sound: %v", err)
					}
					switch {
					case f.reply && f.id == id:
						if err := f.failed(); err != nil {
							return skip(err.Error())
						}
						started = true
						deadline = time.Now().Add(3 * time.Second)
					case f.Method == "audio.stopped":
						return skip(fmt.Sprint(f.Params["reason"]))
					case f.Method == "channel.close":
						return fmt.Errorf("closed: %v", f.Params["reason"])
					case f.kind == wire.FrameAudio:
						// Whole blocks: four bytes of state and 20 ms of samples.
						if len(f.body)%244 != 0 {
							return fmt.Errorf("a %d-byte frame is not whole blocks", len(f.body))
						}
						return nil
					}
				}
				if started {
					return nil
				}
				return errors.New("audio.start not answered in 10s")
			})
		})
		check(suite, label+": goes direct, and answers on it", func() error {
			return s.channel(n, func(c *channel) error {
				if err := c.goDirect(15 * time.Second); err != nil {
					return err
				}
				// Answered at all is answered on it, a refusal included.
				if _, err := c.request("channel.screens", map[string]any{}, 10*time.Second); codeOf(err) == 0 {
					return err
				}
				return nil
			})
		})
		check(suite, label+": chat says and hears, direct", func() error {
			return s.channel(n, func(c *channel) error {
				if err := c.goDirect(15 * time.Second); err != nil {
					return err
				}
				return c.chatRound()
			})
		})
		check(suite, label+": a file goes up and comes back, direct", func() error {
			return s.channel(n, func(c *channel) error {
				if err := c.goDirect(15 * time.Second); err != nil {
					return err
				}
				return c.roundTrip(tempDir(n), 3<<20)
			})
		})
		check(suite, label+": back on the app server when the direct path goes", func() error {
			return s.channel(n, func(c *channel) error {
				if err := c.goDirect(15 * time.Second); err != nil {
					return err
				}
				d := c.ch.Direct()
				d.Close()
				if d.Sending() {
					return errors.New("still sending on a closed direct path")
				}
				if _, err := c.request("files.list", map[string]any{"path": ""}, 15*time.Second); err != nil {
					return fmt.Errorf("nothing came back on the app server: %v", err)
				}
				return c.roundTrip(tempDir(n), 256<<10)
			})
		})
		check(suite, label+": files lists the top of the disk", func() error {
			return s.channel(n, func(c *channel) error {
				_, err := c.request("files.list", map[string]any{"path": ""}, 10*time.Second)
				return err
			})
		})
		// The Metrics tab's round trip.
		// Every channel opening moves the Device's last_accessed_at, once.
		check(suite, label+": a channel moves Last connected", func() error {
			return s.connectMoves(n, func() error {
				return s.channel(n, func(*channel) error { return nil })
			})
		})
		check(suite, label+": channel.ping is answered with its own id, and when it was read and answered", func() error {
			return s.channel(n, func(c *channel) error {
				pong, err := c.request("channel.ping", map[string]any{}, 10*time.Second)
				if err != nil {
					return err
				}
				arrived, answered := toFloat(pong["arrived"]), toFloat(pong["answered"])
				if arrived <= 0 || answered < arrived {
					return fmt.Errorf("answered arrived %v, answered %v", pong["arrived"], pong["answered"])
				}
				return note(fmt.Sprintf("the Device's part %vms", answered-arrived))
			})
		})
		// The whole point of one channel with two lanes: a file going both ways
		// does not hold up the messages beside it.
		check(suite, label+": messages stay quick during a file", func() error {
			return s.channel(n, func(c *channel) error {
				if err := c.goDirect(15 * time.Second); err != nil {
					if _, ok := err.(warned); !ok {
						return err
					}
				}
				p := c.ping(200 * time.Millisecond)
				err := c.roundTrip(tempDir(n), 16<<20)
				took := p.stop()
				if err != nil {
					return err
				}
				if len(took) < 5 {
					return fmt.Errorf("only %d answers while the file moved", len(took))
				}
				slices.Sort(took)
				p95 := took[len(took)*95/100]
				if p95 > 500*time.Millisecond {
					return fmt.Errorf("p95 %s over %d answers, more than 500ms", p95.Round(time.Millisecond), len(took))
				}
				return nil
			})
		})
	}
	// An agent comes in through the same gate as a person: connecting on the
	// instructions it read opens its channel and writes exactly one row, the same shape as a
	// person's, and moves the Device's last_accessed_at as a person's does.
	check(suite, "an agent's connect is one connect row", func() error {
		var n *device
		for i := range list {
			if list[i].Online {
				n = &list[i]
				break
			}
		}
		if n == nil {
			return skip("no lab Device online")
		}
		return s.agentConnectRow(*n)
	})
	// Every channel above is one row in the trail, and nothing is recorded per
	// feature.
	check(suite, "one audit row per channel", func() error {
		return s.auditRows()
	})
}

// lastAccessed is a Device's last_accessed_at as its row answers it: 0 for
// never.
func lastAccessed(s *session, id string) (int64, error) {
	out, err := s.want(200, "GET", "/api/devices?id="+id, nil)
	if err != nil {
		return 0, err
	}
	list, _ := out["devices"].([]any)
	if len(list) != 1 {
		return 0, fmt.Errorf("%d rows for %s", len(list), id)
	}
	row, _ := list[0].(map[string]any)
	if _, ok := row["last_accessed_at"]; !ok {
		return 0, errors.New("the Device's row has no last_accessed_at")
	}
	at, _ := row["last_accessed_at"].(float64)
	return int64(at), nil
}

// connectMoves opens a channel the way the page does and answers whether the
// Device's last_accessed_at moved for it. The column is whole seconds, so a
// second is let pass first.
func (s *session) connectMoves(n device, open func() error) error {
	before, err := lastAccessed(s, n.ID)
	if err != nil {
		return err
	}
	time.Sleep(1100 * time.Millisecond)
	if err := open(); err != nil {
		return err
	}
	after, err := lastAccessed(s, n.ID)
	if err != nil {
		return err
	}
	if after <= before {
		return fmt.Errorf("last_accessed_at %d, %d before the channel opened", after, before)
	}
	return nil
}

// agentConnectRow connects an agent of its own to a Device and reads its rows:
// reading the instructions writes none, and connecting exactly one, the gate's,
// as a person's channel is. Its Session is revoked after, which closes the
// channel it holds on the Device.
func (s *session) agentConnectRow(n device) error {
	agent := s.as("owner-agent-gate")
	session := s.seed.id["owner-agent-gate"]
	defer s.caller.call("DELETE", "/api/sessions/"+session, nil)
	mark, err := sql(fmt.Sprintf(`SELECT COALESCE(MAX(id),0) AS id FROM audit WHERE connection_id=%s`, quote(session)))
	if err != nil {
		return err
	}
	since := int64(toFloat(mark[0]["id"]))
	err = s.connectMoves(n, func() error {
		if _, err := agent.toolDone("instructions_list", map[string]any{"device": n.ID}); err != nil {
			return err
		}
		_, err := agent.toolDone("connect", map[string]any{"device": n.ID})
		return err
	})
	if err != nil {
		return err
	}
	rows, err := sql(fmt.Sprintf(`SELECT method,path,status,device_id,payload FROM audit WHERE connection_id=%s AND id>%d`, quote(session), since))
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return fmt.Errorf("%d rows for one connect: %v", len(rows), rows)
	}
	r := rows[0]
	if r["method"] != "GET" || !strings.HasSuffix(fmt.Sprint(r["path"]), "/devices/"+n.ID+"/connect") ||
		fmt.Sprint(r["status"]) != "101" || r["device_id"] != n.ID || r["payload"] != `{"client":"agent"}` {
		return fmt.Errorf("the connect's row is %v %v %v %v %v", r["method"], r["path"], r["status"], r["device_id"], r["payload"])
	}
	return nil
}

// allowedNames is -devices: the only Devices a check may open a channel to or
// change.
func allowedNames() map[string]bool {
	out := map[string]bool{}
	for _, n := range strings.Split(*allowed, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out[n] = true
		}
	}
	return out
}

// labDevices is the live Devices named in -devices, and nothing
// else: a Device not on the list is never touched, however it is named.
func labDevices(s *session) ([]device, error) {
	list, err := devices(s)
	if err != nil {
		return nil, err
	}
	ok := allowedNames()
	var out []device
	for _, n := range list {
		if ok[n.Name] {
			out = append(out, n)
		}
	}
	return out, nil
}

// labDevice is the first lab Device there is, online or not, or nil.
func (s *session) labDevice() *device {
	list, err := labDevices(s)
	if err != nil || len(list) == 0 {
		return nil
	}
	return &list[0]
}

func devices(s *session) ([]device, error) {
	out, err := s.want(200, "GET", "/api/devices?archived_at=&limit=200", nil)
	if err != nil {
		return nil, err
	}
	var list []device
	for _, raw := range out["devices"].([]any) {
		row := raw.(map[string]any)
		b, _ := json.Marshal(row)
		var n device
		json.Unmarshal(b, &n)
		on, _ := row["online_since"].(float64)
		off, _ := row["offline_since"].(float64)
		n.Online = on > 0 && on >= off
		n.Comply = row["compliant"] == float64(1)
		list = append(list, n)
	}
	return list, nil
}

// run types a command into the Device's Terminal on a channel of its own, the
// way a person at the Terminal does, and answers what it printed, handing
// what has been printed so far to seen as it grows.
func (s *session) run(n device, command string, wait time.Duration, seen func(string, bool)) (string, error) {
	printed := ""
	err := s.channel(n, func(c *channel) error {
		var err error
		printed, err = c.terminalRun(command, wait, seen)
		return err
	})
	return printed, err
}

// channel is one client's one channel to a Device, as the Connect page opens
// it: a socket through the app server, and once one is offered and opens, a direct
// path beside it. Everything the page does rides it, sent the way the page
// sends it -- messages first, file bytes when the path has room -- and what
// arrives on either path comes in on one queue, in order.
type channel struct {
	ch    *viewer.Channel
	lanes *lanes.Lanes
	in    chan arrival
	// The Device's word that it sends on the direct path now.
	deviceSwitched bool
	// When this end last said a line of chat.
	saidAt time.Time
	// Handed every message read off the channel, notification or reply.
	other func(frame)
	// The calls made on the channel and not yet answered, by their number:
	// the method each called. Under mu, since a call can be made aside.
	mu    sync.Mutex
	calls map[int64]string
	// Whether this channel is on the Device's Terminal, and what it has shown
	// it since.
	terminalOpen bool
	shown        strings.Builder
}

// arrival is one thing off the channel: the app server's own text, a sealed frame,
// or the socket ending.
type arrival struct {
	text   []byte
	sealed []byte
	err    error
	// When it came off the wire, which is not when the test got round to it:
	// a test busy handing over a file reads late.
	at time.Time
}

// channel opens one the way the Connect page does -- sealed, or refused -- and
// hands it to use. Everything off it, from either path, comes in on one queue.
func (s *session) channel(n device, use func(*channel) error) error {
	h := http.Header{}
	h.Set("Cookie", s.caller.cookie)
	h.Set("Origin", *appServer)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ch, err := viewer.OpenChannel(ctx, strings.Replace(*appServer, "http", "ws", 1)+"/api/devices/"+n.ID+"/connect", h, lanes.NewAllowance())
	if err != nil {
		return err
	}
	s.channels++
	defer ch.Close()
	c := &channel{ch: ch, lanes: ch.Lanes, in: make(chan arrival, 4096)}
	for _, early := range ch.Early {
		c.in <- arrival{sealed: early, at: time.Now()}
	}
	go func() {
		for {
			kind, msg, err := ch.Conn.ReadMessage()
			if err != nil {
				c.in <- arrival{err: err}
				return
			}
			if kind == ws.OpText {
				c.in <- arrival{text: msg, at: time.Now()}
			} else {
				c.in <- arrival{sealed: msg, at: time.Now()}
			}
		}
	}()
	return use(c)
}

type said struct {
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

// frame is one thing read off the channel: a message, or the body of a picture
// or of part of a file, by its type. A reply to a call has no Method: it is
// reply, with the call's number and the method it called, and its result in
// Params or its error in errCode and errMessage.
type frame struct {
	said
	kind byte
	body []byte
	at   time.Time
	// A reply: the number of the call it answers, and what that called.
	reply bool
	id    int64
	call  string
	// A reply's error, 0 and "" when it has a result: its JSON-RPC code, its
	// words, and its reason, the code that says which refusal it is.
	errCode    int
	errMessage string
	errReason  wire.Code
}

// failed is a reply's error as a Go error, or nil when it has a result.
func (f frame) failed() error {
	if !f.reply || f.errCode == 0 {
		return nil
	}
	return replyError{f.errCode, f.errMessage, f.errReason}
}

// replyError is a call answered with an error: its code, its words, and its
// reason.
type replyError struct {
	code    int
	message string
	reason  wire.Code
}

func (e replyError) Error() string { return e.message }

// codeOf is the JSON-RPC code of a reply's error, or 0 for any other error.
func codeOf(err error) int {
	var r replyError
	if errors.As(err, &r) {
		return r.code
	}
	return 0
}

// reasonOf is the reason of a reply's error, the code that says which refusal
// it is, or empty for any other error.
func reasonOf(err error) wire.Code {
	var r replyError
	if errors.As(err, &r) {
		return r.reason
	}
	return ""
}

// read is the next thing on the channel, from either path: the app server's own
// text (the channel opened or closed), or a frame, opened. The direct path's
// own words are acted on here, as the page does.
// errNothingArrived is a read that waited its whole time.
var errNothingArrived = errors.New("nothing arrived")

func (c *channel) read(wait time.Duration) (f frame, err error) {
	var a arrival
	for deadline := time.Now().Add(wait); ; {
		step := min(time.Until(deadline), time.Second)
		if step <= 0 {
			return f, errNothingArrived
		}
		select {
		case a = <-c.in:
		case <-time.After(step):
			continue
		}
		break
	}
	if a.err != nil {
		return f, a.err
	}
	f.at = a.at
	if a.text != nil {
		json.Unmarshal(a.text, &f.said)
		return f, nil
	}
	in, err := c.ch.Receive(a.sealed)
	if err != nil {
		return f, fmt.Errorf("a frame did not open: %v", err)
	}
	f.kind, f.body = in.Kind, in.Body
	if f.kind == wire.FrameSession {
		c.shown.Write(f.body)
	}
	if f.kind != wire.FrameMessage {
		return f, nil
	}
	f.Method = in.Method
	if in.Method == "" && in.ID != 0 {
		f.reply, f.id, f.call = true, in.ID, c.called(in.ID)
		if in.Error != nil {
			f.errCode, f.errMessage, f.errReason = in.Error.Code, in.Error.Message, in.Error.Reason
		}
		json.Unmarshal(in.Result, &f.Params)
	} else {
		json.Unmarshal(in.Params, &f.Params)
	}
	if f.Method == "p2p.switched" {
		c.deviceSwitched = true
	}
	if c.other != nil {
		c.other(f)
	}
	return f, nil
}

// await reads until a message with this method, and answers its params. A
// close on the way is the error.
func (c *channel) await(method string, wait time.Duration) (map[string]any, error) {
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); {
		f, err := c.read(time.Until(deadline))
		if err != nil {
			return nil, fmt.Errorf("no %s: %v", method, err)
		}
		if f.Method == "channel.close" {
			return nil, fmt.Errorf("closed: %v", f.Params["reason"])
		}
		if f.Method == "files.failed" && method != "files.failed" {
			return nil, fmt.Errorf("files.failed: %v", f.Params["reason"])
		}
		// A file refused is as good as failed: what was awaited will not come.
		if err := f.failed(); err != nil && strings.HasPrefix(f.call, "files.") {
			return nil, fmt.Errorf("%s refused: %v", f.call, err)
		}
		if f.Method == method {
			return f.Params, nil
		}
	}
	return nil, fmt.Errorf("no %s in %s", method, wait)
}

// call is a call the way the page makes one, numbered so its reply can be
// told apart: first in line, sealed whole, on the direct path when it is open.
func (c *channel) call(method string, params map[string]any) (int64, error) {
	// Numbered before it goes, so the reply cannot arrive ahead of its entry.
	c.mu.Lock()
	id, err := c.ch.Call(method, params)
	if err == nil {
		if c.calls == nil {
			c.calls = map[int64]string{}
		}
		c.calls[id] = method
	}
	c.mu.Unlock()
	return id, err
}

// awaitReply reads until a reply to a call of this method whose result
// passes, and answers that result. A reply to such a call with an error is the
// error, and so is a close on the way.
func (c *channel) awaitReply(method string, wait time.Duration, pass func(map[string]any) bool) (map[string]any, error) {
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); {
		f, err := c.read(time.Until(deadline))
		if err != nil {
			return nil, fmt.Errorf("no reply to %s: %v", method, err)
		}
		if f.Method == "channel.close" {
			return nil, fmt.Errorf("closed: %v", f.Params["reason"])
		}
		if !f.reply || f.call != method {
			continue
		}
		if err := f.failed(); err != nil {
			return nil, err
		}
		if pass(f.Params) {
			return f.Params, nil
		}
	}
	return nil, fmt.Errorf("no reply to %s in %s", method, wait)
}

// called is the method call id called, taken off the calls still unanswered.
func (c *channel) called(id int64) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	method := c.calls[id]
	delete(c.calls, id)
	return method
}

// reply reads until the reply to call id, and answers its result. A reply
// with an error is a replyError carrying its code; a close on the way is the
// error too.
func (c *channel) reply(id int64, wait time.Duration) (map[string]any, error) {
	c.mu.Lock()
	method := c.calls[id]
	c.mu.Unlock()
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); {
		f, err := c.read(time.Until(deadline))
		if err != nil {
			return nil, fmt.Errorf("no reply to %s: %v", method, err)
		}
		if f.Method == "channel.close" {
			return nil, fmt.Errorf("closed: %v", f.Params["reason"])
		}
		if f.reply && f.id == id {
			return f.Params, f.failed()
		}
	}
	return nil, fmt.Errorf("no reply to %s in %s", method, wait)
}

// request is a call and its reply: the result, or the error it was answered
// with as a replyError.
func (c *channel) request(method string, params map[string]any, wait time.Duration) (map[string]any, error) {
	id, err := c.call(method, params)
	if err != nil {
		return nil, err
	}
	return c.reply(id, wait)
}

// drain reads and drops whatever arrives for this long.
func (c *channel) drain(wait time.Duration) {
	for until := time.Now().Add(wait); time.Now().Before(until); {
		if _, err := c.read(time.Until(until)); err != nil {
			return
		}
	}
}

// screenStart asks for the screen the way the page does. A Policy that keeps
// the screen off is a skip, not a failure.
func (c *channel) screenStart() error {
	_, err := c.screenStartWith(map[string]any{"fps": 5, "quality": 40})
	return err
}

// screenIfAny starts the screen where the Device has one, and answers false
// with no error where it refuses the screen for good -- a computer with no
// desktop -- so a check can still test the rest of what it covers.
func (c *channel) screenIfAny() (bool, error) {
	err := c.screenStart()
	if _, ok := err.(skipped); ok {
		return false, nil
	}
	return err == nil, err
}

// picture waits for one picture of the screen.
func (c *channel) picture(wait time.Duration) error {
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); {
		f, err := c.read(time.Until(deadline))
		if err != nil {
			return fmt.Errorf("no picture: %v", err)
		}
		if f.Method == "channel.close" || f.Method == "screen.stopped" {
			return fmt.Errorf("%s: %v", f.Method, f.Params["reason"])
		}
		if f.kind == wire.FramePicture {
			return nil
		}
	}
	return fmt.Errorf("no picture in %s", wait)
}

// chatRound says a line and waits for it to come back.
//
// A channel says a line at most every half second, so this one waits out
// the half second since its last; a refusal is the error, in its words.
func (c *channel) chatRound() error {
	if wait := 600*time.Millisecond - time.Since(c.saidAt); wait > 0 {
		time.Sleep(wait)
	}
	c.saidAt = time.Now()
	line := fmt.Sprintf("smoke %d", time.Now().UnixNano())
	id, err := c.call("chat.say", map[string]any{"text": line})
	if err != nil {
		return err
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		f, err := c.read(time.Until(deadline))
		if err != nil {
			return fmt.Errorf("no chat.said: %v", err)
		}
		switch {
		case f.reply && f.id == id:
			if err := f.failed(); err != nil {
				return fmt.Errorf("the line was refused: %v", err)
			}
		case f.Method == "channel.close":
			return fmt.Errorf("closed: %v", f.Params["reason"])
		case f.Method == "chat.said":
			if message, _ := f.Params["message"].(map[string]any); fmt.Sprint(message["text"]) == line {
				return nil
			}
		}
	}
	return errors.New("the line did not come back")
}

// send is a notification the way the page sends one: first in line, sealed
// whole, on the direct path when it is open. Nothing answers it; what is
// answered goes by call.
func (c *channel) send(method string, params map[string]any) error {
	return c.lanes.Say(method, params)
}

// goDirect offers the Device a direct path the way the page does, and waits
// until both ends have moved onto it: this end once its word has gone, the
// Device once its word has arrived. A network that cannot connect the two
// ends directly is a warning, not a failure: the channel stays on the app server.
func (c *channel) goDirect(wait time.Duration) error {
	// The Device's word that it moved is awaited afresh for each path.
	c.deviceSwitched = false
	d, err := c.ch.GoDirect(func(f []byte) { c.in <- arrival{sealed: f, at: time.Now()} }, nil, nil)
	if err != nil {
		return err
	}
	// Read meanwhile, as the page does: the answer and the Device's candidates
	// arrive on the channel, and so does its word that it has moved.
	for deadline := time.Now().Add(wait); !(d.Sending() && c.deviceSwitched); {
		if time.Now().After(deadline) {
			if !d.Sending() {
				return warn("the direct path did not open")
			}
			return warn("the Device did not move onto the direct path")
		}
		if f, err := c.read(200 * time.Millisecond); err == nil && f.Method == "channel.close" {
			return fmt.Errorf("closed: %v", f.Params["reason"])
		}
	}
	return nil
}

// How much of a file is on its way at once, as the page sends one, and the
// piece it goes in.
const (
	fileWindow = 16 << 20
	fileChunk  = 64 << 10
)

// roundTrip puts a file of size bytes into a folder on the Device, takes it
// back, checks it is the same, and deletes it.
func (c *channel) roundTrip(into string, size int) error {
	_, err := c.roundTripTimed(into, size)
	return err
}

// roundTripTimed is roundTrip, answering how long the way up took. Both ways
// are paced as the page paces them: up by the Device's word of how much has
// landed, down by asking for a stretch at a time.
func (c *channel) roundTripTimed(into string, size int) (time.Duration, error) {
	body := make([]byte, size)
	rand.Read(body)
	at := time.Now()
	path, err := c.put(into, fmt.Sprintf("smoke-%d.bin", time.Now().UnixNano()), body)
	up := time.Since(at)
	if err != nil {
		return up, err
	}
	// Deleted, and the deletion waited for, before the channel closes: a delete
	// still queued when it closes goes with it, and the file stays behind.
	defer c.request("files.delete", map[string]any{"name": path}, 10*time.Second)
	back, err := c.get(path, size)
	if err != nil {
		return up, err
	}
	if !bytes.Equal(back, body) {
		return up, errors.New("what came back is not what went")
	}
	return up, nil
}

// roundTripKeep puts a file of size bytes on the Device and answers where it
// landed, for the caller to delete.
func (c *channel) roundTripKeep(into string, size int) (string, error) {
	body := make([]byte, size)
	rand.Read(body)
	return c.put(into, fmt.Sprintf("smoke-%d.bin", time.Now().UnixNano()), body)
}

// putNamed puts body on the Device under this name.
func (c *channel) putNamed(into, name string, body []byte) (string, error) {
	return c.put(into, name, body)
}

// getWhole takes a file off the Device, whole.
func (c *channel) getWhole(path string) error {
	_, err := c.get(path, -1)
	return err
}

// put sends a file up and answers the whole path it landed at.
func (c *channel) put(into, name string, body []byte) (string, error) {
	size := len(body)
	sum := sha256.Sum256(body)
	if _, err := c.request("files.put", map[string]any{"into": into, "name": name, "size": size, "digest": hex.EncodeToString(sum[:])}, 15*time.Second); err != nil {
		return "", err
	}
	sent, landed := 0, 0
	var got map[string]any
	for deadline := time.Now().Add(180 * time.Second); got == nil; {
		for sent < size && sent-landed < fileWindow {
			next := min(sent+fileChunk, size)
			if err := c.lanes.Bulk(wire.Framed(wire.FrameFile, body[sent:next])); err != nil {
				return "", err
			}
			sent = next
		}
		f, err := c.read(time.Until(deadline))
		if err != nil {
			return "", fmt.Errorf("the file stopped going up at %d of %d: %v", landed, size, err)
		}
		switch f.Method {
		case "files.got":
			landed = max(landed, int(toFloat(f.Params["got"])))
		case "files.received":
			got = f.Params
		case "files.failed":
			return "", fmt.Errorf("files.failed: %v", f.Params["reason"])
		case "channel.close":
			return "", fmt.Errorf("closed: %v", f.Params["reason"])
		}
	}
	return fmt.Sprint(got["path"]), nil
}

// get takes a file down and answers it once its digest is checked. A size of
// -1 is whatever the Device says it is.
func (c *channel) get(path string, size int) ([]byte, error) {
	sending, err := c.request("files.get", map[string]any{"name": path}, 15*time.Second)
	if err != nil {
		return nil, err
	}
	return c.receive(sending, size)
}

// getFolder takes a folder down as a zip, and answers what the Device said of
// it and the zip.
func (c *channel) getFolder(path string) (map[string]any, []byte, error) {
	id, err := c.call("files.get", map[string]any{"name": path})
	if err != nil {
		return nil, nil, err
	}
	if _, err := c.await("files.zipping", 15*time.Second); err != nil {
		return nil, nil, err
	}
	sending, err := c.reply(id, 60*time.Second)
	if err != nil {
		return nil, nil, err
	}
	body, err := c.receive(sending, -1)
	return sending, body, err
}

// receive is what the reply to a download's files.get said is coming, asked
// for fileWindow at a time.
func (c *channel) receive(sending map[string]any, size int) ([]byte, error) {
	if size < 0 {
		size = int(toFloat(sending["size"]))
	}
	back := make([]byte, 0, size)
	asked := 0
	more := func() error {
		upto := min(size, len(back)+fileWindow)
		if upto <= asked || (upto-asked < fileWindow/4 && upto < size) {
			return nil
		}
		asked = upto
		return c.send("files.more", map[string]any{"upto": upto})
	}
	if err := more(); err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(180 * time.Second); len(back) < size; {
		f, err := c.read(time.Until(deadline))
		if err != nil {
			return nil, fmt.Errorf("the file stopped coming back at %d of %d: %v", len(back), size, err)
		}
		if f.Method == "files.failed" {
			return nil, fmt.Errorf("files.failed: %v", f.Params["reason"])
		}
		if f.kind == wire.FrameFile {
			back = append(back, f.body...)
			if err := more(); err != nil {
				return nil, err
			}
		}
	}
	sum := sha256.Sum256(back)
	if fmt.Sprint(sending["digest"]) != hex.EncodeToString(sum[:]) {
		return nil, errors.New("what came back does not match the Device's digest")
	}
	return back, nil
}

// downloadUpTo asks for a file and lets window bytes of it come, then counts
// what arrives in the next two seconds as well: the Device sends what was
// asked for and no more. The download is left open for the caller.
func (c *channel) downloadUpTo(path string, window int) (int, error) {
	if _, err := c.request("files.get", map[string]any{"name": path}, 15*time.Second); err != nil {
		return 0, err
	}
	if err := c.send("files.more", map[string]any{"upto": window}); err != nil {
		return 0, err
	}
	got := 0
	for until := time.Now().Add(30 * time.Second); time.Now().Before(until); {
		wait := time.Until(until)
		if got >= window {
			wait = 2 * time.Second
		}
		f, err := c.read(wait)
		if errors.Is(err, errNothingArrived) && got >= window {
			break
		}
		if err != nil {
			return got, err
		}
		if f.kind == wire.FrameFile {
			got += len(f.body)
		}
		if f.Method == "files.failed" {
			return got, fmt.Errorf("files.failed: %v", f.Params["reason"])
		}
	}
	return got, nil
}

// drainUntil reads until a message with this method, or the wait runs out.
func (c *channel) drainUntil(method string, wait time.Duration) {
	for until := time.Now().Add(wait); time.Now().Before(until); {
		f, err := c.read(time.Until(until))
		if err != nil || f.Method == method {
			return
		}
	}
}

// awaitWhere reads until a message with this method whose params pass, and
// answers them. A close on the way is the error.
func (c *channel) awaitWhere(method string, wait time.Duration, pass func(map[string]any) bool) (map[string]any, error) {
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); {
		f, err := c.read(time.Until(deadline))
		if err != nil {
			return nil, fmt.Errorf("no %s: %v", method, err)
		}
		if f.Method == "channel.close" && method != "channel.close" {
			return nil, fmt.Errorf("closed: %v", f.Params["reason"])
		}
		if f.Method == method && pass(f.Params) {
			return f.Params, nil
		}
	}
	return nil, fmt.Errorf("no %s in %s", method, wait)
}

// screenStartWith asks for the screen with these settings and answers what
// screen.start was answered: its size, pace and input. A Policy that keeps the
// screen off, or a computer with no desktop, refuses it for good, and that is
// a skip; a capture that failed may work later, and is the error.
func (c *channel) screenStartWith(params map[string]any) (map[string]any, error) {
	started, err := c.request("screen.start", params, 15*time.Second)
	switch codeOf(err) {
	case 0:
		return started, err
	case wire.CodeRefused:
		return nil, skip(err.Error())
	}
	return nil, fmt.Errorf("screen.start: %v", err)
}

// ahead is how many pictures the page keeps asked for: a round trip's worth
// at 20 a second, and one more, between 2 and 30, the round trip timed on
// channel.ping as the page times it. Timed before the screen starts, so no
// picture is read past while it waits.
func (c *channel) ahead() int {
	at := time.Now()
	if _, err := c.request("channel.ping", map[string]any{}, 10*time.Second); err != nil {
		return 2
	}
	return min(30, max(2, int(math.Ceil(time.Since(at).Seconds()*20))+1))
}

// ask asks for n more pictures, as the page does.
func (c *channel) ask(n int) error { return c.send("screen.ask", map[string]any{"n": n}) }

// countPictures counts the pictures that arrive in this long, asking for one
// more as each arrives, as the page does, when ack is set.
func (c *channel) countPictures(wait time.Duration, ack bool) (int, error) {
	n := 0
	for until := time.Now().Add(wait); time.Now().Before(until); {
		f, err := c.read(time.Until(until))
		if errors.Is(err, errNothingArrived) {
			break
		}
		if err != nil {
			return n, err
		}
		if f.kind == wire.FramePicture {
			n++
			if ack {
				c.ask(1)
			}
		}
	}
	return n, nil
}

// runCommand types one command into the Device's Terminal on this channel and
// answers what it printed.
func (c *channel) runCommand(command string, wait time.Duration) (string, error) {
	return c.terminalRun(command, wait, nil)
}

// terminalOn joins this channel to the Device's Terminal, the one shell
// everybody on the Device shares.
func (c *channel) terminalOn() error {
	if c.terminalOpen {
		return nil
	}
	if _, err := c.request("session.open", map[string]any{"cols": 200, "rows": 50}, 30*time.Second); err != nil {
		return err
	}
	c.terminalOpen = true
	return nil
}

// terminalType types into the Terminal, Return after it.
func (c *channel) terminalType(text string) error {
	return c.lanes.Bulk(wire.SessionFrame([]byte(text + "\r")))
}

// terminalSees reads until the Terminal has shown this channel text, as a
// person would see it on the screen.
func (c *channel) terminalSees(text string, wait time.Duration) error {
	for deadline := time.Now().Add(wait); ; {
		if strings.Contains(terminal.Plain(c.shown.String()), text) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the Terminal did not show %q in %s", text, wait)
		}
		if _, err := c.read(time.Until(deadline)); err != nil && err != errNothingArrived {
			return err
		}
	}
}

// terminalRun types command and an end mark after it, and answers what the
// shell printed in between. The mark is typed with a quote in it that the
// shell takes out, so only the shell's own output of it ends the read: bash and
// PowerShell both join quoted pieces of a word.
func (c *channel) terminalRun(command string, wait time.Duration, seen func(string, bool)) (string, error) {
	if err := c.terminalOn(); err != nil {
		return "", err
	}
	id := lower(8)
	end := "SMOKE_END_" + id
	from := c.shown.Len()
	if err := c.terminalType(command + "; echo SMOKE_EN''D_" + id); err != nil {
		return "", err
	}
	for deadline := time.Now().Add(wait); ; {
		text := terminal.Plain(c.shown.String()[from:])
		// What was printed starts after the line typed, the one with the quote.
		if at := strings.Index(text, "EN''D_"+id); at >= 0 {
			after := text[at:]
			if nl := strings.IndexByte(after, '\n'); nl >= 0 {
				out := after[nl+1:]
				if stop := strings.Index(out, end); stop >= 0 {
					out = out[:stop]
					if seen != nil {
						seen(out, false)
					}
					return out, nil
				}
				if seen != nil {
					seen(out, true)
				}
			}
		}
		if time.Now().After(deadline) {
			return text, fmt.Errorf("%q did not end in %s", command, wait)
		}
		if _, err := c.read(time.Until(deadline)); err != nil && err != errNothingArrived {
			return text, err
		}
	}
}

func toFloat(v any) float64 {
	f, _ := v.(float64)
	return f
}

// pinger asks the Device for its clipboard, every so often, and times each
// answer: a message that has to get past whatever else is on the channel both
// ways. With the screen not started the Device refuses it at once, so the
// answer measures the channel and nothing else -- which screens there are, on
// Windows, is asked of the session's helper behind any capture under way.
type pinger struct {
	mu    sync.Mutex
	asked []time.Time
	took  []time.Duration
	quit  chan struct{}
	done  chan struct{}
}

func (c *channel) ping(every time.Duration) *pinger {
	p := &pinger{quit: make(chan struct{}), done: make(chan struct{})}
	c.other = func(f frame) {
		if !f.reply || f.call != "channel.clipboard" {
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if len(p.asked) > 0 {
			p.took = append(p.took, f.at.Sub(p.asked[0]))
			p.asked = p.asked[1:]
		}
	}
	go func() {
		defer close(p.done)
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-p.quit:
				return
			case <-tick.C:
				p.mu.Lock()
				p.asked = append(p.asked, time.Now())
				p.mu.Unlock()
				if _, err := c.call("channel.clipboard", map[string]any{}); err != nil {
					return
				}
			}
		}
	}()
	return p
}

// stop ends the asking and answers how long each answer took.
func (p *pinger) stop() []time.Duration {
	close(p.quit)
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]time.Duration(nil), p.took...)
}

// auditRows reads the trail for this run's Session: one row for each channel
// it opened, on the one route, and none on the routes each feature had.
func (s *session) auditRows() error {
	if s.channels == 0 {
		return skip("no channel opened")
	}
	// Written as each request ends, so a moment is given for the last of them.
	time.Sleep(3 * time.Second)
	rows, err := sql(fmt.Sprintf(`SELECT path FROM audit WHERE connection_id=%s AND path LIKE '%%/connect' AND method='GET' AND status=101`,
		quote(s.id)))
	if err != nil {
		return err
	}
	opened := 0
	for _, r := range rows {
		path := fmt.Sprint(r["path"])
		if !strings.HasSuffix(path, "/connect") {
			return fmt.Errorf("a row on %s", path)
		}
		opened++
	}
	if opened != s.channels {
		return fmt.Errorf("%d rows for %d channels", opened, s.channels)
	}
	return nil
}

// tempDir is a folder anybody may write to on the Device's operating system.
func tempDir(n device) string {
	if n.OS == "windows" {
		return `C:\Windows\Temp`
	}
	return "/tmp"
}
