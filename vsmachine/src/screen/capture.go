package screen

import (
	"bytes"
	"image"
	"slices"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// grabber is where raw desktop pixels come from.
type grabber interface {
	Origin() (x, y, w, h int)
	Grab() ([]byte, error)
	Release()
}

// ScreenCapturer turns a grabber into pictures at the screen's own size: the
// picture is kept between grabs, only the tiles that moved are redrawn, and
// nothing is encoded until a picture is asked for.
type ScreenCapturer struct {
	source  grabber
	w, h    int
	Img     *image.RGBA
	Tiles   []image.Rectangle
	changed []int
	held    []byte
	Quality int
	// whole is that the next Next answers every tile: the picture was taken
	// afresh, perhaps at another size.
	whole bool
	// role is what this process is: the computer's service grabs the seat from
	// outside it.
	role role.Role
	// failing is when grabs began to fail, and retry when the next is tried
	// after wait: a source that will not come back is tried less and less
	// often, and given up on after GrabGiveUp.
	failing, retry time.Time
	wait           time.Duration
}

// GrabGiveUp is how long the screen may go without a grab before the capture
// fails and its viewers are told. A sign-out's gap is seconds.
const GrabGiveUp = 30 * time.Second

// NewLocalCapturer is this process's own capture of the screen: its session's,
// or, for the computer's service on Linux, the seat's over X.
func NewLocalCapturer(r role.Role) (Capturer, error) { return &ScreenCapturer{role: r}, nil }

// Mount takes a grabber and its size. held is cleared so the next grab primes
// a fresh picture; until then the last one stands.
func (c *ScreenCapturer) Mount(source grabber) {
	c.source = source
	_, _, c.w, c.h = source.Origin()
	c.held = nil
}

// prime takes a grab as the one the next is compared against, and draws the
// whole picture and its grid from it.
func (c *ScreenCapturer) prime(pixels []byte) {
	c.held = slices.Clone(pixels)
	c.Img = image.NewRGBA(image.Rect(0, 0, c.w, c.h))
	c.Tiles = grid(c.w, c.h)
	for _, t := range c.Tiles {
		c.draw(pixels, t)
	}
	c.whole = true
}

// draw copies one tile of a grab into the picture. A grab is BGRA, top-down,
// four bytes a pixel to a row with nothing after it.
func (c *ScreenCapturer) draw(pixels []byte, t image.Rectangle) {
	for y := t.Min.Y; y < t.Max.Y; y++ {
		from, to := (y*c.w+t.Min.X)*4, c.Img.PixOffset(t.Min.X, y)
		for x := t.Min.X; x < t.Max.X; x, from, to = x+1, from+4, to+4 {
			c.Img.Pix[to], c.Img.Pix[to+1], c.Img.Pix[to+2], c.Img.Pix[to+3] = pixels[from+2], pixels[from+1], pixels[from], 0xff
		}
	}
}

func (c *ScreenCapturer) Open(quality int) (int, int, error) {
	c.Quality = quality
	keepDisplayAwake(c.role)
	wakeDisplay(c.role)
	// Opened again, for a second viewer: the grabber it replaces is let go
	// first, or it stays held for as long as the Device runs.
	if c.source != nil {
		c.source.Release()
		c.source = nil
	}
	source, err := OpenSource(c.role)
	if err != nil {
		return 0, 0, err
	}
	c.Mount(source)
	pixels, err := source.Grab()
	if err != nil {
		return 0, 0, err
	}
	c.prime(pixels)
	if uniform(pixels) {
		// Fully primed, so the channel still streams; the sentinel tells the caller
		// nobody is drawing this desktop.
		return c.w, c.h, bridge.ErrNotDrawn
	}
	return c.w, c.h, nil
}

// rebuild replaces a grabber the desktop was taken from, DXGI first, GDI if
// DXGI now refuses, without failing the channel.
func (c *ScreenCapturer) rebuild() error {
	if c.source != nil {
		c.source.Release()
		c.source = nil
	}
	source, err := OpenSource(c.role)
	if err != nil {
		return err
	}
	c.Mount(source)
	return nil
}

// Next grabs once and answers the tiles that changed since the grab before,
// by number; whole is every tile, after the picture was taken afresh.
//
// A source going away is not a fault: signing out drops the desktop's X server,
// and the seat is on the greeter for the moment before the next one is up. The
// computer's Device reopens across that gap rather than failing, so a viewer
// keeps the session and watches the login screen appear instead of having to
// reconnect. A reopen that cannot find a screen yet is nothing changed, and
// tried again later, until GrabGiveUp.
func (c *ScreenCapturer) Next() ([]int, bool, error) {
	if c.source == nil {
		if time.Now().Before(c.retry) {
			return nil, false, nil
		}
		if err := c.rebuild(); err != nil {
			return c.failed(err)
		}
	}
	pixels, err := c.source.Grab()
	if err != nil {
		// A lost or dead source is dropped and opened again, not surfaced: the
		// same read error that a sign-out throws would otherwise close every
		// channel watching this screen.
		c.source.Release()
		c.source = nil
		return c.failed(err)
	}
	c.failing, c.wait = time.Time{}, 0
	if c.held == nil {
		c.prime(pixels)
	}
	changed := c.redraw(pixels)
	if c.whole {
		c.whole = false
		return nil, true, nil
	}
	return changed, false, nil
}

// failed is a grab that did not happen: nothing changed, the next tried after
// a wait twice the last, up to two seconds, and the capture failed once grabs
// have failed for GrabGiveUp.
func (c *ScreenCapturer) failed(err error) ([]int, bool, error) {
	now := time.Now()
	if c.failing.IsZero() {
		c.failing = now
	}
	if now.Sub(c.failing) >= GrabGiveUp {
		c.failing, c.wait = time.Time{}, 0
		return nil, false, wire.Failed("screen_failed", "Screen capture", err.Error())
	}
	c.wait = min(max(2*c.wait, 100*time.Millisecond), 2*time.Second)
	c.retry = now.Add(c.wait)
	return nil, false, nil
}

// Picture is these tiles of the newest grab, or the whole of it, encoded: one
// JPEG when it is whole or more than half the tiles, a picture of tiles when
// it is fewer.
func (c *ScreenCapturer) Picture(tiles []int, whole bool) ([]byte, error) {
	if whole || len(tiles)*2 > len(c.Tiles) {
		return EncodeFull(c.Img, c.Quality)
	}
	rects := make([]image.Rectangle, 0, len(tiles))
	for _, t := range tiles {
		if t >= 0 && t < len(c.Tiles) {
			rects = append(rects, c.Tiles[t])
		}
	}
	return encodeTiles(c.Img, rects, c.Quality)
}

func (c *ScreenCapturer) Close() {
	releaseDisplay(c.role)
	if c.source != nil {
		c.source.Release()
		c.source = nil
	}
}

// redraw compares each tile against the grab before it, which stands in for
// the rectangles Desktop Duplication names, and answers those that changed.
func (c *ScreenCapturer) redraw(pixels []byte) []int {
	stride := c.w * 4
	changed := c.changed[:0]
	for i, t := range c.Tiles {
		same := true
		for y := t.Min.Y; y < t.Max.Y && same; y++ {
			lo, hi := y*stride+t.Min.X*4, y*stride+t.Max.X*4
			same = bytes.Equal(pixels[lo:hi], c.held[lo:hi])
		}
		if same {
			continue
		}
		for y := t.Min.Y; y < t.Max.Y; y++ {
			lo, hi := y*stride+t.Min.X*4, y*stride+t.Max.X*4
			copy(c.held[lo:hi], pixels[lo:hi])
		}
		c.draw(pixels, t)
		changed = append(changed, i)
	}
	c.changed = changed
	return changed
}

func uniform(pixels []byte) bool {
	for i := 4; i+4 <= len(pixels); i += 4 {
		if !bytes.Equal(pixels[i:i+4], pixels[:4]) {
			return false
		}
	}
	return true
}
