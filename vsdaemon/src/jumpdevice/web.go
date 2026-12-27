package jumpdevice

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/ws"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/input"
)

// ---- a web page ----
//
// A switch's or a router's page cannot be served to the person's browser: from
// ViewScale's own address its scripts could act as them. So it is opened here,
// in a browser with no window, under an account that can do nothing, and only
// pictures leave it. Edge, Chrome and Chromium speak one protocol to be driven,
// so the only difference between them is where they are found.

// browserWait is how long a browser is given to start.
const browserWait = 20 * time.Second

// webSession is one browser showing one page.
type webSession struct {
	cmd *exec.Cmd
	// end ends the browser and everything it started.
	end     func()
	dir     string
	conn    *ws.Conn
	out     func([]byte)
	closed  func(error)
	next    atomic.Int64
	writing sync.Mutex
	once    sync.Once
	ending  atomic.Bool

	// What is done on the page: its size, where the pointer is, the buttons
	// and modifiers held, the last press for counting clicks, what is being
	// dragged, and the calls waiting for an answer.
	in                    sync.Mutex
	width, height         int
	x, y, lastX, lastY    float64
	buttons, mods, clicks int
	lastButton            string
	lastPress             time.Time
	drag                  json.RawMessage
	calls                 map[int64]chan json.RawMessage
	// home is the address the page opened at, which a URL typed without a
	// scheme or host is read against.
	home *url.URL
}

func openWeb(t Target, out func([]byte), closed func(error)) (Session, error) {
	browser, err := findBrowser()
	if err != nil {
		return nil, err
	}
	// A browser starts on the profile the last one left: one ended with
	// nobody on its page keeps its sign-ins for the next. The profile goes
	// only on Clear session, as vsdaemon stops (Terminal.EndBrowsers) and as it
	// starts (NewList), so a restart
	// signs the page out as it does an SSH login.
	dir := t.Browser
	EndLeftovers(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, wire.Failed("browser_not_started", "Browser start", "browser directory not created")
	}
	s := &webSession{dir: dir, out: out, closed: closed}
	fail := func(err error) (Session, error) {
		s.ending.Store(true)
		s.stop()
		return nil, err
	}
	notStarted := func(detail string) error { return wire.Failed("browser_not_started", "Browser start", detail) }
	if err := openToBrowser(dir); err != nil {
		return fail(notStarted("browser directory not opened to the browser"))
	}
	s.cmd = exec.Command(browser,
		"--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
		"--disable-sync", "--disable-extensions", "--disable-background-networking",
		"--disable-component-update", "--ignore-certificate-errors",
		"--user-data-dir="+dir, "--remote-debugging-port=0", "about:blank")
	if err := lowerRights(s.cmd, dir); err != nil {
		return fail(err)
	}
	if err := s.cmd.Start(); err != nil {
		return fail(notStarted(err.Error()))
	}
	s.end = holdTree(s.cmd)
	go func() {
		s.cmd.Wait()
		s.gone(wire.ErrDisconnected)
	}()
	page, err := s.pageSocket()
	if err != nil {
		return fail(notStarted("no DevTools page target"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), browserWait)
	defer cancel()
	s.conn, _, err = ws.Dial(ctx, page, nil)
	if err != nil {
		return fail(notStarted("DevTools WebSocket: " + err.Error()))
	}
	go s.read()
	s.home = Home(t)
	s.send("Page.enable", nil)
	// Everything it asks for is looked at, so a page reaches the web and
	// nothing on the Jump Server itself, and a new window opens in this one's whole tab, which is the one
	// being watched. A target naming one of the page's own frames -- an old
	// switch's menu loading into the frame beside it -- is left to that frame.
	s.send("Fetch.enable", map[string]any{"patterns": []map[string]any{{"urlPattern": "*"}}})
	s.send("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": newWindowsHere})
	// A drag of the page's own elements has no desktop to happen on, so it is
	// handed back here and carried by the pointer (move, press).
	s.send("Input.setInterceptDrags", map[string]any{"enabled": true})
	s.size(wire.PageSize(t.Cols, t.Rows))
	s.send("Page.navigate", map[string]any{"url": s.home.String()})
	s.send("Page.startScreencast", map[string]any{"format": "jpeg", "quality": 60, "everyNthFrame": 1})
	return s, nil
}

