package jumpdevice

import (
	"bytes"
	"context"
	"image"
	"image/draw"
	"image/jpeg"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/nakagami/grdp"
)

// ---- a remote desktop ----
//
// A Windows host or an xrdp server reached over RDP, by a client compiled into
// this binary. Like a Web Jump Device's page it is shown on the Screen: the
// host's desktop is drawn here, rectangle by rectangle, and leaves as whole
// pictures; the Screen's pointer and keys go back as RDP input. The connection
// stays open with nobody on it; once Clear session or the host closes it, the host
// still keeps its own session, open for the next to sign in.
//
// Known limits of the client: NLA is NTLM only, and the host's TLS
// certificate is not checked, so it cannot be pinned the way an SSH host key
// is. The password is handed to the client once; it holds it for the life of
// the connection and nothing here keeps it.

const (
	// pictureEvery is the fastest pictures leave: about 15 a second.
	pictureEvery = 66 * time.Millisecond
	// pictureQuality is the JPEG quality, as a Web page's screencast uses.
	pictureQuality = 60
	// resizeSettle is how long a new size must hold before the host is asked
	// for it, since each change makes it redraw the whole desktop.
	resizeSettle = 500 * time.Millisecond
	// desktopMost is the largest a desktop is drawn.
	desktopMost = 4096
)

// quietClient sends the RDP client's own log nowhere: it logs through the
// process's default slog, which nothing else in vsmachine uses, and none of
// it may reach stdout or audit.log.
var quietClient sync.Once

type rdpSession struct {
	client *grdp.RdpClient
	desk   *Desktop
	out    func([]byte)
	closed func(error)
	once   sync.Once
	stop   chan struct{}
	ending atomic.Bool
	ended  atomic.Bool

	// The pointer's place in pixels, the size last asked of the host, the
	// size waiting to be asked for and since when, and the last text the
	// host's clipboard sent.
	mu     sync.Mutex
	x, y   int
	asked  image.Point
	want   image.Point
	wantAt time.Time
	copied string
}

func openRDP(t Target, out func([]byte), closed func(error)) (Session, error) {
	quietClient.Do(func() { slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil))) })
	width, height := rdpSize(t.Cols, t.Rows)
	s := &rdpSession{desk: NewDesktop(width, height), out: out, closed: closed, stop: make(chan struct{}),
		asked: image.Pt(width, height)}
	address := net.JoinHostPort(t.Address, strconv.Itoa(t.Port))
	s.client = grdp.NewRdpClient(address, width, height, func(hostPort string) (net.Conn, error) {
		return (&net.Dialer{Timeout: dialWait}).DialContext(context.Background(), "tcp", hostPort)
	})
	// Signed in is the host's first "ready": an error or a close before it is
	// Login's to answer, after it the session ending.
	var ready atomic.Bool
	s.client.OnReady(func() { ready.Store(true) })
	s.client.OnError(func(error) {
		if ready.Load() {
			s.gone()
		}
	})
	s.client.OnClose(func() {
		if ready.Load() {
			s.gone()
		}
	})
	s.client.OnBitmap(s.desk.Draw)
	// The desktop is the size the host says it is, whatever was asked for.
	s.client.OnDesktopSize(func(width, height int) {
		s.desk.Resize(min(width, desktopMost), min(height, desktopMost))
	})
	s.client.OnClipboard(func(text string) {
		s.mu.Lock()
		s.copied = text
		s.mu.Unlock()
	}, func() string { return "" })
	domain, user := SplitUser(t.User)
	if err := s.client.Login(domain, user, t.Password); err != nil {
		s.Close()
		return nil, rdpRefusal(err)
	}
	if s.ended.Load() {
		return nil, wire.ErrDisconnected
	}
	go s.paint()
	return s, nil
}

// rdpRefusal is a Login that failed, as the templates say it.
func rdpRefusal(err error) error {
	said := err.Error()
	switch {
	case strings.HasPrefix(said, "[dial err]"):
		return wire.NoResponse("did_not_answer", "Target")
	case strings.Contains(said, "access denied"), strings.Contains(said, "logon failure"):
		return wire.PeerRefused("sign_in_refused", "RDP", "authentication failed")
	}
	return wire.Failed(wire.CodeFailed, "RDP connection", strings.NewReplacer("[", "", "]", "").Replace(said))
}

