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
	"image"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/terminal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/ws"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/tests/viewer"
)

// channel is one channel to a Device, opened as the Connect page opens it: a
// socket through the app server, sealed end to end, and a direct path beside
// it once one is offered. Whatever arrives on either comes in on one queue.
type channel struct {
	ch    *viewer.Channel
	lanes *lanes.Lanes
	in    chan arrival
	// The Device's word that it sends on the direct path now.
	deviceSwitched bool
	// Calls made and not yet answered, by number: the method each called.
	mu    sync.Mutex
	calls map[int64]string
	// Whether this channel is on the Device's Terminal, and what it was shown.
	terminalOpen bool
	shown        strings.Builder
}

type arrival struct {
	text, sealed []byte
	err          error
}

// open opens a channel as this caller to the connect route at path
// (/api/devices/:id/connect, or a guest's /api/guests/:invite/connect) and
// hands it to use, closing it after.
func (c caller) open(path string, use func(*channel) error) error {
	h := http.Header{}
	if c.cookie != "" {
		h.Set("Cookie", c.cookie)
	}
	if c.bearer != "" {
		h.Set("Authorization", "Bearer "+c.bearer)
	}
	h.Set("Origin", server)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ch, err := viewer.OpenChannel(ctx, strings.Replace(server, "http", "ws", 1)+path, h, lanes.NewAllowance())
	if err != nil {
		return err
	}
	defer ch.Close()
	k := &channel{ch: ch, lanes: ch.Lanes, in: make(chan arrival, 4096)}
	for _, early := range ch.Early {
		k.in <- arrival{sealed: early}
	}
	go func() {
		for {
			kind, msg, err := ch.Conn.ReadMessage()
			if err != nil {
				k.in <- arrival{err: err}
				return
			}
			if kind == ws.OpText {
				k.in <- arrival{text: msg}
			} else {
				k.in <- arrival{sealed: msg}
			}
		}
	}()
	return use(k)
}

// openDevice is open on a Device's own connect route.
func (c caller) openDevice(id string, use func(*channel) error) error {
	return c.open("/api/devices/"+id+"/connect", use)
}

// frame is one thing read off the channel: a message, a reply to a call (no
// method, its call's number and what it called), or a picture's or a file's
// bytes, by kind.
type frame struct {
	method string
	params map[string]any
	kind   byte
	body   []byte
	reply  bool
	id     int64
	call   string
	err    error
}

// replyError is a call answered with an error: its code, words and reason.
type replyError struct {
	code     int
	message  string
	reason   wire.Code
	received string
}

func (e replyError) Error() string { return e.message }

func codeOf(err error) int {
	var r replyError
	if errors.As(err, &r) {
		return r.code
	}
	return 0
}

func reasonOf(err error) wire.Code {
	var r replyError
	if errors.As(err, &r) {
		return r.reason
	}
	return ""
}

var errNothingArrived = errors.New("nothing arrived")

