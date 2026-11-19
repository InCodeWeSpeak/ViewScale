package main

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/direct"
	"archive/zip"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"io"
	"math"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/tests/viewer"
)

// The Connect page's features on each lab Device, wherever a program can
// judge the result: the
// channel and its keys, the screen and its pace, input, the clipboard, chat,
// files, commands, the direct path dropping, Elevate, sound, an agent's
// instructions, what is logged where, the limits, the Device's own switches,
// speed against the last run, and a service restart. Each Device is checked in
// turn, since several of these count what is open on it. Everything changed is
// put back, pass or fail.
func connectSuite(s *session) {
	const suite = "connect"
	check(suite, "T19: the join scripts answer a live code, and the join page offers no download", func() error { return joinPage(s) })
	check(suite, "T2: an installed Device on a signed-in GNOME Wayland desktop sends its picture, not black", func() error { return waylandPicture(s) })
	list, err := labDevices(s)
	if err != nil {
		check(suite, "the lab Devices", func() error { return err })
		return
	}
	for _, n := range list {
		label := n.Name
		if !n.Online {
			check(suite, label, func() error { return skip("offline") })
			continue
		}
		a := &connect{s: s, n: n}
		check(suite, label+": its computer over ssh: the service, its copy and its data folder", func() error {
			l, err := labOf(n)
			if err != nil {
				return err
			}
			a.lab = l
			return note(fmt.Sprintf("%s, %s", l.service, l.data))
		})
		t := func(name string, test func() error) { check(suite, label+": "+name, test) }
		t("T1: the channel opens in 2s, direct in 2s, a picture in 3s", a.opening)
		t("T1: fresh keys per channel, neither the Device's own", a.keys)
		t("T1: the channel's word carries STUN alone", a.stunOnly)
		t("T1: one visit is one connect 101 row, and People has this account once", a.oneVisit)
		t("T2: pause stops pictures within 1s, and chat, files and commands answer", a.pause)
		t("T2: a screen id with backslashes is picked", a.screenIDs)
		t("T2: a screen that changes size is sent at its new size, and back", a.resized)
		t("T2: unanswered, no more pictures come than were asked for", a.pace)
		t("T2: Pause then Play on one channel is back to its rate within 2s", a.pausePlay)
		t("T2: two viewers both see the screen, and one stopping leaves the other", a.twoViewers)
		t("T2: frame rate and bytes, by width, path and viewer delay", a.frameRates)
		t("T2: latency, the network against the app: a ping idle and under pictures, a key to its picture", a.latency)
		t("T2: routes compared: direct on the LAN, the app server alone, direct across the internet", a.routes)
		t("T3: input is taken where Screen Control allows it, refused where it is off", a.input)
		t("T5: the clipboard is written and read back the same", a.clipboard)
		t("T6: chat comes back within 1s, a second line within 0.5s is too fast, another channel is not", a.chat)
		t("T7: Files: the top of the disk, into and out of a folder, junctions", a.filesBrowse)
		t("T7: a file goes up and comes back, and is gone after delete", a.filesRoundTrips)
		t("T7: one download at a time, an unwritable folder refused, and the window kept", a.filesLimits)
		t("T7: a folder comes down as a zip, without its link, and leaves no temporary file", a.filesFolder)
		t("T8: the Terminal is one shell: what one types the other sees, a late joiner sees the screen, and it outlives them", a.terminal)
		t("T8: the Terminal as the Policy says: off is refused not_allowed, and an agent's text over 8 KB is refused", a.refusedTerminal)
		t("T9: the direct path dropping ends the transfer on it, and the channel carries on", a.directDrop)
		t("T16: Elevate as the Policy says: already elevated, not a session, and an agent's refusals", a.elevate)
		t("T17: sound starts at 24000, in whole blocks, stops, and a second listener carries on", a.sound)
		t("T21: instructions hands over every instruction, and a changed line is read again", a.instructions)
		t("T22: a marker sent every way is in no table, and the Device's log says what it should", a.logged)
		t("T23: 16 connections of every kind, the 8 MB message and the 8 KB text", a.limits)
		t("T18: 60 MB each way and a clipboard ask, direct and through the app server", a.speed)
		t("T10: a restart: a new channel works, what ran is gone, and the log says Started once", a.restart)
		t("T24: after that restart, every session's tray can be asked", a.trays)
		if *idle {
			t("T15: a quiet channel stays twelve minutes and a silent one goes as Idle.", a.idle)
		}
	}
}

type connect struct {
	s   *session
	n   device
	lab *lab
}

// needLab is the computer over ssh, or a skip naming why there is none.
func (a *connect) needLab() error {
	if a.lab == nil {
		return skip("no ssh to " + a.n.Name)
	}
	return nil
}

// ---- T1 ----

func (a *connect) opening() error {
	at := time.Now()
	return a.s.channel(a.n, func(c *channel) error {
		opened := time.Since(at)
		if opened > 2*time.Second {
			return fmt.Errorf("the channel took %s to open", opened.Round(time.Millisecond))
		}
		started := time.Now()
		direct := c.goDirect(15 * time.Second)
		tookDirect := time.Since(started)
		said := fmt.Sprintf("open %dms, direct %dms", opened.Milliseconds(), tookDirect.Milliseconds())
		screen, err := c.screenIfAny()
		if err != nil {
			return err
		}
		if screen {
			pictured := time.Now()
			if err := c.picture(3 * time.Second); err != nil {
				return fmt.Errorf("first picture: %v", err)
			}
			said += fmt.Sprintf(", picture %dms", time.Since(pictured).Milliseconds())
		} else {
			said += ", no desktop"
		}
		if direct != nil {
			return warn(said + "; " + direct.Error())
		}
		if tookDirect > 2*time.Second {
			return fmt.Errorf("%s: direct over 2s", said)
		}
		return note(said)
	})
}

// opened is a channel's word that it opened, as the app server passes it on.
type opened struct {
	ChannelID string `json:"channelId"`
	Sealed    bool   `json:"sealed"`
	DeviceKey string `json:"deviceKey"`
	// What this channel's audience may do now, each off, prompt or allow: a
	// prompt already allowed this session reads allow.
	Commands   string `json:"commands"`
	View       string `json:"view"`
	Control    string `json:"control"`
	Files      string `json:"files"`
	Elevate    string `json:"elevate"`
	ICEServers []struct {
		URLs []string `json:"urls"`
	} `json:"ice_servers"`
}

// openWord opens a channel only as far as its word that it opened, and closes
// it: what the page reads first.
func (a *connect) openWord() (opened, error) {
	var o opened
	h := http.Header{}
	h.Set("Cookie", a.s.caller.cookie)
	h.Set("Origin", *appServer)
	key := make([]byte, 32)
	rand.Read(key)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	address := strings.Replace(*appServer, "http", "ws", 1) + "/api/devices/" + a.n.ID + "/connect?" +
		url.Values{"viewerKey": {wire.B64.EncodeToString(x25519Public(key))}}.Encode()
	conn, _, err := ws.Dial(ctx, address, h)
	if err != nil {
		return o, err
	}
	a.s.mu.Lock()
	a.s.channels++
	a.s.mu.Unlock()
	defer conn.Close(1000, "closed")
	for {
		kind, payload, err := conn.ReadMessage()
		if err != nil {
			return o, err
		}
		if kind != ws.OpText {
			continue
		}
		var said struct {
			Method string `json:"method"`
			Params opened `json:"params"`
		}
		json.Unmarshal(payload, &said)
		if said.Method != "channel.open.ok" {
			return o, fmt.Errorf("the channel answered %s", said.Method)
		}
		return said.Params, nil
	}
}

func (a *connect) keys() error {
	first, err := a.openWord()
	if err != nil {
		return err
	}
	second, err := a.openWord()
	if err != nil {
		return err
	}
	switch {
	case !first.Sealed || !second.Sealed:
		return errors.New("a channel opened unsealed")
	case first.DeviceKey == "" || first.DeviceKey == second.DeviceKey:
		return fmt.Errorf("two channels got the Device keys %.8s… and %.8s…", first.DeviceKey, second.DeviceKey)
	}
	return nil
}

// stunOnly is a client's ICE servers: STUN URLs alone, or none, on an app server
// with no STUN_URLS.
func (a *connect) stunOnly() error {
	o, err := a.openWord()
	if err != nil {
		return err
	}
	var urls []string
	for _, s := range o.ICEServers {
		for _, u := range s.URLs {
			if !strings.HasPrefix(u, "stun:") {
				return fmt.Errorf("the viewer was handed %s", u)
			}
			urls = append(urls, u)
		}
	}
	if len(urls) == 0 {
		return note("no STUN URL")
	}
	return note(strings.Join(urls, ", "))
}

// auditMark is the newest row in the trail, which rows after it are newer
// than: by id, since this computer's clock is not the app server's.
func auditMark(s *session) (float64, error) {
	got, err := s.want(200, "GET", "/api/audit?limit=1", nil)
	if err != nil {
		return 0, err
	}
	rows := firstList(got)
	if len(rows) == 0 {
		return 0, nil
	}
	return toFloat(rows[0].(map[string]any)["id"]), nil
}

// trailSince is the rows after mark on one Session.
func trailSince(s *session, mark float64, session string) ([]map[string]any, error) {
	time.Sleep(2 * time.Second)
	got, err := s.want(200, "GET", fmt.Sprintf("/api/audit?connection_id=%s&limit=200", session), nil)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, raw := range firstList(got) {
		r := raw.(map[string]any)
		if toFloat(r["id"]) > mark {
			out = append(out, r)
		}
	}
	return out, nil
}

func (a *connect) oneVisit() error {
	mark, err := auditMark(a.s)
	if err != nil {
		return err
	}
	var mine int
	err = a.s.channel(a.n, func(c *channel) error {
		said, err := c.await("channel.people", 10*time.Second)
		if err != nil {
			return err
		}
		for _, raw := range firstListOf(said["people"]) {
			if p := raw.(map[string]any); p["user_id"] == a.s.userID && p["client"] == "browser" {
				mine++
			}
		}
		// Files, chat, a command, the screen paused and back, Files again.
		if _, err := c.request("files.list", map[string]any{"path": ""}, 10*time.Second); err != nil {
			return err
		}
		if err := c.chatRound(); err != nil {
			return err
		}
		if _, err := c.runCommand("hostname", 20*time.Second); err != nil {
			return err
		}
		screen, err := c.screenIfAny()
		if err != nil {
			return err
		}
		if screen {
			c.send("screen.stop", map[string]any{})
			if err := c.screenStart(); err != nil {
				return err
			}
		}
		_, err = c.request("files.list", map[string]any{"path": ""}, 10*time.Second)
		return err
	})
	if err != nil {
		return err
	}
	rows, err := trailSince(a.s, mark, a.s.id)
	if err != nil {
		return err
	}
	opened := 0
	for _, r := range rows {
		path := fmt.Sprint(r["path"])
		if strings.Contains(path, "/connect") {
			if !strings.HasSuffix(path, "/devices/"+a.n.ID+"/connect") || fmt.Sprint(r["status"]) != "101" {
				return fmt.Errorf("a row on %s %v", path, r["status"])
			}
			opened++
		}
	}
	if opened != 1 {
		return fmt.Errorf("%d connect rows for one visit", opened)
	}
	if mine != 1 {
		return warn(fmt.Sprintf("People lists this account's browser %d times: another page of this account is open on the Device", mine))
	}
	return nil
}

// ---- T2 ----

func (a *connect) pause() error {
	return a.s.channel(a.n, func(c *channel) error {
		if err := c.screenStart(); err != nil {
			return err
		}
		if err := c.picture(15 * time.Second); err != nil {
			return err
		}
		if err := c.send("screen.stop", map[string]any{}); err != nil {
			return err
		}
		stopped := time.Now()
		// Chat makes the screen change where somebody is signed in, so a picture
		// after the stop would show.
		if err := c.chatRound(); err != nil {
			return err
		}
		list, err := c.call("files.list", map[string]any{"path": ""})
		if err != nil {
			return err
		}
		late := 0
		listed := false
		for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
			f, err := c.read(time.Until(until))
			if err != nil {
				break
			}
			if f.kind == wire.FramePicture && f.at.Sub(stopped) > time.Second {
				late++
			}
			listed = listed || f.reply && f.id == list && f.failed() == nil
		}
		if late > 0 {
			return fmt.Errorf("%d pictures more than a second after the stop", late)
		}
		if !listed {
			return errors.New("Files did not answer while paused")
		}
		if _, err := c.runCommand("hostname", 20*time.Second); err != nil {
			return fmt.Errorf("a command while paused: %v", err)
		}
		// Play brings the picture back.
		if err := c.screenStart(); err != nil {
			return err
		}
		return c.picture(10 * time.Second)
	})
}