// pageSocket waits for the browser to say where it listens, and answers the
// address of its one page.
func (s *webSession) pageSocket() (string, error) {
	file := filepath.Join(s.dir, "DevToolsActivePort")
	for deadline := time.Now().Add(browserWait); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if s.ending.Load() {
			break
		}
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		port, _, _ := strings.Cut(string(b), "\n")
		port = strings.TrimSpace(port)
		if port == "" {
			continue
		}
		res, err := http.Get("http://127.0.0.1:" + port + "/json/list")
		if err != nil {
			continue
		}
		var targets []struct {
			Type string `json:"type"`
			URL  string `json:"webSocketDebuggerUrl"`
		}
		err = json.NewDecoder(res.Body).Decode(&targets)
		res.Body.Close()
		if err != nil {
			continue
		}
		for _, t := range targets {
			if t.Type == "page" && t.URL != "" {
				return t.URL, nil
			}
		}
	}
	return "", errors.New("no page")
}

func (s *webSession) send(method string, params any) { s.sendAs(s.next.Add(1), method, params) }

func (s *webSession) sendAs(id int64, method string, params any) {
	b, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		return
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	if s.conn != nil {
		s.conn.WriteMessage(ws.OpText, b)
	}
}

// read takes what the browser says: pictures to pass on, requests to allow,
// and dialogs nobody can answer from here.
func (s *webSession) read() {
	for {
		_, b, err := s.conn.ReadMessage()
		if err != nil {
			s.gone(wire.ErrDisconnected)
			return
		}
		var m struct {
			ID     int64           `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		switch m.Method {
		case "":
			s.answered(m.ID, m.Result)
		case "Input.dragIntercepted":
			// The page started dragging one of its own elements: from here on the
			// pointer carries it, and letting go drops it.
			var p struct {
				Data json.RawMessage `json:"data"`
			}
			if json.Unmarshal(m.Params, &p) == nil {
				s.in.Lock()
				s.drag = p.Data
				s.send("Input.dispatchDragEvent", map[string]any{"type": "dragEnter", "x": s.x, "y": s.y, "data": s.drag, "modifiers": s.mods})
				s.in.Unlock()
			}
		case "Page.screencastFrame":
			var p struct {
				Data      string `json:"data"`
				SessionID int    `json:"sessionId"`
			}
			if json.Unmarshal(m.Params, &p) != nil {
				continue
			}
			if jpeg, err := base64.StdEncoding.DecodeString(p.Data); err == nil {
				s.out(jpeg)
			}
			// Asked for after the last has gone, so a slow path gets fewer pictures.
			s.send("Page.screencastFrameAck", map[string]any{"sessionId": p.SessionID})
		case "Fetch.requestPaused":
			var p struct {
				RequestID string `json:"requestId"`
				Request   struct {
					URL string `json:"url"`
				} `json:"request"`
			}
			if json.Unmarshal(m.Params, &p) != nil {
				continue
			}
			if s.allowed(p.Request.URL) {
				s.send("Fetch.continueRequest", map[string]any{"requestId": p.RequestID})
			} else {
				s.send("Fetch.failRequest", map[string]any{"requestId": p.RequestID, "errorReason": "BlockedByClient"})
			}
		case "Page.javascriptDialogOpening":
			s.send("Page.handleJavaScriptDialog", map[string]any{"accept": true})
		case "Inspector.targetCrashed":
			s.gone(wire.ErrDisconnected)
			return
		}
	}
}

// Home is the address a Web Jump Device's page opens at: its protocol, host,
// port and path.
func Home(t Target) *url.URL {
	path := t.Path
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	home, err := url.Parse(t.Protocol + "://" + net.JoinHostPort(t.Address, strconv.Itoa(t.Port)) + path)
	if err != nil {
		return &url.URL{Scheme: t.Protocol, Host: net.JoinHostPort(t.Address, strconv.Itoa(t.Port)), Path: "/"}
	}
	return home
}

// Go sends the page to, typed as a person types it in an address bar, or
// back or forward in its history.
func (s *webSession) Go(to string) error {
	switch to {
	case "back", "forward":
		return s.step(map[string]int{"back": -1, "forward": 1}[to])
	case "":
		return wire.RefusedBy(wire.Required("no_to", "to"))
	}
	u, err := Address(s.home, to)
	if err != nil {
		return wire.RefusedBy(wire.MustBe("bad_url", "to", "an http or https URL"))
	}
	s.send("Page.navigate", map[string]any{"url": u})
	return nil
}

// step goes by back or forward in the page's history, as the browser's own
// buttons do: a script's history.back() skips entries the page reached with
// nobody clicking, which is every one sent here. At either end it does
// nothing.
func (s *webSession) step(by int) error {
	raw, err := s.call("Page.getNavigationHistory", nil)
	if err != nil {
		return wire.RefusedBy(err)
	}
	var history struct {
		CurrentIndex int `json:"currentIndex"`
		Entries      []struct {
			ID int `json:"id"`
		} `json:"entries"`
	}
	if json.Unmarshal(raw, &history) != nil {
		return nil
	}
	if at := history.CurrentIndex + by; at >= 0 && at < len(history.Entries) {
		s.send("Page.navigateToHistoryEntry", map[string]any{"entryId": history.Entries[at].ID})
	}
	return nil
}

// Address is to as an address bar reads it on the page at home: a path or
// query alone is on home's host, a host alone takes home's scheme, and
// anything else is as typed. Only http and https are opened.
func Address(home *url.URL, to string) (string, error) {
	to = strings.TrimSpace(to)
	if !strings.Contains(to, "://") && !strings.HasPrefix(to, "/") && !strings.HasPrefix(to, "?") && !strings.HasPrefix(to, "#") {
		to = home.Scheme + "://" + to
	}
	u, err := home.Parse(to)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("not an http or https URL")
	}
	return u.String(), nil
}

// allowed is whether the page may ask for u: anything on the web, from its
// own Device to a sign-in it is sent to, and nothing on the Jump Server's own
// disk or in the browser's own pages.
func (s *webSession) allowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "data", "blob", "about", "http", "https", "ws", "wss":
		return true
	}
	return false
}

// ---- what is done on the page ----
//
// The page takes what a desktop takes: the Screen's events, its Tools' and an
// agent's, read and capped as they are for a computer (input.Pointer), and
// done to the page as a person's mouse and keys would be. Positions are
// fractions of the picture, as they are on a desktop.

// Pointer is the page's pointer and keyboard.
func (s *webSession) Pointer() input.Injector {
	return input.Pointer{Move: s.move, Press: s.press, Scroll: s.scroll, Type: s.typeText,
		Known: func(part string) bool { _, ok := pageKey(part); return ok }, Key: s.key}
}

func (s *webSession) move(x, y float64) {
	s.in.Lock()
	defer s.in.Unlock()
	s.x, s.y = x*float64(s.width), y*float64(s.height)
	// Something dragged off the page's own elements is carried, not moved.
	if s.drag != nil {
		s.send("Input.dispatchDragEvent", map[string]any{"type": "dragOver", "x": s.x, "y": s.y, "data": s.drag, "modifiers": s.mods})
		return
	}
	s.send("Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": s.x, "y": s.y,
		"button": s.heldButton(), "buttons": s.buttons, "modifiers": s.mods})
}

// press is one button down or up. A press soon after another, of the same
// button and in the same place, is the next click of a double or triple click.
func (s *webSession) press(button string, down bool) {
	s.in.Lock()
	defer s.in.Unlock()
	bit := map[string]int{"left": 1, "right": 2, "middle": 4}[button]
	kind := "mouseReleased"
	if down {
		kind = "mousePressed"
		now := time.Now()
		if button == s.lastButton && now.Sub(s.lastPress) < 500*time.Millisecond && math.Abs(s.x-s.lastX) < 5 && math.Abs(s.y-s.lastY) < 5 {
			s.clicks++
		} else {
			s.clicks = 1
		}
		s.lastButton, s.lastPress, s.lastX, s.lastY = button, now, s.x, s.y
		s.buttons |= bit
	} else {
		s.buttons &^= bit
		if s.drag != nil && button == "left" {
			s.send("Input.dispatchDragEvent", map[string]any{"type": "drop", "x": s.x, "y": s.y, "data": s.drag, "modifiers": s.mods})
			s.drag = nil
		}
	}
	s.send("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": s.x, "y": s.y,
		"button": button, "buttons": s.buttons, "clickCount": max(s.clicks, 1), "modifiers": s.mods})
}

// heldButton is the button a move carries, which is what makes it a drag.
func (s *webSession) heldButton() string {
	switch {
	case s.buttons&1 != 0:
		return "left"
	case s.buttons&2 != 0:
		return "right"
	case s.buttons&4 != 0:
		return "middle"
	}
	return "none"
}

func (s *webSession) scroll(notch float64) {
	s.in.Lock()
	defer s.in.Unlock()
	s.send("Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": s.x, "y": s.y,
		"deltaX": 0, "deltaY": -notch * 100, "modifiers": s.mods})
}

// typeText types text a character at a time as keys, each down and up, as a
// keyboard does: Input.insertText fires no key events, and a page that reads
// them, a terminal or a VNC or KVM console in it, saw nothing typed. Every
// character a US keyboard types carries the key that types it, with Shift
// where that key needs it: a KVM console sends the key on as a scancode, and
// a symbol with no key reached it as nothing. A line break is Enter.
func (s *webSession) typeText(text string) {
	s.in.Lock()
	defer s.in.Unlock()
	for _, r := range text {
		if r == '\r' {
			continue
		}
		ch := string(r)
		k, _ := pageKey(strings.ToLower(ch))
		switch r {
		case '\n':
			k, ch = pageKeys["enter"], "\r"
		case ' ':
			k = pageKeys["space"]
		case '\t':
			k, ch = pageKeys["tab"], "\t"
		}
		name := k.key
		if r != '\n' && r != '\t' {
			name = string(r)
		}
		// A character typed with Shift has Shift pressed around it, as a
		// keyboard does, and not only flagged on it: a KVM console tracks
		// Shift by its own press and release, and typed 2 for @.
		_, _, shift := PageChar(r)
		pressShift := shift && s.mods&8 == 0
		mods := s.mods
		if shift {
			mods |= 8
		}
		if pressShift {
			s.send("Input.dispatchKeyEvent", map[string]any{"type": "rawKeyDown", "key": "Shift", "code": "ShiftLeft",
				"windowsVirtualKeyCode": 16, "nativeVirtualKeyCode": 16, "modifiers": mods})
		}
		s.send("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": name, "code": k.code, "text": ch, "unmodifiedText": ch,
			"windowsVirtualKeyCode": k.vk, "nativeVirtualKeyCode": k.vk, "modifiers": mods})
		s.send("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": name, "code": k.code,
			"windowsVirtualKeyCode": k.vk, "nativeVirtualKeyCode": k.vk, "modifiers": mods})
		if pressShift {
			s.send("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": "Shift", "code": "ShiftLeft",
				"windowsVirtualKeyCode": 16, "nativeVirtualKeyCode": 16, "modifiers": s.mods})
		}
	}
}

// key is one key down or up. Ctrl, Alt, Shift and Win are held on the keys
// pressed with them, since a page reads a combination off each key's own event.
func (s *webSession) key(part string, down bool) {
	k, _ := pageKey(part)
	s.in.Lock()
	defer s.in.Unlock()
	if bit := modifierBits[k.key]; bit != 0 {
		if down {
			s.mods |= bit
		} else {
			s.mods &^= bit
		}
	}
	name, text, kind := k.key, "", "keyUp"
	if len([]rune(name)) == 1 && s.mods&8 != 0 {
		name = strings.ToUpper(name)
	}
	if down {
		kind = "rawKeyDown"
		// A key that writes something writes it only on its own or with Shift.
		if k.text != "" && s.mods&7 == 0 {
			kind, text = "keyDown", k.text
			if len([]rune(name)) == 1 {
				text = name
			}
		}
	}
	s.send("Input.dispatchKeyEvent", map[string]any{"type": kind, "key": name, "code": k.code, "text": text, "unmodifiedText": text,
		"windowsVirtualKeyCode": k.vk, "nativeVirtualKeyCode": k.vk, "modifiers": s.mods})
}

// The bits a page reads for each modifier held.
var modifierBits = map[string]int{"Alt": 1, "Control": 2, "Meta": 4, "Shift": 8}

// cdpKey is a key as a page knows it.
type cdpKey struct {
	key, code string
	vk        int
	text      string
}

var pageKeys = map[string]cdpKey{
	"enter": {"Enter", "Enter", 13, "\r"}, "return": {"Enter", "Enter", 13, "\r"},
	"tab": {"Tab", "Tab", 9, ""}, "escape": {"Escape", "Escape", 27, ""}, "esc": {"Escape", "Escape", 27, ""},
	"backspace": {"Backspace", "Backspace", 8, ""}, "delete": {"Delete", "Delete", 46, ""}, "del": {"Delete", "Delete", 46, ""},
	"insert": {"Insert", "Insert", 45, ""}, "home": {"Home", "Home", 36, ""}, "end": {"End", "End", 35, ""},
	"pageup": {"PageUp", "PageUp", 33, ""}, "pagedown": {"PageDown", "PageDown", 34, ""},
	"up": {"ArrowUp", "ArrowUp", 38, ""}, "down": {"ArrowDown", "ArrowDown", 40, ""},
	"left": {"ArrowLeft", "ArrowLeft", 37, ""}, "right": {"ArrowRight", "ArrowRight", 39, ""},
	"space": {" ", "Space", 32, " "},
	"ctrl":  {"Control", "ControlLeft", 17, ""}, "control": {"Control", "ControlLeft", 17, ""},
	"alt": {"Alt", "AltLeft", 18, ""}, "shift": {"Shift", "ShiftLeft", 16, ""},
	"win": {"Meta", "MetaLeft", 91, ""}, "meta": {"Meta", "MetaLeft", 91, ""}, "cmd": {"Meta", "MetaLeft", 91, ""}, "super": {"Meta", "MetaLeft", 91, ""},
	"capslock": {"CapsLock", "CapsLock", 20, ""}, "printscreen": {"PrintScreen", "PrintScreen", 44, ""},
	"menu": {"ContextMenu", "ContextMenu", 93, ""},
}

// pageKey is the key for a part of a key's name as a Device is sent it:
// "enter", "ctrl", "f5", "a".
func pageKey(part string) (cdpKey, bool) {
	if k, ok := pageKeys[part]; ok {
		return k, true
	}
	if n, err := strconv.Atoi(strings.TrimPrefix(part, "f")); err == nil && strings.HasPrefix(part, "f") && n >= 1 && n <= 24 {
		name := "F" + strconv.Itoa(n)
		return cdpKey{name, name, 111 + n, ""}, true
	}
	r := []rune(part)
	if len(r) != 1 {
		return cdpKey{}, false
	}
	c := r[0]
	switch {
	case c >= 'a' && c <= 'z':
		up := strings.ToUpper(part)
		return cdpKey{part, "Key" + up, int(up[0]), part}, true
	case c >= '0' && c <= '9':
		return cdpKey{part, "Digit" + part, int(c), part}, true
	}
	if u, ok := pageSymbols[c]; ok {
		return cdpKey{part, u.code, u.vk, part}, true
	}
	return cdpKey{part, "", 0, part}, true
}

// PageChar is the key that types r on a US keyboard, as a page knows it, and
// whether Shift is held for it.
func PageChar(r rune) (code string, vk int, shift bool) {
	k, _ := pageKey(strings.ToLower(string(r)))
	return k.code, k.vk, unicode.IsUpper(r) || pageSymbols[r].shift
}

// pageSymbol is the key on a US keyboard that types a symbol, as a page
// knows it, and whether Shift is held for it. RDP's are scancodes (usKeys).
type pageSymbol struct {
	code  string
	vk    int
	shift bool
}

// pageSymbols is every symbol a US keyboard types, by its key: each pair is a
// key's character and its character with Shift.
var pageSymbols = func() map[rune]pageSymbol {
	keys := map[rune]pageSymbol{}
	for _, k := range []struct {
		pair string
		code string
		vk   int
	}{
		{"`~", "Backquote", 192}, {"-_", "Minus", 189}, {"=+", "Equal", 187},
		{"[{", "BracketLeft", 219}, {"]}", "BracketRight", 221}, {`\|`, "Backslash", 220},
		{";:", "Semicolon", 186}, {`'"`, "Quote", 222},
		{",<", "Comma", 188}, {".>", "Period", 190}, {"/?", "Slash", 191},
		{"1!", "Digit1", 49}, {"2@", "Digit2", 50}, {"3#", "Digit3", 51}, {"4$", "Digit4", 52},
		{"5%", "Digit5", 53}, {"6^", "Digit6", 54}, {"7&", "Digit7", 55}, {"8*", "Digit8", 56},
		{"9(", "Digit9", 57}, {"0)", "Digit0", 48},
	} {
		r := []rune(k.pair)
		keys[r[0]] = pageSymbol{k.code, k.vk, false}
		keys[r[1]] = pageSymbol{k.code, k.vk, true}
	}
	return keys
}()

// Selected is what is selected on the page, which is what a computer's
// clipboard would hold once it was copied: the page's own clipboard is shut
// in a browser nobody sees.
func (s *webSession) Selected() (string, error) {
	raw, err := s.call("Runtime.evaluate", map[string]any{"returnByValue": true, "expression": `(()=>{
		const a=document.activeElement;
		if(a&&typeof a.selectionStart==='number'&&typeof a.value==='string')return a.value.slice(a.selectionStart,a.selectionEnd);
		return String(getSelection())})()`})
	if err != nil {
		return "", err
	}
	var r struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	json.Unmarshal(raw, &r)
	return r.Result.Value, nil
}

// Elements reads the page's visible interactive and labeled DOM elements over
// CDP, returning normalized 0..1 center coordinates ready for screen.use.
func (s *webSession) Elements() (wire.ScreenReadResult, error) {
	raw, err := s.call("Runtime.evaluate", map[string]any{"returnByValue": true, "expression": `(()=>{
		const vw=window.innerWidth||0,vh=window.innerHeight||0,max=400,clip=s=>String(s||'').replace(/\s+/g,' ').trim().slice(0,200);
		const r4=v=>Math.round(v*10000)/10000;
		const roleOf=el=>{
			const r=el.getAttribute('role');if(r)return r.toLowerCase();
			const t=el.tagName.toLowerCase();
			if(t==='a')return 'link';
			if(t==='button'||t==='summary')return 'button';
			if(t==='textarea')return 'textbox';
			if(t==='select')return 'combobox';
			if(t==='input'){const ty=(el.type||'text').toLowerCase();if(ty==='checkbox')return 'checkbox';if(ty==='radio')return 'radio';if(ty==='password')return 'password';if(ty==='button'||ty==='submit'||ty==='reset')return 'button';return 'textbox';}
			if(/^h[1-6]$/.test(t))return 'heading';
			if(t==='label')return 'label';
			return 'text';
		};
		const sel='a[href],button,input,textarea,select,summary,[role],h1,h2,h3,h4,h5,h6,label,[tabindex]';
		const out=[];let truncated=false;const active=document.activeElement;
		for(const el of document.querySelectorAll(sel)){
			if(out.length>=max){truncated=true;break;}
			const st=getComputedStyle(el);
			if(st.display==='none'||st.visibility==='hidden'||parseFloat(st.opacity)===0)continue;
			const b=el.getBoundingClientRect();
			if(b.width<=0||b.height<=0||vw<=0||vh<=0)continue;
			const cx=(b.left+b.width/2)/vw,cy=(b.top+b.height/2)/vh;
			if(cx<0||cx>1||cy<0||cy>1)continue;
			const role=roleOf(el);
			const name=clip(el.getAttribute('aria-label')||el.getAttribute('title')||el.getAttribute('placeholder')||(el.tagName==='INPUT'?el.value&&role==='button'?el.value:'':el.innerText));
			let value='';
			if(role==='textbox'||role==='combobox')value=clip(el.value);
			if(value===name)value='';
			if(!name&&!value&&role==='text')continue;
			const item={role,x:r4(cx),y:r4(cy),w:r4(b.width/vw),h:r4(b.height/vh)};
			if(name)item.name=name;
			if(value)item.value=value;
			if(el===active)item.focused=true;
			if(role==='checkbox'||role==='radio')item.checked=Boolean(el.checked);
			out.push(item);
		}
		return JSON.stringify({width:vw,height:vh,elements:out,truncated});
	})()`})
	if err != nil {
		return wire.ScreenReadResult{}, err
	}
	var r struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return wire.ScreenReadResult{}, err
	}
	var out wire.ScreenReadResult
	if err := json.Unmarshal([]byte(r.Result.Value), &out); err != nil {
		return wire.ScreenReadResult{}, err
	}
	if out.Elements == nil {
		out.Elements = []wire.ScreenElement{}
	}
	return out, nil
}