// SplitUser is a user typed as DOMAIN\user or user@domain, split into the
// domain and the user. A user with neither has no domain.
func SplitUser(typed string) (domain, user string) {
	typed = strings.TrimSpace(typed)
	if d, u, ok := strings.Cut(typed, `\`); ok {
		return d, u
	}
	if i := strings.LastIndex(typed, "@"); i > 0 {
		return typed[i+1:], typed[:i]
	}
	return "", typed
}

// rdpSize is a desktop's size from the space it is shown in: as a page's, and
// an even width, which RDP asks for.
func rdpSize(width, height int) (int, int) {
	return clampPixels(width, 1280) &^ 1, clampPixels(height, 800)
}

// paint sends the desktop as one picture whenever it has changed, never
// faster than pictureEvery, one encoding at a time; and asks the host for a
// new size once one has held still.
func (s *rdpSession) paint() {
	tick := time.NewTicker(pictureEvery)
	defer tick.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-tick.C:
		}
		s.mu.Lock()
		want := s.want
		settled := want != (image.Point{}) && time.Since(s.wantAt) >= resizeSettle
		if settled {
			s.want = image.Point{}
		}
		s.mu.Unlock()
		if settled {
			s.client.SetResolution(want.X, want.Y)
		}
		if picture := s.desk.Picture(); picture != nil {
			s.out(picture)
		}
	}
}

// Resize is the space the desktop is shown in. The host is asked for it once
// it holds still, and the desktop takes the size the host then says
// (OnDesktopSize): one that refuses stays the size it was, and the web app
// scales the picture either way. The desktop never follows what was asked by
// itself, since rectangles the host drew at the old size are still arriving.
func (s *rdpSession) Resize(width, height int) {
	w, h := rdpSize(width, height)
	s.mu.Lock()
	defer s.mu.Unlock()
	if image.Pt(w, h) == s.asked {
		s.want = image.Point{}
		return
	}
	s.asked, s.want, s.wantAt = image.Pt(w, h), image.Pt(w, h), time.Now()
}

func (s *rdpSession) Write([]byte) error { return nil }

// gone is the connection ending by itself.
func (s *rdpSession) gone() {
	if s.ending.Load() {
		return
	}
	s.ended.Store(true)
	s.end()
	s.closed(wire.ErrDisconnected)
}

func (s *rdpSession) Close() {
	s.ending.Store(true)
	s.end()
}

func (s *rdpSession) end() {
	s.once.Do(func() {
		close(s.stop)
		s.client.Close()
	})
}

// ---- the desktop, drawn ----

// Desktop is a remote desktop drawn from the rectangles its host sends, and
// sent on as one whole picture: whoever joins next is given only the last.
type Desktop struct {
	mu    sync.Mutex
	img   *image.RGBA
	tile  *image.RGBA
	dirty bool
	// shot is the copy a picture is encoded from, outside the lock.
	shot *image.RGBA
}

func NewDesktop(width, height int) *Desktop {
	return &Desktop{img: image.NewRGBA(image.Rect(0, 0, width, height)), dirty: true}
}

// Size is the desktop's size in pixels.
func (d *Desktop) Size() image.Point {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.img.Bounds().Size()
}

// Draw draws the rectangles a host sent, each clipped to the desktop: a
// rectangle past the edge was drawn at a size the desktop is no longer.
func (d *Desktop) Draw(bitmaps []grdp.Bitmap) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range bitmaps {
		b := &bitmaps[i]
		if b.Width <= 0 || b.Height <= 0 {
			continue
		}
		// A bitmap's rows may be padded past the rectangle it fills, whose
		// right and bottom are inclusive.
		w, h := b.Width, b.Height
		if r := b.DestRight - b.DestLeft + 1; r > 0 && r < w {
			w = r
		}
		if r := b.DestBottom - b.DestTop + 1; r > 0 && r < h {
			h = r
		}
		at := image.Rect(b.DestLeft, b.DestTop, b.DestLeft+w, b.DestTop+h)
		if !at.Overlaps(d.img.Bounds()) {
			continue
		}
		d.tile = b.FillRGBA(d.tile)
		draw.Draw(d.img, at, d.tile, image.Point{}, draw.Src)
		d.dirty = true
	}
}

// Resize is the desktop at a new size, what it shows kept from the top left.
func (d *Desktop) Resize(width, height int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if width <= 0 || height <= 0 || d.img.Bounds().Size() == image.Pt(width, height) {
		return
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), d.img, image.Point{}, draw.Src)
	d.img, d.dirty = img, true
}

// Picture is the whole desktop as a JPEG when it has changed since the last,
// nil when it has not.
func (d *Desktop) Picture() []byte {
	d.mu.Lock()
	if !d.dirty {
		d.mu.Unlock()
		return nil
	}
	d.dirty = false
	if d.shot == nil || d.shot.Bounds() != d.img.Bounds() {
		d.shot = image.NewRGBA(d.img.Bounds())
	}
	copy(d.shot.Pix, d.img.Pix)
	shot := d.shot
	d.mu.Unlock()
	var b bytes.Buffer
	if jpeg.Encode(&b, shot, &jpeg.Options{Quality: pictureQuality}) != nil {
		return nil
	}
	return b.Bytes()
}

// ---- what is done on the desktop ----

// Pointer is the desktop's pointer and keyboard. Positions are fractions of
// the picture, as they are on a computer's own screen.
func (s *rdpSession) Pointer() input.Injector {
	return input.Pointer{Move: s.move, Press: s.press, Scroll: s.client.MouseWheel, Type: s.typeText,
		Known: func(part string) bool { _, ok := RDPKey(part); return ok }, Key: s.key}
}

func (s *rdpSession) move(fx, fy float64) {
	size := s.desk.Size()
	x, y := within01(fx, size.X), within01(fy, size.Y)
	s.mu.Lock()
	s.x, s.y = x, y
	s.mu.Unlock()
	s.client.MouseMove(x, y)
}

func within01(f float64, n int) int {
	return max(0, min(n-1, int(f*float64(n))))
}

// rdpButtons is each button as the client numbers it.
var rdpButtons = map[string]int{"left": 0, "middle": 1, "right": 2}

func (s *rdpSession) press(button string, down bool) {
	b, ok := rdpButtons[button]
	if !ok {
		return
	}
	s.mu.Lock()
	x, y := s.x, s.y
	s.mu.Unlock()
	if down {
		s.client.MouseDown(b, x, y)
	} else {
		s.client.MouseUp(b, x, y)
	}
}

// key is one key down or up. A character that needs Shift on a US keyboard
// holds it around its own key.
func (s *rdpSession) key(part string, down bool) {
	k, ok := RDPKey(part)
	if !ok {
		return
	}
	if down {
		if k.Shift {
			s.client.KeyDown(scanShift)
		}
		s.client.KeyDown(k.Code)
		return
	}
	s.client.KeyUp(k.Code)
	if k.Shift {
		s.client.KeyUp(scanShift)
	}
}

// typeText types each character a US keyboard has; the client sends scancodes
// only, so any other is left out.
func (s *rdpSession) typeText(text string) {
	for _, r := range text {
		part := string(r)
		switch r {
		case '\n', '\r':
			part = "enter"
		case '\t':
			part = "tab"
		case ' ':
			part = "space"
		}
		s.key(part, true)
		s.key(part, false)
	}
}

// Selected is the last text the host put on its clipboard.
func (s *rdpSession) Selected() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.copied, nil
}

// Paste is text pasted onto the desktop, typed where the keyboard is.
func (s *rdpSession) Paste(text string) { s.typeText(text) }

// ScanKey is a key as RDP sends it: its set-1 scancode, 0xE0 in the high byte
// for an extended key, and whether Shift is held for it.
type ScanKey struct {
	Code  int
	Shift bool
}

const scanShift = 0x2A

var rdpKeys = map[string]int{
	"escape": 0x01, "esc": 0x01, "backspace": 0x0E, "tab": 0x0F, "enter": 0x1C, "return": 0x1C,
	"ctrl": 0x1D, "control": 0x1D, "shift": scanShift, "alt": 0x38, "space": 0x39, "capslock": 0x3A,
	"numlock": 0x45, "scrolllock": 0x46,
	"insert": 0xE052, "delete": 0xE053, "del": 0xE053, "home": 0xE047, "end": 0xE04F,
	"pageup": 0xE049, "pagedown": 0xE051,
	"up": 0xE048, "down": 0xE050, "left": 0xE04B, "right": 0xE04D,
	"win": 0xE05B, "meta": 0xE05B, "cmd": 0xE05B, "super": 0xE05B,
	"menu": 0xE05D, "printscreen": 0xE037,
}

// usKeys is each character on a US keyboard: its key unshifted, then shifted.
var usKeys = map[rune]ScanKey{}

func init() {
	rows := []struct {
		first          int
		plain, shifted string
	}{
		{0x02, "1234567890-=", "!@#$%^&*()_+"},
		{0x10, "qwertyuiop[]", "QWERTYUIOP{}"},
		{0x1E, "asdfghjkl;'`", `ASDFGHJKL:"~`},
		{0x2B, `\zxcvbnm,./`, "|ZXCVBNM<>?"},
	}
	for _, row := range rows {
		shifted := []rune(row.shifted)
		for i, r := range []rune(row.plain) {
			usKeys[r] = ScanKey{Code: row.first + i}
			usKeys[shifted[i]] = ScanKey{Code: row.first + i, Shift: true}
		}
	}
}

// RDPKey is the key for a part of a key's name as a Device is sent it:
// "enter", "ctrl", "f5", "a", "+".
func RDPKey(part string) (ScanKey, bool) {
	if c, ok := rdpKeys[part]; ok {
		return ScanKey{Code: c}, true
	}
	if n, err := strconv.Atoi(strings.TrimPrefix(part, "f")); err == nil && strings.HasPrefix(part, "f") && n >= 1 && n <= 24 {
		switch {
		case n <= 10:
			return ScanKey{Code: 0x3A + n}, true
		case n <= 12:
			return ScanKey{Code: 0x57 + n - 11}, true
		case n <= 23:
			return ScanKey{Code: 0x64 + n - 13}, true
		}
		return ScanKey{Code: 0x76}, true
	}
	if r := []rune(part); len(r) == 1 {
		k, ok := usKeys[r[0]]
		return k, ok
	}
	return ScanKey{}, false
}

// clampPixels is n, or fallback for a size no desktop has.
func clampPixels(n, fallback int) int {
	if n < 200 || n > 4000 {
		return fallback
	}
	return n
}