func (a *connect) screenIDs() error {
	return a.s.channel(a.n, func(c *channel) error {
		if err := c.screenStart(); err != nil {
			return err
		}
		listed, err := c.request("channel.screens", map[string]any{}, 10*time.Second)
		if codeOf(err) != 0 {
			return skip(err.Error())
		}
		if err != nil {
			return err
		}
		var ids []string
		for _, raw := range firstListOf(listed["screens"]) {
			ids = append(ids, fmt.Sprint(raw.(map[string]any)["id"]))
		}
		if len(ids) == 0 {
			return errors.New("no screen listed")
		}
		was := fmt.Sprint(listed["chosen"])
		// Picked as the page picks it, and put back after: the capture is
		// everybody's.
		defer c.call("channel.screens", map[string]any{"chosen": was})
		picked, err := c.request("channel.screens", map[string]any{"chosen": ids[0]}, 10*time.Second)
		if codeOf(err) != 0 {
			return fmt.Errorf("picking %q refused: %v", ids[0], err)
		}
		if err != nil {
			return err
		}
		if fmt.Sprint(picked["chosen"]) != ids[0] {
			return fmt.Errorf("picking %q answered chosen %v", ids[0], picked["chosen"])
		}
		if a.n.OS == "windows" && !strings.Contains(ids[0], `\`) {
			return fmt.Errorf("a Windows screen id without a backslash: %q", ids[0])
		}
		refused, err := c.request("channel.screens", map[string]any{"chosen": `\\.\NOSUCH9`}, 10*time.Second)
		if codeOf(err) == 0 && err != nil {
			return err
		}
		if err == nil || reasonOf(err) != "no_such_screen" {
			return fmt.Errorf("a made-up screen answered %v, %v", refused, err)
		}
		return note(fmt.Sprintf("screens %q", ids))
	})
}

// turnScript turns the screen, which changes its size where a virtual display
// offers one resolution. Only the session on the console can, so it runs there,
// as a scheduled task of whoever is signed in.
const turnScript = `param([int]$turn)
Add-Type @"
using System; using System.Runtime.InteropServices;
[StructLayout(LayoutKind.Sequential,CharSet=CharSet.Unicode)]
public struct DEVMODE {
  [MarshalAs(UnmanagedType.ByValTStr,SizeConst=32)] public string name;
  public short specVersion, driverVersion, size, driverExtra;
  public int fields, x, y, orientation, fixedOutput;
  public short color, duplex, yResolution, ttOption, collate;
  [MarshalAs(UnmanagedType.ByValTStr,SizeConst=32)] public string form;
  public short logPixels;
  public int bits, width, height, flags, frequency, icmMethod, icmIntent, mediaType, ditherType, reserved1, reserved2, panningWidth, panningHeight;
}
public static class Display {
  [DllImport("user32.dll",CharSet=CharSet.Unicode)] public static extern int EnumDisplaySettings(IntPtr device,int mode,ref DEVMODE m);
  [DllImport("user32.dll",CharSet=CharSet.Unicode)] public static extern int ChangeDisplaySettings(ref DEVMODE m,int flags);
}
"@
$m = New-Object DEVMODE
$m.size = [Runtime.InteropServices.Marshal]::SizeOf($m)
[void][Display]::EnumDisplaySettings([IntPtr]::Zero,-1,[ref]$m)
if (($m.orientation % 2) -ne ($turn % 2)) { $w = $m.width; $m.width = $m.height; $m.height = $w }
$m.orientation = $turn; $m.fields = 0x180080
exit [Display]::ChangeDisplaySettings([ref]$m,0)
`

// turnScreen turns the console's screen, 1 being a quarter turn and 0 upright,
// and answers what Windows said, 0 being done.
func (a *connect) turnScreen(turn int) (string, error) {
	out, err := a.lab.powershell(fmt.Sprintf(`$f = 'C:\Users\Public\vs-turn.ps1'; `+
		`[IO.File]::WriteAllBytes($f, [Convert]::FromBase64String('%s')); `+
		`$who = (Get-CimInstance Win32_ComputerSystem).UserName; `+
		`$do = New-ScheduledTaskAction -Execute powershell.exe -Argument ('-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File ' + $f + ' %d'); `+
		`$as = New-ScheduledTaskPrincipal -UserId $who -LogonType Interactive; `+
		`Register-ScheduledTask -TaskName vs-turn -Action $do -Principal $as -Force | Out-Null; `+
		`Start-ScheduledTask -TaskName vs-turn; Start-Sleep -Seconds 1; `+
		`for ($i = 0; $i -lt 60 -and (Get-ScheduledTask -TaskName vs-turn).State -ne 'Ready'; $i++) { Start-Sleep -Milliseconds 500 }; `+
		`(Get-ScheduledTaskInfo -TaskName vs-turn).LastTaskResult; `+
		`Unregister-ScheduledTask -TaskName vs-turn -Confirm:$false; Remove-Item $f`,
		base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(turnScript, "\r\n", "\n"))), turn))
	return strings.TrimSpace(out), err
}

// resized changes the screen's size under a viewer: the old size kept after the
// change leaves the new desktop in a corner of the old picture and the pointer
// off from what is drawn.
func (a *connect) resized() error {
	if a.n.OS != "windows" {
		return skip("Windows only")
	}
	return a.s.channel(a.n, func(c *channel) error {
		if err := c.screenStart(); err != nil {
			return err
		}
		sized := func(want func(w, h int) bool) (int, int, error) {
			if err := c.ask(5); err != nil {
				return 0, 0, err
			}
			for until := time.Now().Add(15 * time.Second); time.Now().Before(until); {
				f, err := c.read(time.Until(until))
				if err != nil {
					return 0, 0, err
				}
				if !c.askAgain(f, nil) {
					continue
				}
				if w, h := sizeOf(f.body); want(w, h) {
					return w, h, nil
				}
			}
			return 0, 0, errors.New("no picture at that size in 15s")
		}
		was, high, err := sized(func(w, h int) bool { return w > 0 })
		if err != nil {
			return err
		}
		said, err := a.turnScreen(1)
		if err != nil {
			return err
		}
		if said != "0" {
			return skip("the screen stayed: Windows answered " + said)
		}
		defer a.turnScreen(0)
		if _, _, err := sized(func(w, h int) bool { return w == high && h == was }); err != nil {
			return fmt.Errorf("%dx%d to %dx%d: %v", was, high, high, was, err)
		}
		if _, err := a.turnScreen(0); err != nil {
			return err
		}
		if _, _, err := sized(func(w, h int) bool { return w == was && h == high }); err != nil {
			return fmt.Errorf("back to %dx%d: %v", was, high, err)
		}
		return note(fmt.Sprintf("%dx%d, %dx%d and back", was, high, high, was))
	})
}

// sizeOf is the size of a picture, or 0 for one that does not read.
func sizeOf(body []byte) (int, int) {
	// A picture of tiles says the whole picture's size first.
	if bytes.HasPrefix(body, []byte("VST1")) {
		if len(body) < 8 {
			return 0, 0
		}
		return int(binary.BigEndian.Uint16(body[4:])), int(binary.BigEndian.Uint16(body[6:]))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// widthOf is the width of a picture, or 0 for one that does not read.
func widthOf(body []byte) int {
	w, _ := sizeOf(body)
	return w
}

// waylandPicture opens the screen of -wayland, a Device installed for the
// computer on a GNOME Wayland desktop with somebody signed in, and fails when
// what comes is black or one flat colour, or when the screen says it is asleep.
// A root service capturing such a desktop itself gets black frames; it has to
// ask the copy it runs in that session. A Device not in -devices is skipped.
func waylandPicture(s *session) error {
	if !allowedNames()[*wayland] {
		return skip(*wayland + " is not in -devices")
	}
	list, err := labDevices(s)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(n device) bool { return n.Name == *wayland })
	if i < 0 {
		return skip(*wayland + " is not joined")
	}
	n := list[i]
	if !n.Online {
		return skip(n.Name + " is offline")
	}
	return s.channel(n, func(c *channel) error {
		if err := c.screenStart(); err != nil {
			return err
		}
		var screen *image.RGBA
		pictures := 0
		for deadline := time.Now().Add(8 * time.Second); pictures < 3 && time.Now().Before(deadline); {
			f, err := c.read(time.Until(deadline))
			if errors.Is(err, errNothingArrived) {
				break
			}
			if err != nil {
				return err
			}
			switch {
			case f.Method == "channel.status" && f.Params["note"] == "Display is asleep.":
				return errors.New("the screen said it is asleep on a signed-in desktop")
			case f.Method == "screen.stopped" || f.Method == "channel.close":
				return fmt.Errorf("%s: %v", f.Method, f.Params["reason"])
			case f.kind == wire.FramePicture:
				if screen, err = drawPicture(screen, f.body); err != nil {
					return err
				}
				pictures++
				// Taken a second apart, as a desktop that is drawn late is still drawn.
				time.Sleep(time.Second)
				c.ask(1)
			}
		}
		if screen == nil {
			return errors.New("no picture in 8s")
		}
		lit, spread := lightness(screen)
		said := fmt.Sprintf("%dx%d, pictures %d: %.1f%% not dark, spread %.1f",
			screen.Bounds().Dx(), screen.Bounds().Dy(), pictures, lit*100, spread)
		// A dark wallpaper is still a picture: the bar, its clock and its icons
		// are lit. Black, or one colour edge to edge, is no picture.
		if lit < 0.005 || spread < 2 {
			return errors.New("blank: " + said)
		}
		return note(said)
	})
}

// drawPicture puts a picture on the screen as the page does: a whole JPEG is
// the screen, and VST1 tiles are drawn over the one before.
func drawPicture(screen *image.RGBA, body []byte) (*image.RGBA, error) {
	if !bytes.HasPrefix(body, []byte("VST1")) {
		whole, _, err := image.Decode(bytes.NewReader(body))
		if err != nil {
			return screen, fmt.Errorf("a picture did not decode: %v", err)
		}
		screen = image.NewRGBA(whole.Bounds())
		draw.Draw(screen, screen.Bounds(), whole, whole.Bounds().Min, draw.Src)
		return screen, nil
	}
	if len(body) < 10 {
		return screen, errors.New("a picture of tiles is cut short")
	}
	w, h := int(binary.BigEndian.Uint16(body[4:])), int(binary.BigEndian.Uint16(body[6:]))
	if screen == nil || screen.Bounds().Dx() != w || screen.Bounds().Dy() != h {
		screen = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	count := int(binary.BigEndian.Uint16(body[8:]))
	at := 10
	for range count {
		if at+12 > len(body) {
			return screen, errors.New("a picture of tiles is cut short")
		}
		x, y := int(binary.BigEndian.Uint16(body[at:])), int(binary.BigEndian.Uint16(body[at+2:]))
		size := int(binary.BigEndian.Uint32(body[at+8:]))
		at += 12
		if at+size > len(body) {
			return screen, errors.New("a picture of tiles is cut short")
		}
		tile, _, err := image.Decode(bytes.NewReader(body[at : at+size]))
		if err != nil {
			return screen, fmt.Errorf("a tile did not decode: %v", err)
		}
		at += size
		draw.Draw(screen, tile.Bounds().Sub(tile.Bounds().Min).Add(image.Pt(x, y)), tile, tile.Bounds().Min, draw.Src)
	}
	return screen, nil
}

// lightness is the share of pixels that are not dark, and how far the
// brightness spreads (its standard deviation, out of 255).
func lightness(img *image.RGBA) (lit, spread float64) {
	var n, bright int
	var sum, squares float64
	for i := 0; i+3 < len(img.Pix); i += 4 {
		y := (299*float64(img.Pix[i]) + 587*float64(img.Pix[i+1]) + 114*float64(img.Pix[i+2])) / 1000
		if y > 24 {
			bright++
		}
		sum += y
		squares += y * y
		n++
	}
	if n == 0 {
		return 0, 0
	}
	mean := sum / float64(n)
	return float64(bright) / float64(n), math.Sqrt(max(0, squares/float64(n)-mean*mean))
}

// churn says a chat line every 600 ms until stop is closed: on a signed-in
// desktop each one is drawn, so the screen changes while pictures are counted.
func churn(c *channel, stop chan struct{}) {
	tick := time.NewTicker(600 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			c.call("chat.say", map[string]any{"text": "smoke " + lower(6)})
		}
	}
}

func (a *connect) pace() error {
	return a.s.channel(a.n, func(c *channel) error {
		ahead := c.ahead()
		if err := c.screenStart(); err != nil {
			return err
		}
		stop := make(chan struct{})
		go churn(c, stop)
		defer close(stop)
		// As many asked for as the page asks for, and none answered for four
		// seconds: no more pictures come than that.
		if err := c.ask(ahead - 1); err != nil {
			return err
		}
		unanswered, err := c.countPictures(4*time.Second, false)
		if err != nil {
			return err
		}
		if unanswered > ahead {
			return fmt.Errorf("%d pictures with %d asked for and none answered", unanswered, ahead)
		}
		// Answered late, then each as it arrives, as the page does.
		if err := c.ask(max(unanswered, 1)); err != nil {
			return err
		}
		answered, err := c.countPictures(4*time.Second, true)
		if err != nil {
			return err
		}
		return note(fmt.Sprintf("%d asked for ahead: %d pictures in 4s with none answered, %d in 4s each answered", ahead, unanswered, answered))
	})
}

// pausePlay pauses with two pictures never answered, as a page that lost them
// would leave them, and plays again on the same channel, asking ahead as the
// page does: from two seconds after Play the pictures come at least half as
// often as before the pause. The screen is kept changing meanwhile, and put
// back after.
func (a *connect) pausePlay() error {
	// A Device with no desktop refuses the screen for good: that, not the
	// window that could not be opened to change it, is the reason to skip.
	if err := a.s.channel(a.n, func(c *channel) error { return c.screenStart() }); err != nil {
		if _, ok := err.(skipped); ok {
			return err
		}
	}
	stop, _, err := a.churnScreen()
	if stop != nil {
		defer stop()
	}
	if err != nil {
		return skip(fmt.Sprintf("the screen was not made to change: %v", err))
	}
	return a.s.channel(a.n, func(c *channel) error {
		before := c.frames(0, 3*time.Second, nil).perSecond()
		if before < 4 {
			return skip(fmt.Sprintf("%.1f pictures/s before the pause, too few to tell", before))
		}
		ahead := c.ahead()
		play := map[string]any{"fps": 20, "quality": 60}
		if _, err := c.screenStartWith(play); err != nil {
			return err
		}
		c.ask(ahead - 1)
		for undrawn := 0; undrawn < 2; {
			f, err := c.read(5 * time.Second)
			if err != nil {
				return fmt.Errorf("no picture before the pause: %v", err)
			}
			if f.kind == wire.FramePicture {
				undrawn++
			}
		}
		if err := c.send("screen.stop", map[string]any{}); err != nil {
			return err
		}
		c.drain(500 * time.Millisecond)
		if _, err := c.screenStartWith(play); err != nil {
			return err
		}
		c.ask(ahead - 1)
		if _, err := c.countPictures(2*time.Second, true); err != nil {
			return err
		}
		after, err := c.countPictures(3*time.Second, true)
		if err != nil {
			return err
		}
		said := fmt.Sprintf("%.1f pictures/s before the pause, %.1f from 2s after Play", before, float64(after)/3)
		if float64(after)/3 < before/2 {
			return errors.New(said)
		}
		return note(said)
	})
}

func (a *connect) twoViewers() error {
	return a.s.channel(a.n, func(one *channel) error {
		return a.s.channel(a.n, func(two *channel) error {
			for _, c := range []*channel{one, two} {
				if err := c.screenStart(); err != nil {
					return err
				}
				if err := c.picture(10 * time.Second); err != nil {
					return err
				}
			}
			one.send("screen.stop", map[string]any{})
			stop := make(chan struct{})
			go churn(two, stop)
			defer close(stop)
			// Its picture answered, and one more asked for, as the page does, and
			// the whole screen, which a desktop where nothing changes answers too:
			// chat only draws on one that shows it.
			two.ask(2)
			two.send("screen.full", map[string]any{})
			pictures, err := two.countPictures(4*time.Second, true)
			if err != nil {
				return err
			}
			if pictures == 0 {
				return errors.New("the second viewer got no picture after the first stopped")
			}
			return nil
		})
	})
}

// ---- T3 ----

// mouse is a pointer move to the middle of the screen: input that changes
// nothing on the desktop it lands on.
var mouse = []map[string]any{{"type": "move", "x": 0.5, "y": 0.5}}

func (a *connect) input() error {
	word, err := a.openWord()
	if err != nil {
		return err
	}
	// A Control that asks puts a card in front of the person at the computer,
	// which nobody answers here.
	if word.Control == "prompt" {
		return skip("Screen Control asks the person at the computer")
	}
	return a.s.channel(a.n, func(c *channel) error {
		started, err := c.screenStartWith(map[string]any{"fps": 5, "quality": 40})
		if err != nil {
			return err
		}
		if word.Control == "off" {
			if started["input"] == true {
				return errors.New("the screen started with input where Screen Control is off")
			}
			if err := c.send("channel.input", map[string]any{"events": mouse}); err != nil {
				return err
			}
			_, err := c.await("channel.input.refused", 5*time.Second)
			return err
		}
		if started["input"] != true {
			return errors.New("the screen started without input where Screen Control allows it")
		}
		if err := c.send("channel.input", map[string]any{"events": mouse}); err != nil {
			return err
		}
		// Taken: neither refused nor a word that it did not land.
		for until := time.Now().Add(2 * time.Second); time.Now().Before(until); {
			f, err := c.read(time.Until(until))
			if err != nil {
				break
			}
			if f.Method == "channel.input.refused" || f.Method == "channel.status" {
				return fmt.Errorf("input where Screen Control allows it answered %s %v", f.Method, f.Params)
			}
		}
		return nil
	})
}

// ---- T5 ----

func (a *connect) clipboard() error {
	// The clipboard follows Screen Control.
	word, err := a.openWord()
	if err != nil {
		return err
	}
	if word.Control != "allow" {
		return skip("Screen Control is " + word.Control)
	}
	return a.s.channel(a.n, func(c *channel) error {
		ask := func(params map[string]any) (map[string]any, error) {
			return c.request("channel.clipboard", params, 10*time.Second)
		}
		// What was there before, if it could be read: a computer with no desktop
		// refuses the write too, and says why there.
		before, err := ask(map[string]any{})
		if err != nil && codeOf(err) == 0 {
			return err
		}
		mark := "smoke clipboard " + lower(8)
		written, err := ask(map[string]any{"text": mark})
		if codeOf(err) != 0 {
			// A computer with no desktop has no clipboard.
			if reasonOf(err) == "no_desktop" {
				return skip(err.Error())
			}
			return fmt.Errorf("writing refused: %v", err)
		}
		if err != nil {
			return err
		}
		if written["written"] != true {
			return fmt.Errorf("writing answered %v", written)
		}
		// What was there before goes back, whatever happens next.
		if was, _ := before["text"].(string); was != "" {
			defer ask(map[string]any{"text": was})
		}
		read, err := ask(map[string]any{})
		if err != nil {
			return fmt.Errorf("reading back: %v", err)
		}
		if read["text"] != mark {
			return fmt.Errorf("read back %q, wrote %q", read["text"], mark)
		}
		return nil
	})
}

// ---- T6 ----

func (a *connect) chat() error {
	return a.s.channel(a.n, func(one *channel) error {
		return a.s.channel(a.n, func(two *channel) error {
			one.drain(500 * time.Millisecond)
			two.drain(100 * time.Millisecond)
			line := "smoke chat " + lower(8)
			sent := time.Now()
			if _, err := one.call("chat.say", map[string]any{"text": line}); err != nil {
				return err
			}
			// A second line straight after: refused on this channel, while the
			// other says one in the same moment and is heard.
			again, err := one.call("chat.say", map[string]any{"text": line + " again"})
			if err != nil {
				return err
			}
			other := "smoke other " + lower(8)
			two.call("chat.say", map[string]any{"text": other})
			var heard map[string]any
			var tooFast, otherHeard bool
			for until := time.Now().Add(5 * time.Second); time.Now().Before(until) && (heard == nil || !tooFast || !otherHeard); {
				f, err := one.read(time.Until(until))
				if err != nil {
					break
				}
				switch {
				case f.Method == "chat.said":
					message, _ := f.Params["message"].(map[string]any)
					switch message["text"] {
					case line:
						heard = message
						if took := f.at.Sub(sent); took > time.Second {
							return fmt.Errorf("the line came back after %s", took.Round(time.Millisecond))
						}
					case line + " again":
						return errors.New("the second line within 0.5s was said")
					case other:
						otherHeard = true
					}
				case f.reply && f.id == again:
					tooFast = f.errReason == "too_fast"
				}
			}
			if heard == nil {
				return errors.New("the line did not come back")
			}
			if heard["user_id"] != a.s.userID || heard["side"] != "person" || fmt.Sprint(heard["who"]) == "" {
				return fmt.Errorf("the line came back as %v", heard)
			}
			if !tooFast {
				return errors.New("the second line was not refused too_fast")
			}
			if !otherHeard {
				return errors.New("a line from another channel in the same moment was not heard")
			}
			// A line over 8 KB.
			one.drain(600 * time.Millisecond)
			said, err := one.request("chat.say", map[string]any{"text": strings.Repeat("s", 9<<10)}, 5*time.Second)
			if codeOf(err) == 0 && err != nil {
				return err
			}
			if err == nil || err.Error() != "text exceeds 8 KB." {
				return fmt.Errorf("a 9 KB line answered %v, %v", said, err)
			}
			// An agent saying twice at once.
			agent := a.s.as("owner-agent")
			if err := a.connectAgent(agent); err != nil {
				return err
			}
			first, err := agent.tool("chat_create", map[string]any{"device": a.n.ID, "text": "smoke agent " + lower(6)})
			if err != nil {
				return fmt.Errorf("the agent's say: %v", err)
			}
			_ = first
			return agent.toolRefused("Rate limit exceeded. Retry in 0.5 seconds.", "chat_create", map[string]any{"device": a.n.ID, "text": "smoke agent again"})
		})
	})
}

// connectAgent takes the Device up as this agent: its instructions, then connect.
func (a *connect) connectAgent(agent caller) error {
	if _, err := agent.toolDone("instructions_list", map[string]any{"device": a.n.ID}); err != nil {
		return err
	}
	_, err := agent.toolDone("connect", map[string]any{"device": a.n.ID})
	return err
}

// ---- T7 ----

func (a *connect) filesBrowse() error {
	return a.s.channel(a.n, func(c *channel) error {
		list := func(path string) (map[string]any, error) {
			return c.request("files.list", map[string]any{"path": path}, 10*time.Second)
		}
		top, err := list("")
		if err != nil {
			return err
		}
		names := idsOf(top["files"], "name")
		if a.n.OS == "windows" {
			if !slices.ContainsFunc(names, func(n string) bool { return len(n) >= 2 && n[1] == ':' }) {
				return fmt.Errorf("the top of the disk lists %v, no drive", names)
			}
		} else if !slices.Equal(names, []string{"/"}) {
			return fmt.Errorf("the top of the disk lists %v, not /", names)
		}
		into := "/tmp"
		root := "/"
		if a.n.OS == "windows" {
			into, root = `C:\Users`, `C:\`
		}
		in, err := list(into)
		if err != nil {
			return err
		}
		if fmt.Sprint(in["parent"]) == "" {
			return fmt.Errorf("%s has no parent", into)
		}
		out, err := list(fmt.Sprint(in["parent"]))
		if err != nil {
			return err
		}
		if !strings.EqualFold(fmt.Sprint(out["path"]), root) {
			return fmt.Errorf("the parent of %s listed %v", into, out["path"])
		}
		if a.n.OS == "windows" {
			for _, raw := range firstListOf(out["files"]) {
				e := raw.(map[string]any)
				if e["name"] == "Documents and Settings" && e["dir"] != true {
					return errors.New("the junction Documents and Settings lists as a file")
				}
			}
		}
		return nil
	})
}

func (a *connect) filesRoundTrips() error {
	return a.s.channel(a.n, func(c *channel) error {
		if err := c.goDirect(15 * time.Second); err != nil {
			if _, ok := err.(warned); !ok {
				return err
			}
		}
		if err := c.roundTrip(tempDir(a.n), 8<<20); err != nil {
			return err
		}
		// After the delete the list no longer has it.
		name, err := c.roundTripKeep(tempDir(a.n), 64<<10)
		if err != nil {
			return err
		}
		if _, err := c.request("files.delete", map[string]any{"name": name}, 10*time.Second); err != nil {
			return err
		}
		listed, err := c.request("files.list", map[string]any{"path": tempDir(a.n)}, 10*time.Second)
		if err != nil {
			return err
		}
		base := name[strings.LastIndexAny(name, `/\`)+1:]
		if slices.Contains(idsOf(listed["files"], "name"), base) {
			return errors.New("the deleted file is still listed")
		}
		return nil
	})
}

func (a *connect) filesLimits() error {
	return a.s.channel(a.n, func(c *channel) error {
		// A file to take off the Device, put there first and removed after.
		name, err := c.roundTripKeep(tempDir(a.n), 24<<20)
		if err != nil {
			return err
		}
		defer c.request("files.delete", map[string]any{"name": name}, 10*time.Second)
		// The window: asked for that much, the Device sends that much and stops.
		got, err := c.downloadUpTo(name, fileWindow)
		if err != nil {
			return err
		}
		if got > fileWindow {
			return fmt.Errorf("asked for %d MB, %d bytes came", fileWindow>>20, got)
		}
		if got < fileWindow {
			return fmt.Errorf("asked for %d MB, only %d bytes came", fileWindow>>20, got)
		}
		// While that one is still open, a second is refused.
		second, err := c.request("files.get", map[string]any{"name": name}, 10*time.Second)
		if codeOf(err) == 0 && err != nil {
			return err
		}
		if err == nil || reasonOf(err) != "one_file" {
			return fmt.Errorf("a second download answered %v, %v", second, err)
		}
		// The first is let go by asking for the rest of it.
		c.send("files.more", map[string]any{"upto": 24 << 20})
		c.drainUntil("files.sent", 60*time.Second)
		// A folder nothing may be written into is refused, with its reason.
		into := "/proc"
		if a.n.OS == "windows" {
			into = `C:\smoke-no-such-folder-` + lower(6)
		}
		put, err := c.request("files.put", map[string]any{"into": into, "name": "smoke.bin", "size": 1, "digest": ""}, 10*time.Second)
		if err == nil {
			return fmt.Errorf("writing into %s answered %v, not a refusal", into, put)
		}
		if codeOf(err) == 0 {
			return fmt.Errorf("writing into %s: %v", into, err)
		}
		if err.Error() == "" {
			return fmt.Errorf("writing into %s was refused with no reason", into)
		}
		return note(fmt.Sprintf("%s: %v", into, err))
	})
}

// filesFolder makes a folder on the Device over ssh, with a folder inside it
// and a link to a second folder beside it, takes it down as a zip, and looks at
// the zip, what the Device's temp files still hold, and its log. The link goes
// to a folder of the test's own, so that removing it cannot reach anything else.
func (a *connect) filesFolder() error {
	if err := a.needLab(); err != nil {
		return err
	}
	name := "smoke-folder-" + lower(6)
	var folder, temps string
	var made, remove func() error
	if a.windows() {
		folder = tempDir(a.n) + `\` + name
		temps = `Get-ChildItem -Force -ErrorAction SilentlyContinue 'C:\Windows\SystemTemp\vsmachine-zip-*','C:\Windows\Temp\vsmachine-zip-*' | ForEach-Object { $_.FullName }`
		made = func() error {
			_, err := a.lab.powershell(fmt.Sprintf(`New-Item -ItemType Directory -Force '%[1]s\inside','%[1]s-beside' | Out-Null; `+
				`Set-Content -NoNewline -Path '%[1]s\a.txt' -Value 'a'; Set-Content -NoNewline -Path '%[1]s\inside\b.txt' -Value 'b'; `+
				`Set-Content -NoNewline -Path '%[1]s-beside\c.txt' -Value 'c'; `+
				`New-Item -ItemType Junction -Path '%[1]s\link' -Target '%[1]s-beside' | Out-Null`, folder))
			return err
		}
		remove = func() error {
			_, err := a.lab.powershell(fmt.Sprintf(`cmd /c rmdir '%[1]s\link'; Remove-Item -Recurse -Force '%[1]s','%[1]s-beside'`, folder))
			return err
		}
	} else {
		folder = tempDir(a.n) + "/" + name
		temps = `sudo sh -c 'ls -d /tmp/vsmachine-zip-* 2>/dev/null' || true`
		made = func() error {
			_, err := a.lab.ssh(fmt.Sprintf(`sudo mkdir -p %[1]s/inside %[1]s-beside && printf a | sudo tee %[1]s/a.txt >/dev/null && printf b | sudo tee %[1]s/inside/b.txt >/dev/null && `+
				`printf c | sudo tee %[1]s-beside/c.txt >/dev/null && sudo ln -s %[1]s-beside %[1]s/link`, folder))
			return err
		}
		remove = func() error {
			_, err := a.lab.ssh("sudo rm -rf " + folder + " " + folder + "-beside")
			return err
		}
	}
	if err := made(); err != nil {
		return err
	}
	defer remove()
	count, err := a.lab.logCount()
	if err != nil {
		return err
	}
	var sending map[string]any
	var body []byte
	if err := a.s.channel(a.n, func(c *channel) error {
		sending, body, err = c.getFolder(folder)
		return err
	}); err != nil {
		return err
	}
	if said := fmt.Sprint(sending["name"]); !strings.HasSuffix(said, name+".zip") {
		return fmt.Errorf("the zip is called %s", said)
	}
	if skipped := toFloat(sending["skipped"]); skipped != 0 {
		return fmt.Errorf("%v skipped", skipped)
	}
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return fmt.Errorf("what came down is not a zip: %v", err)
	}
	want := map[string]string{name + "/": "", name + "/a.txt": "a", name + "/inside/": "", name + "/inside/b.txt": "b"}
	for _, f := range archive.File {
		text, ok := want[f.Name]
		if !ok {
			return fmt.Errorf("the zip has %s", f.Name)
		}
		delete(want, f.Name)
		r, err := f.Open()
		if err != nil {
			return err
		}
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil || string(got) != text {
			return fmt.Errorf("%s holds %q: %v", f.Name, got, err)
		}
	}
	if len(want) > 0 {
		return fmt.Errorf("the zip lacks %v", want)
	}
	var left string
	if a.windows() {
		left, err = a.lab.powershell(temps)
	} else {
		left, err = a.lab.ssh(temps)
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(left) != "" {
		return fmt.Errorf("a temporary file is left: %s", strings.TrimSpace(left))
	}
	lines, err := a.lab.logSince(count)
	if err != nil {
		return err
	}
	if countLines(lines, *email, "Folder downloaded: "+folder) == 0 {
		return fmt.Errorf("no line in the log for %s", folder)
	}
	return nil
}

// ---- T8 ----

func (a *connect) terminal() error {
	mark := lower(8)
	first, second, after := "first-"+mark, "second-"+mark, "after-"+mark
	return a.s.channel(a.n, func(one *channel) error {
		out, err := one.terminalRun("echo "+first, 30*time.Second, nil)
		if err != nil {
			return err
		}
		if !strings.Contains(out, first) {
			return fmt.Errorf("echo printed %q", out)
		}
		err = a.s.channel(a.n, func(two *channel) error {
			// Joining, it is sent what is on the screen already.
			if err := two.terminalOn(); err != nil {
				return err
			}
			if err := two.terminalSees(first, 15*time.Second); err != nil {
				return fmt.Errorf("a channel joining late: %v", err)
			}
			if _, err := two.terminalRun("echo "+second, 30*time.Second, nil); err != nil {
				return err
			}
			// What one types, the other sees.
			return one.terminalSees(second, 15*time.Second)
		})
		if err != nil {
			return err
		}
		// Left by everybody, it goes on: the next channel finds the same shell.
		one.send("session.leave", nil)
		return a.s.channel(a.n, func(three *channel) error {
			if err := three.terminalOn(); err != nil {
				return err
			}
			if err := three.terminalSees(second, 15*time.Second); err != nil {
				return fmt.Errorf("the shell after everybody left: %v", err)
			}
			_, err := three.terminalRun("echo "+after, 30*time.Second, nil)
			return err
		})
	})
}

func (a *connect) refusedTerminal() error {
	pol, err := a.policyRow()
	if err != nil {
		return err
	}
	word, err := a.openWord()
	if err != nil {
		return err
	}
	// A prompt allowed earlier this session reads allow.
	if want := fmt.Sprint(pol["person_commands"]); word.Commands != want && !(want == "prompt" && word.Commands == "allow") {
		return fmt.Errorf("the channel says commands %q, the Policy %v", word.Commands, want)
	}
	err = a.s.channel(a.n, func(c *channel) error {
		if pol["person_commands"] != "off" {
			return nil
		}
		opened, err := c.request("session.open", map[string]any{"cols": 80, "rows": 24}, 10*time.Second)
		if codeOf(err) == 0 && err != nil {
			return err
		}
		if codeOf(err) != wire.CodeRefused || reasonOf(err) != wire.CodeNotAllowed {
			return fmt.Errorf("the Terminal with Commands off answered %v, %v", opened, err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	// An agent's, at the app server: off is refused there before the length
	// is read.
	agent := a.s.as("owner-agent")
	if err := a.connectAgent(agent); err != nil {
		return err
	}
	want := "text exceeds 8 KB."
	if pol["agent_commands"] == "off" {
		want = "Not allowed by Policy: agent_commands is off."
	}
	_, err = agent.tool("terminal_type", map[string]any{"device": a.n.ID, "text": "echo " + strings.Repeat("s", 9<<10)})
	if r, ok := err.(toolRefusal); !ok || string(r) != want {
		return fmt.Errorf("an agent's 9 KB text answered %v, wanted %q", err, want)
	}
	return note(fmt.Sprintf("people %v, agents %v", pol["person_commands"], pol["agent_commands"]))
}

// ---- T9 ----

func (a *connect) directDrop() error {
	return a.s.channel(a.n, func(c *channel) error {
		if err := c.goDirect(15 * time.Second); err != nil {
			if _, ok := err.(warned); ok {
				return skip("the direct path did not open here")
			}
			return err
		}
		name, err := c.roundTripKeep(tempDir(a.n), 24<<20)
		if err != nil {
			return err
		}
		defer c.request("files.delete", map[string]any{"name": name}, 10*time.Second)
		// A download asked for whole, and the direct path closed under it.
		if _, err := c.request("files.get", map[string]any{"name": name}, 15*time.Second); err != nil {
			return err
		}
		c.send("files.more", map[string]any{"upto": 1 << 20})
		for got := 0; got < 512<<10; {
			f, err := c.read(10 * time.Second)
			if err != nil {
				return fmt.Errorf("the download did not start: %v", err)
			}
			if f.kind == wire.FrameFile {
				got += len(f.body)
			}
		}
		c.ch.Direct().Close()
		failed, err := c.awaitWhere("files.failed", 20*time.Second, func(map[string]any) bool { return true })
		if err != nil {
			return fmt.Errorf("the transfer on the dropped path: %v", err)
		}
		if failed["code"] != "dropped" {
			return fmt.Errorf("the transfer ended %v", failed["reason"])
		}
		// Chat and the screen on the app server.
		if err := c.chatRound(); err != nil {
			return fmt.Errorf("chat on the app server: %v", err)
		}
		screen, err := c.screenIfAny()
		if err != nil {
			return err
		}
		if screen {
			if err := c.picture(10 * time.Second); err != nil {
				return fmt.Errorf("the screen on the app server: %v", err)
			}
		}
		// A later offer goes direct again.
		if err := c.goDirect(15 * time.Second); err != nil {
			return fmt.Errorf("offered again: %v", err)
		}
		return c.chatRound()
	})
}

// ---- T16 ----

func (a *connect) elevate() error {
	pol, err := a.policyRow()
	if err != nil {
		return err
	}
	word, err := a.openWord()
	if err != nil {
		return err
	}
	// Only Windows elevates: a Linux Device says off whatever the Policy says.
	wantWord := fmt.Sprint(pol["person_elevate"])
	if a.n.OS != "windows" {
		wantWord = "off"
	}
	if word.Elevate != wantWord {
		return fmt.Errorf("the channel says elevate %q, wanted %q (the Policy %v)", word.Elevate, wantWord, pol["person_elevate"])
	}
	mark, err := auditMark(a.s)
	if err != nil {
		return err
	}
	if err := a.s.channel(a.n, func(c *channel) error {
		// Each is refused, and the refusal is the reply's error.
		ask := func(method string, params map[string]any) (string, error) {
			got, err := c.request(method, params, 10*time.Second)
			if codeOf(err) == 0 {
				if err == nil {
					err = fmt.Errorf("%s answered %v, not a refusal", method, got)
				}
				return "", err
			}
			return err.Error(), nil
		}
		want := "Session is already elevated."
		if pol["person_elevate"] == "off" {
			want = "Not allowed by Policy: person_elevate is off."
		}
		got, err := ask("device.elevate", map[string]any{"mode": "prompt"})
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("elevate answered %v, wanted %q", got, want)
		}
		got, err = ask("device.unelevate", map[string]any{})
		if err != nil {
			return err
		}
		if got != "Session is not elevated." {
			return fmt.Errorf("unelevate answered %v", got)
		}
		return nil
	}); err != nil {
		return err
	}
	rows, err := trailSince(a.s, mark, a.s.id)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if !strings.HasSuffix(fmt.Sprint(r["path"]), "/connect") {
			return fmt.Errorf("Elevate left a row on %v", r["path"])
		}
	}
	// An agent is held to the agents' level, refused at the app server first.
	agent := a.s.as("owner-agent")
	if err := a.connectAgent(agent); err != nil {
		return err
	}
	switch pol["agent_elevate"] {
	case "off":
		return agent.toolRefused("Not allowed by Policy: agent_elevate is off.", "elevation_create", map[string]any{"device": a.n.ID})
	case "prompt":
		return agent.toolRefused("Not allowed by Policy: agent_elevate is prompt.", "elevation_create", map[string]any{"device": a.n.ID, "mode": "credentials", "username": "smoke", "password": "smoke"})
	}
	return agent.toolRefused("Session is already elevated.", "elevation_create", map[string]any{"device": a.n.ID})
}

// policyRow is the Device's Policy as the owner reads it.
func (a *connect) policyRow() (map[string]any, error) {
	row, err := deviceRow(a.s, a.n.ID)
	if err != nil {
		return nil, err
	}
	got, err := a.s.want(200, "GET", "/api/policies?id="+fmt.Sprint(row["policy_id"]), nil)
	if err != nil {
		return nil, err
	}
	rows := firstList(got)
	if len(rows) == 0 {
		return nil, errors.New("the Device has no Policy")
	}
	return rows[0].(map[string]any), nil
}

// ---- T17 ----

// tone plays four seconds of a 440 Hz tone on the computer, where there is a
// device to play it on: on lab-debian a null sink in the signed-in person's
// PipeWire, made for the check and removed by the answer to undo.
func (a *connect) tone() (play func() error, undo func(), err error) {
	if a.windows() {
		if _, err := a.lab.powershell(`$s=[IO.MemoryStream]::new();$w=[IO.BinaryWriter]::new($s);$n=48000*6;$w.Write([Text.Encoding]::ASCII.GetBytes('RIFF'));$w.Write([int](36+$n*2));$w.Write([Text.Encoding]::ASCII.GetBytes('WAVEfmt '));$w.Write([int]16);$w.Write([int16]1);$w.Write([int16]1);$w.Write([int]48000);$w.Write([int]96000);$w.Write([int16]2);$w.Write([int16]16);$w.Write([Text.Encoding]::ASCII.GetBytes('data'));$w.Write([int]($n*2));for($i=0;$i -lt $n;$i++){$w.Write([int16](12000*[Math]::Sin(2*[Math]::PI*440*$i/48000)))};[IO.File]::WriteAllBytes('C:\Users\Public\vs-smoke-tone.wav',$s.ToArray())`); err != nil {
			return nil, nil, err
		}
		play = func() error {
			_, err := a.lab.powershell(`$p=New-Object Media.SoundPlayer 'C:\Users\Public\vs-smoke-tone.wav'; $p.Play(); Start-Sleep 5; $p.Stop()`)
			return err
		}
		undo = func() { a.lab.ssh(`del C:\Users\Public\vs-smoke-tone.wav`) }
		return play, undo, nil
	}
	// A computer with no desktop has no PipeWire to make a sink in, and no sound.
	if out, _ := a.lab.ssh("command -v pw-cli || true"); strings.TrimSpace(out) == "" {
		return nil, nil, skip("No PipeWire.")
	}
	as := `N=$(loginctl show-session "$(loginctl show-seat seat0 -p ActiveSession --value)" -p Name --value); U=$(id -u $N); D=$(tr "\0" "\n" </proc/$(pgrep -u $N -o gnome-shell)/environ 2>/dev/null | sed -n "s/^DISPLAY=//p"); D=${D:-:0}; run(){ sudo -u $N env XDG_RUNTIME_DIR=/run/user/$U "$@"; };`
	out, err := a.lab.ssh(as + ` run pw-cli create-node adapter '{ factory.name=support.null-audio-sink node.name=vs-smoke-sink node.description=VSSmoke media.class=Audio/Sink object.linger=true audio.position=[ FL FR ] }' >/dev/null; sleep 1; run wpctl status | sed -n 's/^.* \([0-9]\+\)\. VSSmoke.*/\1/p' | head -1`)
	if err != nil {
		return nil, nil, err
	}
	id := strings.TrimSpace(out)
	if id == "" {
		return nil, nil, errors.New("the test sink did not appear")
	}
	if _, err := a.lab.ssh(as + " run wpctl set-default " + id); err != nil {
		return nil, nil, err
	}
	if _, err := a.lab.ssh(`python3 -c "import wave,struct,math;w=wave.open('/tmp/vs-smoke-tone.wav','wb');w.setnchannels(1);w.setsampwidth(2);w.setframerate(48000);w.writeframes(b''.join(struct.pack('<h',int(12000*math.sin(2*math.pi*440*i/48000))) for i in range(48000*6)));w.close()"`); err != nil {
		return nil, nil, err
	}
	play = func() error {
		_, err := a.lab.ssh(as + " run timeout 5 pw-play /tmp/vs-smoke-tone.wav || true")
		return err
	}
	undo = func() {
		a.lab.ssh(as + " run pw-cli destroy " + id + "; rm -f /tmp/vs-smoke-tone.wav")
	}
	return play, undo, nil
}

func (a *connect) windows() bool { return a.n.OS == "windows" }

func (a *connect) sound() error {
	if err := a.needLab(); err != nil {
		return err
	}
	play, undo, err := a.tone()
	if _, ok := err.(skipped); ok {
		return err
	}
	if err != nil {
		return fmt.Errorf("making a tone to hear: %v", err)
	}
	defer undo()
	return a.s.channel(a.n, func(one *channel) error {
		return a.s.channel(a.n, func(two *channel) error {
			for _, c := range []*channel{one, two} {
				asked := time.Now()
				start, err := c.call("audio.start", map[string]any{})
				if err != nil {
					return err
				}
				for {
					f, err := c.read(5 * time.Second)
					if err != nil {
						return fmt.Errorf("audio.start not answered: %v", err)
					}
					if f.Method == "audio.stopped" {
						return fmt.Errorf("audio.stopped: %v", f.Params["reason"])
					}
					if f.reply && f.id == start {
						if err := f.failed(); err != nil {
							return fmt.Errorf("audio.start refused: %v", err)
						}
						if toFloat(f.Params["rate"]) != 24000 {
							return fmt.Errorf("audio.start answered rate %v", f.Params["rate"])
						}
						if took := f.at.Sub(asked); took > time.Second {
							return fmt.Errorf("audio.start answered after %s", took.Round(time.Millisecond))
						}
						// Sound comes as it is asked for, as the page asks.
						c.send("audio.ask", map[string]any{"n": 50})
						break
					}
				}
			}
			played := make(chan error, 1)
			go func() { played <- play() }()
			defer func() { <-played }()
			// Both hear it, in whole blocks.
			counted := func(c *channel, wait time.Duration) (int, error) {
				blocks := 0
				for until := time.Now().Add(wait); time.Now().Before(until); {
					f, err := c.read(time.Until(until))
					if err != nil {
						break
					}
					if f.kind == wire.FrameAudio {
						if len(f.body)%244 != 0 {
							return blocks, fmt.Errorf("a %d-byte frame is not whole blocks", len(f.body))
						}
						blocks += len(f.body) / 244
						c.send("audio.ask", map[string]any{"n": 1})
					}
				}
				return blocks, nil
			}
			var oneBlocks, twoBlocks int
			var oneErr, twoErr error
			together(func() { oneBlocks, oneErr = counted(one, 2*time.Second) }, func() { twoBlocks, twoErr = counted(two, 2*time.Second) })
			if oneErr != nil || twoErr != nil {
				return errors.Join(oneErr, twoErr)
			}
			if oneBlocks == 0 || twoBlocks == 0 {
				return fmt.Errorf("blocks heard: %d and %d while the tone played", oneBlocks, twoBlocks)
			}
			// One stops: nothing reaches it after a second, and the other hears on.
			one.send("audio.stop", map[string]any{})
			stopped := time.Now()
			var late int
			together(func() {
				for until := time.Now().Add(2 * time.Second); time.Now().Before(until); {
					f, err := one.read(time.Until(until))
					if err != nil {
						break
					}
					if f.kind == wire.FrameAudio && f.at.Sub(stopped) > time.Second {
						late++
					}
				}
			}, func() { twoBlocks, twoErr = counted(two, 2*time.Second) })
			if late > 0 {
				return fmt.Errorf("%d sound frames more than a second after the stop", late)
			}
			if twoErr != nil || twoBlocks == 0 {
				return fmt.Errorf("the second listener heard %d blocks after the first stopped: %v", twoBlocks, twoErr)
			}
			return note(fmt.Sprintf("%d and %d blocks in 2s", oneBlocks, twoBlocks))
		})
	})
}

// ---- T21 ----

func (a *connect) instructions() error {
	// An agent that holds nothing here yet.
	agent := a.s.as("owner-agent-fresh")
	rules, err := agent.toolDone("instructions_list", map[string]any{"device": a.n.ID})
	if err != nil {
		return err
	}
	for _, k := range []string{"organization_instruction", "segment_instruction", "policy_instruction", "group_instruction", "device_instruction", "agent_notes", "policy"} {
		if _, ok := rules[k]; !ok {
			return fmt.Errorf("instructions does not hand over %s", k)
		}
	}
	// Before connecting, a tool naming the Device is refused.
	_, err = agent.tool("screen_read", map[string]any{"device": a.n.ID})
	if r, ok := err.(toolRefusal); !ok || !strings.Contains(string(r), "Call instructions") {
		return fmt.Errorf("a tool before connecting answered %v", err)
	}
	if _, err := agent.toolDone("connect", map[string]any{"device": a.n.ID}); err != nil {
		return err
	}
	if _, err := agent.toolDone("people_list", map[string]any{"device": a.n.ID}); err != nil {
		return err
	}
	// A changed agent line is new rules; it is put back after.
	got, err := a.s.want(200, "GET", "/api/instructions?device_id="+a.n.ID, nil)
	if err != nil {
		return err
	}
	// Put back as it was, none included: a null is written back as none.
	var was any
	for _, x := range got["instructions"].([]any) {
		if row := x.(map[string]any); row["id"] == a.n.ID {
			was = row["agent_instruction"]
		}
	}
	if _, err := a.s.want(204, "PATCH", "/api/instructions/"+a.n.ID, map[string]any{"agent_instruction": "smoke " + lower(6)}); err != nil {
		return err
	}
	defer a.s.call("PATCH", "/api/instructions/"+a.n.ID, map[string]any{"agent_instruction": was})
	_, err = agent.tool("people_list", map[string]any{"device": a.n.ID})
	if r, ok := err.(toolRefusal); !ok || !strings.Contains(string(r), "its instructions changed") {
		return fmt.Errorf("after the agent line changed, a call answered %v", err)
	}
	if _, err := a.s.want(204, "PATCH", "/api/instructions/"+a.n.ID, map[string]any{"agent_instruction": was}); err != nil {
		return err
	}
	if err := a.connectAgent(agent); err != nil {
		return err
	}
	_, err = agent.toolDone("people_list", map[string]any{"device": a.n.ID})
	return err
}

// ---- T22 ----

func (a *connect) logged() error {
	if err := a.needLab(); err != nil {
		return err
	}
	digits := func() string {
		b := make([]byte, 3)
		rand.Read(b)
		return fmt.Sprintf("%06d", (int(b[0])<<16|int(b[1])<<8|int(b[2]))%1000000)
	}
	marker := "vslog-" + digits()
	clip := "vsclip-" + digits()
	typed := "vstype-" + digits()
	secret := "vspass-" + digits()
	mark, err := auditMark(a.s)
	if err != nil {
		return err
	}
	count, err := a.lab.logCount()
	if err != nil {
		return err
	}
	// Typed text, then taken back out a key at a time, so the desktop is left
	// as it was.
	events := []map[string]any{{"type": "type", "text": typed}}
	for range typed {
		events = append(events, map[string]any{"type": "key", "key": "backspace"})
	}
	// As a person, on the Connect page's channel.
	var fileName string
	screen := false
	err = a.s.channel(a.n, func(c *channel) error {
		var err error
		if screen, err = c.screenIfAny(); err != nil {
			return err
		}
		if _, err := c.runCommand("echo "+marker, 20*time.Second); err != nil {
			return err
		}
		c.drain(600 * time.Millisecond)
		if _, err := c.call("chat.say", map[string]any{"text": "smoke " + marker}); err != nil {
			return err
		}
		if _, err := c.awaitWhere("chat.said", 10*time.Second, func(p map[string]any) bool {
			m, _ := p["message"].(map[string]any)
			return strings.Contains(fmt.Sprint(m["text"]), marker)
		}); err != nil {
			return err
		}
		name, err := c.putNamed(tempDir(a.n), marker+".txt", []byte(marker))
		if err != nil {
			return err
		}
		fileName = name
		if err := c.getWhole(name); err != nil {
			return err
		}
		if _, err := c.request("files.delete", map[string]any{"name": name}, 10*time.Second); err != nil {
			return err
		}
		// Answered is enough, a refusal included: what matters is what is logged.
		for _, params := range []map[string]any{{"text": clip}, {}} {
			if _, err := c.request("channel.clipboard", params, 10*time.Second); err != nil && codeOf(err) == 0 {
				return err
			}
		}
		c.send("channel.input", map[string]any{"events": events})
		if a.windows() {
			c.request("device.elevate", map[string]any{"mode": "credentials", "username": secret, "password": secret}, 10*time.Second)
		}
		c.drain(time.Second)
		return nil
	})
	if err != nil {
		return err
	}
	// As an agent, over MCP.
	agent := a.s.as("owner-agent")
	if err := a.connectAgent(agent); err != nil {
		return err
	}
	if _, err := agent.toolDone("terminal_type", map[string]any{"device": a.n.ID, "text": "echo " + marker}); err != nil {
		return err
	}
	for i := 0; i < 20; i++ {
		got, err := agent.toolDone("terminal_read", map[string]any{"device": a.n.ID})
		if err != nil || strings.Count(fmt.Sprint(got["text"]), marker) >= 2 {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if _, err := agent.toolDone("chat_create", map[string]any{"device": a.n.ID, "text": "smoke agent " + marker}); err != nil {
		return err
	}
	agent.tool("clipboard_update", map[string]any{"device": a.n.ID, "text": clip})
	agent.tool("clipboard_read", map[string]any{"device": a.n.ID})
	agent.tool("screen_use", map[string]any{"device": a.n.ID, "actions": events})
	agent.tool("elevation_create", map[string]any{"device": a.n.ID, "mode": "credentials", "username": secret, "password": secret})

	var problems []string
	// The app server: in no text column of any table.
	for _, m := range []string{marker, clip, typed, secret} {
		hits, err := dbHolds(m)
		if err != nil {
			return err
		}
		if len(hits) > 0 {
			problems = append(problems, fmt.Sprintf("%s is in %v", m, hits))
		}
	}
	// The trail since the mark: the channel rows the connect gate wrote, the
	// person's and the agent's connect alike, and nothing more.
	for _, who := range []string{a.s.id, a.s.seed.id["owner-agent"]} {
		rows, err := trailSince(a.s, mark, who)
		if err != nil {
			return err
		}
		for _, r := range rows {
			path, payload := fmt.Sprint(r["path"]), fmt.Sprint(r["payload"])
			switch {
			case strings.HasSuffix(path, "/devices/"+a.n.ID+"/connect") && fmt.Sprint(r["status"]) == "101":
			default:
				problems = append(problems, fmt.Sprintf("a trail row %v %s %.80s", r["method"], path, payload))
			}
		}
	}
	// The Device: what it should say, under whom, and nothing it should not.
	lines, err := a.lab.logSince(count)
	if err != nil {
		return err
	}
	me := *email
	expect := []struct{ who, what string }{
		{me, "Connected to Terminal."},
		{me + " (agent)", "Typed: echo " + marker},
		{me, "Chat: smoke " + marker},
		{me + " (agent)", "Chat: smoke agent " + marker},
		{me, "File uploaded: " + fileName},
		{me, "File downloaded: " + fileName},
		{me, "File deleted: " + fileName},
	}
	if screen {
		expect = append(expect, struct{ who, what string }{me, "Started viewing the screen."})
	}
	for _, e := range expect {
		if countLines(lines, e.who, e.what) == 0 {
			problems = append(problems, fmt.Sprintf("no %q under %s", e.what, e.who))
		}
	}
	for _, never := range []string{clip, typed, secret} {
		if n := countLines(lines, "", never); n > 0 {
			problems = append(problems, fmt.Sprintf("the log has %s", never[:6]))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return note(fmt.Sprintf("%d new log lines read", len(lines)))
}

// dbHolds searches every text column of every table for s, answering
// table.column for each that holds it.
func dbHolds(s string) ([]string, error) {
	cols, err := sql(`SELECT sqlite_master.name AS t, pragma_table_info.name AS c FROM sqlite_master JOIN pragma_table_info(sqlite_master.name)
		WHERE sqlite_master.type='table' AND sqlite_master.name NOT LIKE 'sqlite_%'
		  AND (pragma_table_info.type LIKE '%TEXT%' OR pragma_table_info.type='' OR pragma_table_info.type LIKE '%CHAR%')`)
	if err != nil {
		return nil, err
	}
	by := map[string][]string{}
	var tables []string
	for _, r := range cols {
		t := fmt.Sprint(r["t"])
		if _, seen := by[t]; !seen {
			tables = append(tables, t)
		}
		by[t] = append(by[t], fmt.Sprint(r["c"]))
	}
	var stmts []string
	for _, t := range tables {
		var sums []string
		for _, c := range by[t] {
			sums = append(sums, fmt.Sprintf(`SUM("%s" LIKE %s) AS "%s"`, c, quote("%"+s+"%"), c))
		}
		stmts = append(stmts, fmt.Sprintf(`SELECT %s AS _t, %s FROM "%s"`, quote(t), strings.Join(sums, ","), t))
	}
	all, err := sqlAll(strings.Join(stmts, ";\n"))
	if err != nil {
		return nil, err
	}
	var hits []string
	for _, rows := range all {
		for _, r := range rows {
			for c, v := range r {
				if c != "_t" && toFloat(v) > 0 {
					hits = append(hits, fmt.Sprint(r["_t"])+"."+c)
				}
			}
		}
	}
	return hits, nil
}

// ---- T23 ----

func (a *connect) limits() error {
	var problems []string
	// Sixteen of every kind together: browser channels, API-key channels and
	// an agent's, counted from however many are open already.
	var opened []*viewer.Channel
	defer func() {
		for _, ch := range opened {
			ch.Close()
		}
	}()
	key := a.s.as("owner-key")
	open := func(c caller) (*viewer.Channel, error) {
		h := http.Header{}
		if c.cookie != "" {
			h.Set("Cookie", c.cookie)
		}
		if c.bearer != "" {
			h.Set("Authorization", "Bearer "+c.bearer)
		}
		h.Set("Origin", *appServer)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		ch, err := viewer.OpenChannel(ctx, strings.Replace(*appServer, "http", "ws", 1)+"/api/devices/"+a.n.ID+"/connect", h, lanes.NewAllowance())
		if err == nil {
			a.s.mu.Lock()
			a.s.channels++
			a.s.mu.Unlock()
		}
		return ch, err
	}
	agent := a.s.as("owner-agent")
	if err := a.connectAgent(agent); err != nil {
		return err
	}
	var full error
	for i := 0; i < 20; i++ {
		who := a.s.caller
		if i%2 == 1 {
			who = key
		}
		ch, err := open(who)
		if err != nil {
			full = err
			break
		}
		opened = append(opened, ch)
	}
	if full == nil || full.Error() != "Too many open channels (16 of 16)." {
		return fmt.Errorf("after %d more channels the next answered %v", len(opened), full)
	}
	// An agent's is counted too: a second agent connecting is refused.
	other := a.s.as("owner-agent-trail")
	if _, err := other.toolDone("instructions_list", map[string]any{"device": a.n.ID}); err != nil {
		return err
	}
	_, err := other.tool("connect", map[string]any{"device": a.n.ID})
	if r, ok := err.(toolRefusal); !ok || !strings.Contains(string(r), "Too many open channels (16 of 16).") {
		problems = append(problems, fmt.Sprintf("a 17th as an agent answered %v", err))
	}
	// One closed, the next opens.
	opened[len(opened)-1].Close()
	opened = opened[:len(opened)-1]
	time.Sleep(time.Second)
	ch, err := open(a.s.caller)
	if err != nil {
		problems = append(problems, fmt.Sprintf("with one closed, the next answered %v", err))
	} else {
		opened = append(opened, ch)
	}
	for _, ch := range opened {
		ch.Close()
	}
	opened = nil
	time.Sleep(2 * time.Second)

	// 8 MB: a message just under goes through and is answered by the Device;
	// one over closes only its own channel.
	err = a.s.channel(a.n, func(big *channel) error {
		return a.s.channel(a.n, func(beside *channel) error {
			under := strings.Repeat("s", (8<<20)-4096)
			big.drain(600 * time.Millisecond)
			said, err := big.request("chat.say", map[string]any{"text": under}, 60*time.Second)
			if codeOf(err) == 0 && err != nil {
				return fmt.Errorf("a message just under 8 MB: %v", err)
			}
			if err == nil || err.Error() != "text exceeds 8 KB." {
				return fmt.Errorf("a message just under 8 MB answered %v, %v", said, err)
			}
			sealed, err := big.ch.Keys.SealToDeviceBytes(append([]byte{wire.FrameMessage}, make([]byte, (8<<20)+1024)...))
			if err != nil {
				return err
			}
			big.ch.Conn.WriteMessage(ws.OpBinary, sealed)
			closed, err := big.await("channel.close", 60*time.Second)
			if err == nil || !strings.Contains(err.Error(), "Request body exceeds the size limit.") {
				return fmt.Errorf("a message over 8 MB answered %v %v", closed, err)
			}
			if err := beside.chatRound(); err != nil {
				return fmt.Errorf("the channel beside it: %v", err)
			}
			return nil
		})
	})
	if err != nil {
		problems = append(problems, err.Error())
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// ---- T18 ----

// speedBaseline is where the last run's numbers are kept for this app server.
func speedBaseline() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	host, _ := url.Parse(*appServer)
	return dir + string(os.PathSeparator) + "viewscale-smoke" + string(os.PathSeparator) + "speed-" + host.Host + ".json"
}

func (a *connect) speed() error {
	results := map[string]float64{}
	for _, path := range []string{"direct", "server"} {
		err := a.s.channel(a.n, func(c *channel) error {
			if path == "direct" {
				if err := c.goDirect(15 * time.Second); err != nil {
					return err
				}
			}
			p := c.ping(200 * time.Millisecond)
			at := time.Now()
			up, err := c.roundTripTimed(tempDir(a.n), 60<<20)
			took := p.stop()
			if err != nil {
				return err
			}
			key := a.n.Name + " " + path
			results[key+" up s"] = up.Seconds()
			results[key+" both s"] = time.Since(at).Seconds()
			if len(took) > 0 {
				slices.Sort(took)
				results[key+" clipboard p50 ms"] = float64(took[len(took)/2].Milliseconds())
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("%s: %v", path, err)
		}
	}
	file := speedBaseline()
	var before map[string]float64
	if raw, err := os.ReadFile(file); err == nil {
		json.Unmarshal(raw, &before)
	}
	var slower, said []string
	for k, v := range results {
		said = append(said, fmt.Sprintf("%s %.1f", k, v))
		// Slower by a fifth, and by more than the noise of one run: half a second
		// of a transfer, twenty milliseconds of a round trip.
		noise := 0.5
		if strings.HasSuffix(k, " ms") {
			noise = 20
		}
		if b, ok := before[k]; ok && b > 0 && v > b*1.2 && v-b > noise {
			slower = append(slower, fmt.Sprintf("%s %.1f, was %.1f", k, v, b))
		}
	}
	slices.Sort(said)
	if before == nil {
		before = map[string]float64{}
	}
	if len(slower) == 0 {
		for k, v := range results {
			before[k] = v
		}
		os.MkdirAll(file[:strings.LastIndexAny(file, `/\`)], 0o755)
		raw, _ := json.MarshalIndent(before, "", "  ")
		os.WriteFile(file, raw, 0o644)
	}
	if len(slower) > 0 {
		slices.Sort(slower)
		return warn("slower than the baseline by more than 20%: " + strings.Join(slower, "; "))
	}
	return note(strings.Join(said, ", "))
}

// ---- T10 ----

func (a *connect) restart() error {
	if err := a.needLab(); err != nil {
		return err
	}
	m, err := manifest()
	if err != nil {
		return err
	}
	count, err := a.lab.logCount()
	if err != nil {
		return err
	}
	long := "ping -n 296 127.0.0.1"
	name := "PING.EXE"
	if !a.windows() {
		long, name = "ping -c 296 127.0.0.4", "ping"
	}
	// Work under way when it goes: a long ping, from a channel kept open.
	errs := make(chan error, 1)
	go func() {
		errs <- a.s.channel(a.n, func(c *channel) error {
			if err := c.terminalOn(); err != nil {
				return err
			}
			if err := c.terminalType(long); err != nil {
				return err
			}
			if err := c.terminalSees("127.0.0", 10*time.Second); err != nil {
				return err
			}
			if err := a.lab.restart(); err != nil {
				return err
			}
			// The channel goes with the service.
			_, err := c.await("channel.close", 60*time.Second)
			if err != nil && !strings.Contains(err.Error(), "closed") && !strings.Contains(err.Error(), "websocket") && !strings.Contains(err.Error(), "EOF") {
				return fmt.Errorf("the channel across the restart: %v", err)
			}
			return nil
		})
	}()
	if err := <-errs; err != nil {
		return err
	}
	// Back online, a new channel has the screen, Files and input.
	for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(2 * time.Second) {
		list, err := devices(a.s)
		if err != nil {
			return err
		}
		online := false
		for _, n := range list {
			online = online || (n.ID == a.n.ID && n.Online)
		}
		if online {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("the Device did not come back online within 90s")
		}
	}
	var opened error
	for try := 0; try < 10; try++ {
		opened = a.s.channel(a.n, func(c *channel) error {
			// A computer with no desktop refuses the screen for good; Files still
			// has to answer, and there is no input to try.
			err := c.screenStart()
			_, screenless := err.(skipped)
			if err != nil && !screenless {
				return err
			}
			if !screenless {
				if err := c.picture(15 * time.Second); err != nil {
					return err
				}
			}
			if _, err := c.request("files.list", map[string]any{"path": ""}, 10*time.Second); err != nil {
				return err
			}
			if screenless {
				return nil
			}
			c.send("channel.input", map[string]any{"events": mouse})
			for until := time.Now().Add(2 * time.Second); time.Now().Before(until); {
				f, err := c.read(time.Until(until))
				if err != nil {
					break
				}
				if f.Method == "channel.input.refused" {
					return fmt.Errorf("input after the restart refused %v", f.Params["reason"])
				}
			}
			return nil
		})
		if opened == nil {
			break
		}
		time.Sleep(3 * time.Second)
	}
	if opened != nil {
		return fmt.Errorf("after the restart: %v", opened)
	}
	left, err := a.lab.processes(name, strings.TrimPrefix(long, "ping "))
	if err != nil {
		return err
	}
	if left != 0 {
		return fmt.Errorf("%d of %q outlived the restart", left, long)
	}
	lines, err := a.lab.logSince(count)
	if err != nil {
		return err
	}
	if n := countLines(lines, "System", "Started. Version "+m.Version+"."); n != 1 {
		return fmt.Errorf("the log says Started. Version %s. %d times", m.Version, n)
	}
	return nil
}

// ---- T15 ----

func (a *connect) idle() error {
	mark, err := auditMark(a.s)
	if err != nil {
		return err
	}
	var quiet, silent error
	together(func() {
		// Heartbeats every minute and nothing else: still open at twelve.
		quiet = a.s.channel(a.n, func(c *channel) error {
			for until := time.Now().Add(12 * time.Minute); time.Now().Before(until); {
				c.send("channel.heartbeat", map[string]any{})
				for next := time.Now().Add(time.Minute); time.Now().Before(next); {
					f, err := c.read(time.Until(next))
					if errors.Is(err, errNothingArrived) {
						break
					}
					if err != nil {
						return fmt.Errorf("the quiet channel ended: %v", err)
					}
					if f.Method == "channel.close" {
						return fmt.Errorf("the quiet channel was closed: %v", f.Params["reason"])
					}
				}
			}
			return nil
		})
	}, func() {
		// Nothing at all: closed idle within eleven minutes.
		silent = a.s.channel(a.n, func(c *channel) error {
			for until := time.Now().Add(11 * time.Minute); time.Now().Before(until); {
				f, err := c.read(time.Until(until))
				if err != nil {
					if strings.Contains(err.Error(), "Channel is idle.") {
						return nil
					}
					if errors.Is(err, errNothingArrived) {
						break
					}
					return err
				}
				if f.Method == "channel.close" {
					if f.Params["code"] != "idle" {
						return fmt.Errorf("closed: %v", f.Params["reason"])
					}
					return nil
				}
			}
			return errors.New("a silent channel was still open at eleven minutes")
		})
	})
	if quiet != nil || silent != nil {
		return errors.Join(quiet, silent)
	}
	rows, err := trailSince(a.s, mark, a.s.id)
	if err != nil {
		return err
	}
	if len(rows) != 2 {
		return fmt.Errorf("%d connect rows for the two channels", len(rows))
	}
	return nil
}

// ---- T19 ----

func joinPage(s *session) error {
	segment, err := aSegment(s)
	if err != nil {
		return err
	}
	policy, err := aPolicy(s)
	if err != nil {
		return err
	}
	code, err := s.want(201, "POST", "/api/join-codes", map[string]any{"label": "smoke", "segment_id": segment, "policy_id": policy})
	if err != nil {
		return err
	}
	c := joinCodeOf(code["code"])
	defer s.call("DELETE", "/api/join-codes/"+c, nil)
	for _, script := range []string{"/api/daemon/downloads/join.ps1", "/api/daemon/downloads/join.sh"} {
		body, err := fetch(script + "?code=" + c)
		if err != nil {
			return err
		}
		if !strings.Contains(string(body), c) || !strings.Contains(string(body), *appServer) {
			return fmt.Errorf("%s does not carry the code and this app server", script)
		}
	}
	page, err := fetch("/web/join")
	if err != nil {
		return err
	}
	lower := strings.ToLower(string(page))
	// A link into /api/daemon/downloads, a download attribute, or a control reading Download.
	if regexp.MustCompile(`<a[^>]+href="[^"]*/api/daemon/downloads/|<a[^>]*\sdownload[\s=>]|>\s*download\s*<`).MatchString(lower) {
		return errors.New("the join page offers a download")
	}
	return nil
}

// x25519Public is the public half of a key made from these 32 bytes: a
// viewer's key for a channel opened only to read its first word.
func x25519Public(seed []byte) []byte {
	key, err := ecdh.X25519().NewPrivateKey(seed)
	if err != nil {
		return seed
	}
	return key.PublicKey().Bytes()
}

// ---- T2, measured ----

// frameRates is a measurement, not a verdict: how many pictures a second and
// how many bytes reach a viewer, by the path and how long it takes to answer
// each one -- a phone decoding, a mobile link.
// The screen is kept changing while it measures, and put back after. It never
// fails; what it found is its note.
func (a *connect) frameRates() error {
	var lines []string
	say := func(format string, v ...any) { lines = append(lines, fmt.Sprintf(format, v...)) }
	stop, how, err := a.churnScreen()
	if stop != nil {
		defer stop()
	}
	if err != nil {
		say("the screen was not made to change (%v): pictures come only as it changes on its own", err)
	} else {
		say("the screen kept changing: %s", how)
	}
	// Each row on a channel of its own, as a page opened fresh: what one row
	// leaves undrawn does not hold back the next.
	fresh := a.onPath
	for _, path := range []string{"direct", "server"} {
		err := fresh(path, func(c *channel) error {
			if said, err := c.await("channel.people", 10*time.Second); err == nil {
				if n := len(firstListOf(said["people"])); n > 1 {
					say("%s: %d other channels on the Device (they share the capture, which grabs while any viewer has a picture asked for)", path, n-1)
				}
			}
			clip, list := c.roundTrips(10)
			say("%-6s round trip p50: clipboard ask %dms, files.list of the roots %dms", path, clip.Milliseconds(), list.Milliseconds())
			return nil
		})
		if err != nil {
			say("%s: %v", path, err)
			continue
		}
		for _, delay := range []time.Duration{0, 60 * time.Millisecond, 150 * time.Millisecond} {
			fresh(path, func(c *channel) error {
				got := c.frames(delay, 8*time.Second, nil)
				say("%-6s pictures %4d wide, %2d asked for ahead, answered after %3dms: %4.1f pictures/s, %5.1f KB each, %6.1f KB/s",
					path, got.width, got.ahead, delay.Milliseconds(), got.perSecond(), got.kbEach(), got.kbPerSecond())
				return nil
			})
		}
		// A quick viewer beside one that takes 150 ms to draw each picture: each
		// is sent at its own pace.
		fresh(path, func(quick *channel) error {
			return fresh(path, func(slow *channel) error {
				got := quick.frames(0, 8*time.Second, func() *frameCount {
					return slow.frames(150*time.Millisecond, 8*time.Second, nil)
				})
				say("%-6s two viewers: a quick one beside one drawing in 150ms gets %4.1f pictures/s, the slow one %4.1f",
					path, got.perSecond(), got.other.perSecond())
				return nil
			})
		})
		// Paused with two pictures never answered, as a page that lost them
		// would leave them: Play again on the same channel.
		fresh(path, func(c *channel) error {
			before := c.frames(0, 3*time.Second, nil)
			if _, err := c.screenStartWith(map[string]any{"fps": 20, "quality": 60}); err != nil {
				return err
			}
			c.ask(before.ahead - 1)
			for undrawn := 0; undrawn < 2; {
				f, err := c.read(5 * time.Second)
				if err != nil {
					break
				}
				if f.kind == wire.FramePicture {
					undrawn++
				}
			}
			after := c.frames(0, 8*time.Second, nil)
			say("%-6s pause and play on one channel: %4.1f pictures/s before; Play with pictures left unanswered at the pause, %4.1f after", path, before.perSecond(), after.perSecond())
			return nil
		})
	}
	return note("\n    " + strings.Join(lines, "\n    "))
}

// frameCount is what one viewer got in one stretch.
type frameCount struct {
	pictures, bytes, width int
	// How many pictures it kept asked for ahead.
	ahead int
	took  time.Duration
	// A second viewer measured at the same time.
	other *frameCount
}

func (f *frameCount) perSecond() float64 {
	if f == nil || f.took <= 0 {
		return 0
	}
	return float64(f.pictures) / f.took.Seconds()
}

func (f *frameCount) kbEach() float64 {
	if f == nil || f.pictures == 0 {
		return 0
	}
	return float64(f.bytes) / float64(f.pictures) / 1024
}

func (f *frameCount) kbPerSecond() float64 {
	if f == nil || f.took <= 0 {
		return 0
	}
	return float64(f.bytes) / 1024 / f.took.Seconds()
}

// frames starts the screen afresh, at the page's fps 20 and quality 60, asks
// for pictures ahead as the page does, and counts what arrives for this long,
// asking for one more delay after each could have been drawn -- one at a
// time, as a page draws them. beside, when there is one, runs alongside on
// another channel and is kept as other.
func (c *channel) frames(delay, wait time.Duration, beside func() *frameCount) *frameCount {
	got := &frameCount{}
	// Stopped first, so this viewer starts with nothing on its way.
	c.send("screen.stop", map[string]any{})
	c.drain(500 * time.Millisecond)
	got.ahead = c.ahead()
	started, err := c.screenStartWith(map[string]any{"fps": 20, "quality": 60})
	if err != nil {
		return got
	}
	got.width = int(toFloat(started["width"]))
	c.ask(got.ahead - 1)
	var other chan *frameCount
	if beside != nil {
		other = make(chan *frameCount, 1)
		go func() { other <- beside() }()
	}
	var free time.Time
	at := time.Now()
	for until := at.Add(wait); time.Now().Before(until); {
		f, err := c.read(time.Until(until))
		if err != nil {
			break
		}
		if f.kind != wire.FramePicture {
			continue
		}
		got.pictures++
		got.bytes += len(f.body)
		if w := widthOf(f.body); w > 0 {
			got.width = w
		}
		// Drawn once the one before it is, and delay after that.
		drawn := f.at
		if free.After(drawn) {
			drawn = free
		}
		drawn = drawn.Add(delay)
		free = drawn
		if wait := time.Until(drawn); wait > 0 {
			time.AfterFunc(wait, func() { c.ask(1) })
		} else {
			c.ask(1)
		}
	}
	got.took = time.Since(at)
	c.send("screen.stop", map[string]any{})
	if other != nil {
		got.other = <-other
	}
	c.drain(300 * time.Millisecond)
	return got
}

// roundTrips is the median of n asks each way the channel answers at once: the
// clipboard, which on Windows goes through the session's helper, and a list
// of the roots, which the Device answers itself.
func (c *channel) roundTrips(n int) (clipboard, list time.Duration) {
	ask := func(method string, params map[string]any) time.Duration {
		var took []time.Duration
		for i := 0; i < n; i++ {
			at := time.Now()
			// Answered is a round trip, with a result or refused.
			if _, err := c.request(method, params, 10*time.Second); err != nil && codeOf(err) == 0 {
				break
			}
			took = append(took, time.Since(at))
		}
		if len(took) == 0 {
			return 0
		}
		slices.Sort(took)
		return took[len(took)/2]
	}
	return ask("channel.clipboard", map[string]any{}),
		ask("files.list", map[string]any{"path": ""})
}

// churnScreen keeps the Device's screen changing: on Windows a PowerShell
// window titled vsfps printing numbers without end, opened through Run with
// keys sent on a channel; on Linux an xterm titled vsfps on the seat's
// display, as the person signed in there, printing the same. It answers how
// to stop it again, which ends exactly what it started.
func (a *connect) churnScreen() (stop func(), how string, err error) {
	if a.lab == nil {
		return nil, "", errors.New("no ssh to put it back with")
	}
	// The command lines are searched for this, written so that the search
	// itself does not hold it.
	const find = `$p='vs'+'fps'; @(Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -like ('*'+$p+'*') })`
	if a.windows() {
		stop = func() {
			a.lab.powershell(find + ` | ForEach-Object { Invoke-CimMethod -InputObject $_ -MethodName Terminate | Out-Null }`)
		}
		err = a.s.channel(a.n, func(c *channel) error {
			started, err := c.screenStartWith(map[string]any{"fps": 5, "quality": 40})
			if err != nil {
				return err
			}
			if started["input"] != true {
				return errors.New("the screen started without input")
			}
			if err := c.send("channel.input", map[string]any{"events": []map[string]any{
				{"type": "key", "key": "win+r"}, {"type": "wait", "ms": 1200},
				{"type": "type", "text": `powershell -NoExit -Command "$host.ui.RawUI.WindowTitle='vsfps'; while(1){Get-Random}"`},
				{"type": "wait", "ms": 300}, {"type": "key", "key": "enter"},
			}}); err != nil {
				return err
			}
			// The keys are typed before the channel goes.
			c.drain(4 * time.Second)
			return nil
		})
		if err != nil {
			return stop, "", err
		}
		out, err := a.lab.powershell(find + `.Count`)
		if err != nil {
			return stop, "", err
		}
		if strings.TrimSpace(out) == "0" {
			return stop, "", errors.New("the vsfps window did not start")
		}
		return stop, "a PowerShell window printing Get-Random, opened through Win+R", nil
	}
	as := `N=$(loginctl show-session "$(loginctl show-seat seat0 -p ActiveSession --value)" -p Name --value); U=$(id -u $N); D=$(tr "\0" "\n" </proc/$(pgrep -u $N -o gnome-shell)/environ 2>/dev/null | sed -n "s/^DISPLAY=//p"); D=${D:-:0};`
	stop = func() {
		a.lab.ssh(as + ` sudo pkill -u $N -f '[x]term -T vsfps'; sudo pkill -u $N -f '[v]sfps-loop'; true`)
	}
	if _, err := a.lab.ssh(as + ` sudo -u $N env DISPLAY=$D XAUTHORITY=/run/user/$U/gdm/Xauthority setsid -f xterm -T vsfps -geometry 160x50+0+0 -e bash -c 'while :; do echo vsfps-loop $RANDOM $RANDOM $RANDOM; done' >/dev/null 2>&1`); err != nil {
		return stop, "", err
	}
	time.Sleep(2 * time.Second)
	out, err := a.lab.ssh(as + ` pgrep -c -u $N -f '[v]sfps-loop' || true`)
	if err != nil {
		return stop, "", err
	}
	if strings.TrimSpace(out) == "0" {
		return stop, "", errors.New("the vsfps xterm did not start")
	}
	return stop, "an xterm printing numbers without end, on the seat's display", nil
}

// ---- T2, latency measured ----

// latency is a measurement, not a verdict: of the time from a key to the
// picture that shows it, how much is the network and how much is the app. The
// network alone is a fresh HTTPS connection to the app server, from here and from
// the Device; the app with no work is channel.ping with the screen off; with
// work, the same while pictures stream and the screen keeps changing; and a key
// is timed to the first picture after it, the screen otherwise still. It never
// fails; what it found is its note.
func (a *connect) latency() error {
	var lines []string
	say := func(format string, v ...any) { lines = append(lines, fmt.Sprintf(format, v...)) }
	say("network, a fresh HTTPS connection to the app server from here: %s", edgeFromHere(6))
	if a.lab != nil {
		say("network, the same from the Device: %s", a.edgeFromDevice(6))
	}
	paths := []string{"direct", "server"}
	// Each fresh connection can take its own way to the app server, so what is taken
	// from what is measured on the same channel: the ping first, screen off.
	idlePing := func(c *channel, path string) (time.Duration, error) {
		p, err := c.pings(30)
		if err != nil {
			return 0, err
		}
		say("%-6s channel.ping, screen off, 30 one after another: %s", path, p)
		p50, _ := percentiles(p.took)
		return p50, nil
	}
	// A key, the screen still: a window of its own that writes back what is typed.
	setup, err := a.keyTarget()
	if err != nil {
		say("keys: %v", err)
	} else {
		for _, path := range paths {
			err := a.onPath(path, func(c *channel) error {
				ping, err := idlePing(c, path)
				if err != nil {
					return err
				}
				started := time.Now()
				on, err := c.watchScreen()
				if err != nil {
					return err
				}
				if on["input"] != true {
					return errors.New("the screen started without input")
				}
				if err := setup(c); err != nil {
					return err
				}
				// Past the first picture, the whole screen, and whatever the start
				// moved.
				c.keepUp(time.Until(started.Add(2*time.Second)), nil)
				k, err := c.keyLatency(20, map[string]any{"type": "type", "text": "j"})
				if err != nil {
					return err
				}
				p50, p95 := percentiles(k.took)
				say("%-6s   a key to its picture on that channel, fps 20 quality 60 at %dx%d, 20 keys: p50 %dms, p95 %dms, %d/20 answered; that picture %.1f KB in %s tiles of 64 px; %.1f pictures a key; %d pictures in 1.5s with no key",
					path, int(toFloat(on["width"])), int(toFloat(on["height"])), p50.Milliseconds(), p95.Milliseconds(), len(k.took), k.kbEach(), k.tiles(), k.perKey, k.idle)
				say("%-6s   so beyond the round trip: %dms at p50 for input, the redraw, the capture's wait, the encode and the send",
					path, (p50 - ping).Milliseconds())
				return nil
			})
			if err != nil {
				say("%-6s keys: %v", path, err)
			}
		}
		a.endKeyTarget()
	}
	// With work: the same pings while pictures stream and the screen changes.
	stop, how, err := a.churnScreen()
	if stop != nil {
		defer stop()
	}
	if err != nil {
		say("the screen was not made to change (%v)", err)
	} else {
		say("the screen kept changing: %s", how)
	}
	for _, path := range paths {
		err := a.onPath(path, func(c *channel) error {
			ping, err := idlePing(c, path)
			if err != nil {
				return err
			}
			if _, err := c.watchScreen(); err != nil {
				return err
			}
			c.keepUp(2*time.Second, nil)
			p, err := c.pings(30)
			if err != nil {
				return err
			}
			say("%-6s   then pictures streaming on that channel (fps 20, quality 60, one more asked for as each arrives): %s; beside %.1f pictures/s, %.1f KB each, %.0f KB/s",
				path, p, p.got.perSecond(), p.got.kbEach(), p.got.kbPerSecond())
			p50, _ := percentiles(p.took)
			say("%-6s   so held up by pictures: %dms at p50", path, (p50 - ping).Milliseconds())
			return nil
		})
		if err != nil {
			say("%-6s channel.ping, pictures streaming: %v", path, err)
		}
	}
	return note("\n    " + strings.Join(lines, "\n    "))
}

// onPath opens a channel of its own, as a page opened fresh, on the direct
// path or on the app server.
func (a *connect) onPath(path string, use func(c *channel) error) error {
	return a.s.channel(a.n, func(c *channel) error {
		if path == "direct" {
			if err := c.goDirect(15 * time.Second); err != nil {
				return fmt.Errorf("direct did not open: %v", err)
			}
		}
		return use(c)
	})
}

// percentiles is the median and the 95th percentile.
func percentiles(took []time.Duration) (p50, p95 time.Duration) {
	if len(took) == 0 {
		return 0, 0
	}
	sorted := slices.Clone(took)
	slices.Sort(sorted)
	return sorted[len(sorted)/2], sorted[(len(sorted)*95+99)/100-1]
}

// watchScreen starts the screen at the page's fps 20 and quality 60 and asks
// for pictures ahead as the page does: a round trip's worth, the start itself
// being the first.
func (c *channel) watchScreen() (map[string]any, error) {
	ahead := c.ahead()
	on, err := c.screenStartWith(map[string]any{"fps": 20, "quality": 60})
	if err != nil {
		return nil, err
	}
	return on, c.ask(ahead - 1)
}

// askAgain counts a picture into got and asks for one more, at once, as a page
// that keeps up does. It answers whether f was a picture.
func (c *channel) askAgain(f frame, got *frameCount) bool {
	if f.kind != wire.FramePicture {
		return false
	}
	if got != nil {
		got.pictures++
		got.bytes += len(f.body)
	}
	c.ask(1)
	return true
}

// keepUp reads for this long, asking for one more picture as each arrives.
func (c *channel) keepUp(wait time.Duration, got *frameCount) {
	for until := time.Now().Add(wait); time.Now().Before(until); {
		f, err := c.read(time.Until(until))
		if err != nil {
			return
		}
		c.askAgain(f, got)
	}
}

// pingTimes is what pings found: each round trip, and the Device's part of
// it from the pong -- from reading the ping to answering it, by its own clock --
// with the rest the network's, both ways, and the pong's wait to go out.
type pingTimes struct {
	took, device, network []time.Duration
	got                   *frameCount
}

func (p pingTimes) String() string {
	ms := func(d []time.Duration) string {
		p50, p95 := percentiles(d)
		return fmt.Sprintf("p50 %dms, p95 %dms", p50.Milliseconds(), p95.Milliseconds())
	}
	return fmt.Sprintf("%s; the Device's part %s, the network's %s", ms(p.took), ms(p.device), ms(p.network))
}

// pings is n channel.ping round trips one after another, a moment apart,
// keeping up with any pictures meanwhile.
func (c *channel) pings(n int) (pingTimes, error) {
	p := pingTimes{got: &frameCount{}}
	from := time.Now()
	for i := 1; i <= n; i++ {
		at := time.Now()
		id, err := c.call("channel.ping", map[string]any{})
		if err != nil {
			return p, err
		}
		for {
			f, err := c.read(time.Until(at.Add(5 * time.Second)))
			if err != nil {
				return p, fmt.Errorf("ping %d: %v", i, err)
			}
			if c.askAgain(f, p.got) {
				continue
			}
			if f.Method == "channel.close" {
				return p, fmt.Errorf("closed: %v", f.Params["reason"])
			}
			if f.reply && f.id == id {
				if err := f.failed(); err != nil {
					return p, fmt.Errorf("ping %d: %v", i, err)
				}
				took := f.at.Sub(at)
				device := time.Duration(toFloat(f.Params["answered"])-toFloat(f.Params["arrived"])) * time.Millisecond
				p.took = append(p.took, took)
				p.device = append(p.device, device)
				p.network = append(p.network, took-device)
				break
			}
		}
		// Not in step with the pictures, which go every 50 ms.
		c.keepUp(37*time.Millisecond, p.got)
	}
	p.got.took = time.Since(from)
	return p, nil
}

// keyTimes is what keyLatency found.
type keyTimes struct {
	took []time.Duration
	// The first picture after each key.
	bytes, tileCounts []int
	perKey            float64
	idle              int
}

func (k keyTimes) kbEach() float64 {
	sum := 0
	for _, b := range k.bytes {
		sum += b
	}
	if len(k.bytes) == 0 {
		return 0
	}
	return float64(sum) / float64(len(k.bytes)) / 1024
}

// tiles is how many tiles the first pictures held, least to most, or "whole"
// for a picture of the whole screen.
func (k keyTimes) tiles() string {
	if len(k.tileCounts) == 0 {
		return "no"
	}
	lo, hi := slices.Min(k.tileCounts), slices.Max(k.tileCounts)
	word := func(n int) string {
		if n < 0 {
			return "whole"
		}
		return fmt.Sprint(n)
	}
	if lo == hi {
		return word(lo)
	}
	return word(lo) + "-" + word(hi)
}

// keyLatency sends one key at a time and times each to the first picture that
// arrives after it, n times, each key 400 ms after the one before it or 100 ms
// after its picture. First, pictures are counted for a second and a half with
// no key at all: anything there is something else moving on the screen.
func (c *channel) keyLatency(n int, key map[string]any) (keyTimes, error) {
	var k keyTimes
	quiet := &frameCount{}
	c.keepUp(1500*time.Millisecond, quiet)
	k.idle = quiet.pictures
	all := &frameCount{}
	for i := 0; i < n; i++ {
		at := time.Now()
		if err := c.send("channel.input", map[string]any{"events": []map[string]any{key}}); err != nil {
			return k, err
		}
		for {
			f, err := c.read(time.Until(at.Add(3 * time.Second)))
			if errors.Is(err, errNothingArrived) {
				break
			}
			if err != nil {
				return k, err
			}
			if f.Method == "channel.close" {
				return k, fmt.Errorf("closed: %v", f.Params["reason"])
			}
			if !c.askAgain(f, all) {
				continue
			}
			k.took = append(k.took, f.at.Sub(at))
			k.bytes = append(k.bytes, len(f.body))
			tiles := -1
			if bytes.HasPrefix(f.body, []byte("VST1")) && len(f.body) >= 10 {
				tiles = int(f.body[8])<<8 | int(f.body[9])
			}
			k.tileCounts = append(k.tileCounts, tiles)
			break
		}
		c.keepUp(max(time.Until(at.Add(400*time.Millisecond)), 100*time.Millisecond), all)
	}
	k.perKey = float64(all.pictures) / float64(n)
	return k, nil
}

// keyTarget is somewhere a typed key shows at once, with no caret blinking
// beside it and nothing else changing: on Windows a PowerShell window titled
// vskey, opened through Win+R, its cursor hidden, writing back each key it
// reads; on Linux an xterm titled vskey running cat on the seat's display, as
// the person signed in there, clicked into. setup readies it on a channel;
// endKeyTarget ends exactly it once both paths are done.
func (a *connect) keyTarget() (setup func(c *channel) error, err error) {
	if a.lab == nil {
		return nil, errors.New("no ssh to put it back with")
	}
	if a.windows() {
		opened := false
		setup = func(c *channel) error {
			// Opened once; it keeps the focus from one channel to the next.
			if opened {
				return nil
			}
			opened = true
			if err := c.send("channel.input", map[string]any{"events": []map[string]any{
				{"type": "key", "key": "win+r"}, {"type": "wait", "ms": 1200},
				{"type": "type", "text": `powershell -NoExit -Command "$host.ui.RawUI.WindowTitle='vskey'; [Console]::CursorVisible=$false; while(1){[Console]::Write([Console]::ReadKey($true).KeyChar)}"`},
				{"type": "wait", "ms": 300}, {"type": "key", "key": "enter"},
			}}); err != nil {
				return err
			}
			c.keepUp(4*time.Second, nil)
			out, err := a.lab.powershell(findVskey + `.Count`)
			if err != nil {
				return err
			}
			if strings.TrimSpace(out) == "0" {
				return errors.New("the vskey window did not start")
			}
			return nil
		}
		return setup, nil
	}
	as := `N=$(loginctl show-session "$(loginctl show-seat seat0 -p ActiveSession --value)" -p Name --value); U=$(id -u $N); D=$(tr "\0" "\n" </proc/$(pgrep -u $N -o gnome-shell)/environ 2>/dev/null | sed -n "s/^DISPLAY=//p"); D=${D:-:0}; X="sudo -u $N env DISPLAY=$D XAUTHORITY=/run/user/$U/gdm/Xauthority";`
	if _, err := a.lab.ssh(as + ` $X setsid -f xterm -T vskey -geometry 80x24+0+0 -e bash -c 'cat; : vskey-cat' >/dev/null 2>&1; sleep 1.5`); err != nil {
		return nil, err
	}
	out, err := a.lab.ssh(as + ` $X xwininfo -name vskey | grep -E 'Absolute|Width|Height'`)
	if err != nil {
		a.endKeyTarget()
		return nil, fmt.Errorf("the vskey xterm did not start: %v", err)
	}
	var x, y, w, h int
	for _, line := range strings.Split(out, "\n") {
		name, value, _ := strings.Cut(line, ":")
		n, _ := strconv.Atoi(strings.TrimSpace(value))
		switch strings.TrimSpace(name) {
		case "Absolute upper-left X":
			x = n
		case "Absolute upper-left Y":
			y = n
		case "Width":
			w = n
		case "Height":
			h = n
		}
	}
	if w == 0 || h == 0 {
		a.endKeyTarget()
		return nil, fmt.Errorf("the vskey xterm has no size: %.200s", out)
	}
	screen, err := a.lab.ssh(as + ` $X xdpyinfo | grep dimensions`)
	var sw, sh int
	if m := regexp.MustCompile(`(\d+)x(\d+) pixels`).FindStringSubmatch(screen); err == nil && m != nil {
		sw, _ = strconv.Atoi(m[1])
		sh, _ = strconv.Atoi(m[2])
	}
	if sw == 0 || sh == 0 {
		a.endKeyTarget()
		return nil, fmt.Errorf("the screen's size: %.200s", screen)
	}
	setup = func(c *channel) error {
		click := map[string]any{"type": "click", "x": float64(x+w/2) / float64(sw), "y": float64(y+h/2) / float64(sh)}
		if err := c.send("channel.input", map[string]any{"events": []map[string]any{click}}); err != nil {
			return err
		}
		c.keepUp(800*time.Millisecond, nil)
		return nil
	}
	return setup, nil
}

// findVskey is the processes whose command line holds vskey, written so that
// the search itself does not.
const findVskey = `$p='vs'+'key'; @(Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -like ('*'+$p+'*') })`

// endKeyTarget ends the vskey window or xterm and what it runs, and nothing
// else.
func (a *connect) endKeyTarget() {
	if a.lab == nil {
		return
	}
	if a.windows() {
		a.lab.powershell(findVskey + ` | ForEach-Object { Invoke-CimMethod -InputObject $_ -MethodName Terminate | Out-Null }`)
		return
	}
	a.lab.ssh(`N=$(loginctl show-session "$(loginctl show-seat seat0 -p ActiveSession --value)" -p Name --value); sudo pkill -u $N -f '[x]term -T vskey'; sudo pkill -u $N -f '[v]skey-cat'; true`)
}

// edgeTimes is a few fresh HTTPS requests to the app server: the median TCP
// connect, TLS handshake and first byte after the request.
type edgeTimes struct {
	connect, tls, first []time.Duration
}

func (e edgeTimes) String() string {
	if len(e.connect) == 0 {
		return "no answer"
	}
	median := func(d []time.Duration) int64 { p50, _ := percentiles(d); return p50.Milliseconds() }
	least := func(d []time.Duration) int64 { return slices.Min(d).Milliseconds() }
	return fmt.Sprintf("TCP connect p50 %dms (least %d), TLS p50 %dms (least %d), first byte p50 %dms, %d tries",
		median(e.connect), least(e.connect), median(e.tls), least(e.tls), median(e.first), len(e.connect))
}

// edgeFromHere is n fresh requests from this computer.
func edgeFromHere(n int) edgeTimes {
	var e edgeTimes
	for i := 0; i < n; i++ {
		var connect, tlsTook, first time.Duration
		var connectAt, tlsAt, wrote time.Time
		trace := &httptrace.ClientTrace{
			ConnectStart:      func(string, string) { connectAt = time.Now() },
			ConnectDone:       func(string, string, error) { connect = time.Since(connectAt) },
			TLSHandshakeStart: func() { tlsAt = time.Now() },
			TLSHandshakeDone:  func(tls.ConnectionState, error) { tlsTook = time.Since(tlsAt) },
			WroteRequest:      func(httptrace.WroteRequestInfo) { wrote = time.Now() },
			GotFirstResponseByte: func() {
				first = time.Since(wrote)
			},
		}
		ctx, cancel := context.WithTimeout(httptrace.WithClientTrace(context.Background(), trace), 10*time.Second)
		req, _ := http.NewRequestWithContext(ctx, "GET", *appServer+"/web/", nil)
		resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: ws.AnyCertificate}}).Do(req)
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			e.connect = append(e.connect, connect)
			e.tls = append(e.tls, tlsTook)
			e.first = append(e.first, first)
		}
		cancel()
	}
	return e
}

// edgeFromDevice is n fresh requests from the Device, by curl over ssh.
func (a *connect) edgeFromDevice(n int) edgeTimes {
	format := `T %{time_namelookup} %{time_connect} %{time_appconnect} %{time_starttransfer}\n`
	command := fmt.Sprintf(`for i in $(seq %d); do curl -sk -o /dev/null -w '%s' %s/; done`, n, format, *appServer)
	if a.windows() {
		command = fmt.Sprintf(`for /L %%i in (1,1,%d) do @curl.exe -sk -o NUL -w "%s" %s/`, n, format, *appServer)
	}
	out, _ := a.lab.ssh(command)
	var e edgeTimes
	for _, line := range strings.Split(out, "\n") {
		var lookup, connect, handshake, start float64
		if n, _ := fmt.Sscanf(strings.TrimSpace(line), "T %f %f %f %f", &lookup, &connect, &handshake, &start); n != 4 {
			continue
		}
		seconds := func(f float64) time.Duration { return time.Duration(f * float64(time.Second)) }
		e.connect = append(e.connect, seconds(connect-lookup))
		e.tls = append(e.tls, seconds(handshake-connect))
		e.first = append(e.first, seconds(start-handshake))
	}
	return e
}

// ---- T2, the routes measured ----

// viewerRoute is one way a viewer reaches the Device: a direct path narrowed
// to one kind of pair, or the app server alone, with no direct path offered.
type viewerRoute struct {
	name   string
	direct bool
	via    direct.DirectRoute
}

var viewerRoutes = []viewerRoute{
	{"direct, LAN", true, direct.RouteAny},
	{"server", false, direct.RouteAny},
	{"direct, internet", true, direct.RouteSTUN},
}

// routes is a measurement, not a verdict: the same probe on each way a viewer
// can reach the Device -- direct on this network, the app server alone, and direct
// across the internet by STUN alone -- with the
// pair ICE chose for each direct path that opened. A ping and its Device's
// part, a key to its picture and files each way with the screen still;
// pictures a second with the screen changing. It never fails; what it found is
// its note.
func (a *connect) routes() error {
	var lines []string
	say := func(format string, v ...any) { lines = append(lines, fmt.Sprintf(format, v...)) }
	defer a.removeRouteFiles()
	// Which routes did not open, so the screen changing is not tried on them
	// again.
	closed := map[string]bool{}
	body := make([]byte, routeFile)
	rand.Read(body)
	setup, err := a.keyTarget()
	if err != nil {
		say("keys: %v", err)
	}
	for _, r := range viewerRoutes {
		err := a.onRoute(r, func(c *channel, pair string) error {
			say("%-16s %s", r.name, pair)
			p, err := c.pings(30)
			if err != nil {
				return err
			}
			say("%-16s   channel.ping, screen off, 30: %s", r.name, p)
			if setup != nil {
				on, err := c.watchScreen()
				if err != nil {
					return err
				}
				if on["input"] != true {
					return errors.New("the screen started without input")
				}
				if err := setup(c); err != nil {
					return err
				}
				c.keepUp(2*time.Second, nil)
				k, err := c.keyLatency(20, map[string]any{"type": "type", "text": "j"})
				if err != nil {
					return err
				}
				p50, p95 := percentiles(k.took)
				say("%-16s   a key to its picture, fps 20 quality 60 at %dx%d, 20 keys: p50 %dms, p95 %dms, %d/20 answered; that picture %.1f KB; %d pictures in 1.5s with no key",
					r.name, int(toFloat(on["width"])), int(toFloat(on["height"])), p50.Milliseconds(), p95.Milliseconds(), len(k.took), k.kbEach(), k.idle)
				c.send("screen.stop", map[string]any{})
				c.drain(300 * time.Millisecond)
			}
			up, down, err := c.fileSpeeds(tempDir(a.n), body, 2)
			if err != nil {
				return err
			}
			say("%-16s   %d MB, twice each way: up %.1f MB/s, down %.1f MB/s", r.name, routeFile>>20, up, down)
			return nil
		})
		if err != nil {
			if errors.As(err, new(errNotEstablished)) {
				closed[r.name] = true
			}
			say("%-16s %v", r.name, err)
		}
	}
	if setup != nil {
		a.endKeyTarget()
	}
	stop, how, err := a.churnScreen()
	if stop != nil {
		defer stop()
	}
	if err != nil {
		say("the screen was not made to change (%v)", err)
		return note("\n    " + strings.Join(lines, "\n    "))
	}
	say("the screen kept changing: %s", how)
	for _, r := range viewerRoutes {
		if closed[r.name] {
			continue
		}
		err := a.onRoute(r, func(c *channel, pair string) error {
			got := c.frames(0, 8*time.Second, nil)
			say("%-16s   screen changing, 8s: %.1f pictures/s, %.1f KB each, %.0f KB/s (%s)", r.name, got.perSecond(), got.kbEach(), got.kbPerSecond(), pair)
			return nil
		})
		if err != nil {
			say("%-16s   screen changing: %v", r.name, err)
		}
	}
	return note("\n    " + strings.Join(lines, "\n    "))
}

// The file each route moves up and down.
const routeFile = 32 << 20

// errNotEstablished is a direct path that did not open on the route asked for.
type errNotEstablished struct{ why error }

func (e errNotEstablished) Error() string { return "not established: " + e.why.Error() }

// onRoute opens a channel of its own on one route and hands it over with the
// pair ICE chose, which for a direct path has to be the kind the route asked
// for: across the internet, the Device's server-reflexive address.
func (a *connect) onRoute(r viewerRoute, use func(c *channel, pair string) error) error {
	return a.s.channel(a.n, func(c *channel) error {
		if !r.direct {
			return use(c, "the app server, no direct path offered")
		}
		c.ch.Route = r.via
		if err := c.goDirect(15 * time.Second); err != nil {
			return errNotEstablished{err}
		}
		pair := c.ch.Direct().Pair()
		_, remote, _ := strings.Cut(pair, " to ")
		kind := strings.Fields(remote + " ?")[0]
		if r.via == direct.RouteSTUN && kind != "srflx" && kind != "prflx" {
			return fmt.Errorf("opened on another kind of pair: %s", pair)
		}
		return use(c, "pair "+pair)
	})
}

// fileSpeeds puts body up and takes it back down, times each way, n times,
// deleting each copy as it goes, and answers the MB a second each way.
func (c *channel) fileSpeeds(into string, body []byte, n int) (up, down float64, err error) {
	var upTook, downTook time.Duration
	for i := 0; i < n; i++ {
		at := time.Now()
		path, err := c.put(into, fmt.Sprintf("smoke-route-%d.bin", time.Now().UnixNano()), body)
		if err != nil {
			return 0, 0, err
		}
		upTook += time.Since(at)
		at = time.Now()
		back, err := c.get(path, len(body))
		downTook += time.Since(at)
		c.request("files.delete", map[string]any{"name": path}, 10*time.Second)
		if err != nil {
			return 0, 0, err
		}
		if !bytes.Equal(back, body) {
			return 0, 0, errors.New("what came back is not what went")
		}
	}
	mb := float64(n*len(body)) / (1 << 20)
	return mb / upTook.Seconds(), mb / downTook.Seconds(), nil
}

// removeRouteFiles deletes any copy a transfer that failed left behind, and
// nothing else.
func (a *connect) removeRouteFiles() {
	if a.lab == nil {
		return
	}
	if a.windows() {
		a.lab.powershell(`Remove-Item -Force -ErrorAction SilentlyContinue 'C:\Windows\Temp\smoke-route-*.bin'`)
		return
	}
	a.lab.ssh(`sudo rm -f /tmp/smoke-route-*.bin`)
}

// trays is a question reaching somebody signed in over RDP: a tray with no
// --link has no way to be asked, and the prompt runs out with nobody seeing it.
// Run after a restart, which is when a tray can start before what it links to.
func (a *connect) trays() error {
	if err := a.needLab(); err != nil {
		return err
	}
	if !a.windows() {
		return skip("trays are Windows only")
	}
	out, err := a.lab.powershell(`Get-CimInstance Win32_Process | Where-Object Name -eq vsmachine.exe | ForEach-Object { $_.CommandLine }`)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, a.lab.exe) && strings.Contains(line, `" tray`) && !strings.Contains(line, "--link") {
			return fmt.Errorf("a tray has no link: %s", strings.TrimSpace(line))
		}
	}
	return nil
}