// Paste is text pasted onto the page, where whatever has the keyboard takes it.
func (s *webSession) Paste(text string) { s.typeText(text) }

// call is a call the browser answers, waited for a few seconds.
func (s *webSession) call(method string, params any) (json.RawMessage, error) {
	id := s.next.Add(1)
	answer := make(chan json.RawMessage, 1)
	s.in.Lock()
	if s.calls == nil {
		s.calls = map[int64]chan json.RawMessage{}
	}
	s.calls[id] = answer
	s.in.Unlock()
	defer func() {
		s.in.Lock()
		delete(s.calls, id)
		s.in.Unlock()
	}()
	s.sendAs(id, method, params)
	select {
	case r := <-answer:
		return r, nil
	case <-time.After(5 * time.Second):
		return nil, wire.NoResponse("did_not_answer", "Browser")
	}
}

// answered is the browser's answer to a call, for whoever waits on it.
func (s *webSession) answered(id int64, result json.RawMessage) {
	s.in.Lock()
	answer := s.calls[id]
	s.in.Unlock()
	if answer != nil {
		answer <- result
	}
}

func (s *webSession) Write([]byte) error { return nil }

// Resize is the page's size, in pixels here, not in characters.
// newWindowsHere runs in every frame of the page before its own scripts: what
// would open a new window -- window.open, a link with a target -- opens in
// the tab being watched instead, and a target that names a frame of the page
// (or _self, _parent, _top) goes where the page meant it to.
const newWindowsHere = `(()=>{
	const frameNamed=(n,w=top)=>{
		try{for(let i=0;i<w.frames.length;i++){const f=w.frames[i];if(f.name===n)return f;const d=frameNamed(n,f);if(d)return d}}catch(e){}
		return null;
	};
	const placeOf=n=>{
		if(!n||n==='_self')return window;
		if(n==='_parent')return parent;
		if(n==='_top')return top;
		return n.charAt(0)==='_'?top:(frameNamed(n)||top);
	};
	window.open=(u,n)=>{const w=placeOf(n);if(u)w.location.href=u;return w};
	addEventListener('click',e=>{
		const a=e.target.closest&&e.target.closest('a[target]');
		if(a&&placeOf(a.target)===top&&a.target!=='_top'){a.target='_top'}
	},true);
})()`

// Resize changes nothing: the page keeps the size it opened at.
func (s *webSession) Resize(int, int) {}

// size gives the page the one size it keeps.
func (s *webSession) size(width, height int) {
	s.in.Lock()
	s.width, s.height = width, height
	s.in.Unlock()
	s.send("Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": height, "deviceScaleFactor": 1, "mobile": false})
}

// gone is the browser ending by itself.
func (s *webSession) gone(why error) {
	if s.ending.Load() {
		return
	}
	s.stop()
	s.closed(why)
}

func (s *webSession) Close() {
	s.ending.Store(true)
	s.stop()
}

// stop ends the browser. Its profile stays for the next, until Clear session
// or vsdaemon starting deletes it.
func (s *webSession) stop() {
	s.once.Do(func() {
		s.writing.Lock()
		if s.conn != nil {
			s.conn.Close(1000, "")
		}
		s.writing.Unlock()
		if s.end != nil {
			s.end()
		}
	})
}

// browserIn is the first of paths that exists.
func browserIn(paths []string) (string, bool) {
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return p, true
		}
	}
	return "", false
}

var errNoBrowser = wire.FeatureUnavailable("no_browser", "Web Jump Device", "no Chromium-based browser installed")