// read is the next thing on the channel, waiting up to wait.
func (c *channel) read(wait time.Duration) (frame, error) {
	var f frame
	var a arrival
	select {
	case a = <-c.in:
	case <-time.After(wait):
		return f, errNothingArrived
	}
	if a.err != nil {
		return f, a.err
	}
	if a.text != nil {
		var said struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		json.Unmarshal(a.text, &said)
		f.method, f.params = said.Method, said.Params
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
	f.method = in.Method
	if in.Method == "" && in.ID != 0 {
		f.reply, f.id = true, in.ID
		c.mu.Lock()
		f.call = c.calls[in.ID]
		delete(c.calls, in.ID)
		c.mu.Unlock()
		if in.Error != nil {
			f.err = replyError{in.Error.Code, in.Error.Message, in.Error.Reason, in.Error.Data["received"]}
		}
		json.Unmarshal(in.Result, &f.params)
	} else {
		json.Unmarshal(in.Params, &f.params)
	}
	if f.method == "p2p.switched" {
		c.deviceSwitched = true
	}
	return f, nil
}

// until reads until pass says a frame is the one, failing on the channel
// closing on the way.
func (c *channel) until(what string, wait time.Duration, pass func(frame) (bool, error)) error {
	for deadline := time.Now().Add(wait); ; {
		left := time.Until(deadline)
		if left <= 0 {
			return fmt.Errorf("no %s in %s", what, wait)
		}
		f, err := c.read(left)
		if err != nil {
			return fmt.Errorf("no %s: %v", what, err)
		}
		if f.method == "channel.close" {
			// The app server closes a Device's channels so when the Device's own
			// link dropped and it dialled again: the check is cut short, not
			// answered.
			if f.params["reason"] == "Reconnected." {
				return errors.New("closed: Reconnected. The Device's link to the app server dropped mid-check, and it dialled again")
			}
			return fmt.Errorf("closed: %v", f.params["reason"])
		}
		if done, err := pass(f); done || err != nil {
			return err
		}
	}
}

// request is a call and its reply: the result, or the reply's error as a
// replyError.
func (c *channel) request(method string, params map[string]any, wait time.Duration) (map[string]any, error) {
	return c.requestAs(wire.AudiencePerson, method, params, wait)
}

// requestAs is request said for audience a, as a page's agent (WebMCP) says
// it on the page's own channel.
func (c *channel) requestAs(a wire.Audience, method string, params map[string]any, wait time.Duration) (map[string]any, error) {
	c.mu.Lock()
	id, err := c.ch.CallAs(a, method, params)
	if err == nil {
		if c.calls == nil {
			c.calls = map[int64]string{}
		}
		c.calls[id] = method
	}
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var result map[string]any
	var failed error
	err = c.until("reply to "+method, wait, func(f frame) (bool, error) {
		if f.reply && f.id == id {
			result, failed = f.params, f.err
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return nil, err
	}
	return result, failed
}

// send is a notification: nothing answers it.
func (c *channel) send(method string, params map[string]any) error {
	return c.lanes.Say(method, params)
}

// ---- the screen ----

// screen starts the screen and draws the pictures that arrive for wait, or
// until n have, asking for each next one as the page does. A refusal for good
// (no desktop, the Policy) is answered as the reply's error.
func (c *channel) screen(n int, wait time.Duration) (*image.RGBA, map[string]any, error) {
	started, err := c.request("screen.start", map[string]any{"fps": 5, "quality": 40}, 20*time.Second)
	if err != nil {
		return nil, nil, err
	}
	var screen *image.RGBA
	pictures := 0
	err = c.until("picture", wait, func(f frame) (bool, error) {
		switch {
		case f.method == "screen.stopped":
			return true, fmt.Errorf("screen.stopped: %v", f.params["reason"])
		case f.kind == wire.FramePicture:
			var err error
			if screen, err = drawPicture(screen, f.body); err != nil {
				return true, err
			}
			pictures++
			c.send("screen.ask", map[string]any{"n": 1})
		}
		return pictures >= n, nil
	})
	if screen == nil {
		return nil, started, err
	}
	return screen, started, nil
}

// goDirect offers the Device a direct path, as the page does, and waits until
// both ends have moved onto it.
func (c *channel) goDirect(wait time.Duration) error {
	c.deviceSwitched = false
	d, err := c.ch.GoDirect(func(f []byte) { c.in <- arrival{sealed: f} }, nil, nil)
	if err != nil {
		return err
	}
	for deadline := time.Now().Add(wait); !(d.Sending() && c.deviceSwitched); {
		if time.Now().After(deadline) {
			if !d.Sending() {
				return errors.New("the direct path did not open")
			}
			return errors.New("the Device did not move onto the direct path")
		}
		if f, err := c.read(200 * time.Millisecond); err == nil && f.method == "channel.close" {
			return fmt.Errorf("closed: %v", f.params["reason"])
		}
	}
	return nil
}

// ---- files ----

const (
	fileWindow = 16 << 20
	fileChunk  = 64 << 10
)

// roundTrip puts size random bytes into a folder on the Device, takes them
// back, compares, and deletes the file.
func (c *channel) roundTrip(into string, size int) error {
	body := make([]byte, size)
	rand.Read(body)
	path, err := c.put(into, fmt.Sprintf("smoke-%s.bin", lower(8)), body)
	if err != nil {
		return err
	}
	defer c.request("files.delete", map[string]any{"name": path}, 15*time.Second)
	back, err := c.get(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(back, body) {
		return errors.New("what came back is not what went")
	}
	return nil
}

// put sends a file up, paced by the Device's word of what has landed, and
// answers the whole path it landed at.
func (c *channel) put(into, name string, body []byte) (string, error) {
	sum := sha256.Sum256(body)
	if _, err := c.request("files.put", map[string]any{"into": into, "name": name, "size": len(body), "digest": hex.EncodeToString(sum[:])}, 20*time.Second); err != nil {
		return "", err
	}
	sent, landed := 0, 0
	var path string
	send := func() error {
		for sent < len(body) && sent-landed < fileWindow {
			next := min(sent+fileChunk, len(body))
			if err := c.lanes.Bulk(wire.Framed(wire.FrameFile, body[sent:next])); err != nil {
				return err
			}
			sent = next
		}
		return nil
	}
	if err := send(); err != nil {
		return "", err
	}
	err := c.until("files.received", 5*time.Minute, func(f frame) (bool, error) {
		switch f.method {
		case "files.got":
			landed = max(landed, int(toFloat(f.params["got"])))
			return false, send()
		case "files.received":
			path = fmt.Sprint(f.params["path"])
			return true, nil
		case "files.failed":
			return true, fmt.Errorf("files.failed: %v", f.params["reason"])
		}
		return false, nil
	})
	return path, err
}

// get takes a file down, asking for a window at a time, and checks it against
// the Device's digest.
func (c *channel) get(path string) ([]byte, error) {
	sending, err := c.request("files.get", map[string]any{"name": path}, 20*time.Second)
	if err != nil {
		return nil, err
	}
	size := int(toFloat(sending["size"]))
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
	if size > 0 {
		err = c.until("the whole file", 5*time.Minute, func(f frame) (bool, error) {
			if f.method == "files.failed" {
				return true, fmt.Errorf("files.failed: %v", f.params["reason"])
			}
			if f.kind == wire.FrameFile {
				back = append(back, f.body...)
				return len(back) >= size, more()
			}
			return false, nil
		})
		if err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256(back)
	if fmt.Sprint(sending["digest"]) != hex.EncodeToString(sum[:]) {
		return nil, errors.New("what came back does not match the Device's digest")
	}
	return back, nil
}

// ---- the Terminal ----

// terminalOn joins the channel to the Device's one shared shell.
func (c *channel) terminalOn(cols, rows int) error {
	if c.terminalOpen {
		return nil
	}
	if _, err := c.request("session.open", map[string]any{"cols": cols, "rows": rows}, 30*time.Second); err != nil {
		return err
	}
	c.terminalOpen = true
	return nil
}

// run types command into the Terminal between two marks, and answers what
// the shell printed between them. Each mark is typed with a quote the shell
// takes out, so only the shell's own echo of it is the mark: whatever echoes
// the typed line -- the terminal while a slow shell is busy, then the shell
// again as it redraws it -- never matches. bash and PowerShell both join
// quoted pieces of a word.
func (c *channel) run(command string, wait time.Duration) (string, error) {
	if err := c.terminalOn(200, 50); err != nil {
		return "", err
	}
	id := lower(8)
	begin, end := "SMOKE_BEGIN_"+id, "SMOKE_END_"+id
	from := c.shown.Len()
	line := "echo SMOKE_BEG''IN_" + id + "; " + command + "; echo SMOKE_EN''D_" + id + "\r"
	if err := c.lanes.Bulk(wire.SessionFrame([]byte(line))); err != nil {
		return "", err
	}
	for deadline := time.Now().Add(wait); ; {
		text := terminal.Plain(c.shown.String()[from:])
		if at := strings.Index(text, begin); at >= 0 {
			out := text[at+len(begin):]
			if stop := strings.Index(out, end); stop >= 0 {
				return strings.TrimSpace(out[:stop]), nil
			}
		}
		left := time.Until(deadline)
		if left <= 0 {
			return text, fmt.Errorf("%q did not end in %s", command, wait)
		}
		f, err := c.read(min(left, time.Second))
		if err != nil && err != errNothingArrived {
			return text, err
		}
		if f.method == "channel.close" {
			return text, fmt.Errorf("closed: %v", f.params["reason"])
		}
	}
}

func toFloat(v any) float64 {
	f, _ := v.(float64)
	return f
}
