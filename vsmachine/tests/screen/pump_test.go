package screen_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/direct"
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/draw"
	"image/jpeg"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
)

// busyScreen is a desktop 512 by 256, eight tiles by four, that changes on
// every grab until it is held still: two tiles take a new colour each time,
// and every ninth time more than half of them do, so the capture gives out a
// whole picture. Each tile is one colour, so its JPEG comes back all but
// exactly.
type busyScreen struct {
	pixels []byte
	n      int
	still  atomic.Bool
}

const busyW, busyH = 512, 256

func newBusyScreen() *busyScreen { return &busyScreen{pixels: make([]byte, busyW*busyH*4)} }

func (b *busyScreen) Origin() (int, int, int, int) { return 0, 0, busyW, busyH }

func (b *busyScreen) Release() {}

func (b *busyScreen) Grab() ([]byte, error) {
	if !b.still.Load() {
		b.n++
		count := 2
		if b.n%9 == 0 {
			count = 24
		}
		for i := range count {
			tile := (b.n*7 + i*5) % 32
			x0, y0 := tile%8*screen.TileSide, tile/8*screen.TileSide
			colour := []byte{byte(b.n*31 + i*71), byte(b.n*97 + i*29), byte(b.n*53 + i*17), 0xff}
			for y := y0; y < y0+screen.TileSide; y++ {
				for x := x0; x < x0+screen.TileSide; x++ {
					copy(b.pixels[(y*busyW+x)*4:], colour)
				}
			}
		}
	}
	return slices.Clone(b.pixels), nil
}

// busyCapture is the shared capturer over a busyScreen. Opened again, it takes
// the picture afresh, as the real one does.
type busyCapture struct {
	*screen.ScreenCapturer
	screen *busyScreen
}

func newBusyCapture(busy *busyScreen) busyCapture {
	c := busyCapture{&screen.ScreenCapturer{Quality: 90}, busy}
	c.Mount(busy)
	return c
}

func (c busyCapture) Open(quality int) (int, int, error) {
	c.Quality = quality
	c.Mount(c.screen)
	return busyW, busyH, nil
}

// drawPicture draws one picture the way the page does: a whole JPEG replaces
// the canvas, and a picture of tiles draws each where it goes. It reads the
// tiles itself rather than through readTiles, as the page does.
func drawPicture(canvas *image.RGBA, picture []byte) (*image.RGBA, error) {
	if !bytes.HasPrefix(picture, []byte(screen.TilesMagic)) {
		img, err := jpeg.Decode(bytes.NewReader(picture))
		if err != nil {
			return canvas, err
		}
		canvas = image.NewRGBA(img.Bounds())
		draw.Draw(canvas, canvas.Bounds(), img, img.Bounds().Min, draw.Src)
		return canvas, nil
	}
	be := binary.BigEndian
	w, h, count := int(be.Uint16(picture[4:])), int(be.Uint16(picture[6:])), int(be.Uint16(picture[8:]))
	if canvas == nil || canvas.Bounds() != image.Rect(0, 0, w, h) {
		canvas = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	for at := 10; count > 0; count-- {
		x, y, n := int(be.Uint16(picture[at:])), int(be.Uint16(picture[at+2:])), int(be.Uint32(picture[at+8:]))
		tile, err := jpeg.Decode(bytes.NewReader(picture[at+12 : at+12+n]))
		if err != nil {
			return canvas, err
		}
		draw.Draw(canvas, tile.Bounds().Add(image.Pt(x, y)), tile, tile.Bounds().Min, draw.Src)
		at += 12 + n
	}
	return canvas, nil
}

// unlike is how far a drawn canvas is from the capture's current image: the
// most any colour of any pixel is off by, JPEG's loss included.
func unlike(t *testing.T, drawn, now *image.RGBA) int {
	t.Helper()
	if drawn == nil || drawn.Bounds() != now.Bounds() {
		t.Fatalf("drawn %v, the screen %v", drawn, now.Bounds())
	}
	most := 0
	for i := range now.Pix {
		most = max(most, int(drawn.Pix[i])-int(now.Pix[i]), int(now.Pix[i])-int(drawn.Pix[i]))
	}
	return most
}

// jpegSlack is how far a one-colour tile may come back from its JPEG.
const jpegSlack = 12

// tick is one turn of the pump, by hand: one grab, marked for every viewer,
// and a picture to each that asked.
func tick(t *testing.T, capture screen.Capturer, watchers ...*testClient) {
	t.Helper()
	changed, whole, err := capture.Next()
	if err != nil {
		t.Fatal(err)
	}
	views := make([]*screen.Viewer, len(watchers))
	for i, c := range watchers {
		views[i] = c.view
	}
	screen.Mark(views, changed, whole)
	screen.SendPictures(capture, views)
}

// testClient is a viewer's channel with nothing behind it but its lanes.
type testClient struct {
	wire.Client
	id    string
	view  *screen.Viewer
	allow *lanes.Allowance
	lanes *lanes.Lanes
}

func newTestClient(id string, allow *lanes.Allowance) *testClient {
	c := &testClient{id: id, allow: allow}
	c.view = screen.NewViewer(c)
	c.view.Watching = true
	return c
}

func (c *testClient) ID() string { return c.id }

func (c *testClient) Who() string { return c.id }

func (c *testClient) Say(method string, params any) { c.lanes.SayNow(method, params) }

func (c *testClient) SayNow(method string, params any) { c.lanes.SayNow(method, params) }

func (c *testClient) TrySend(frame []byte) bool { return c.lanes.TrySend(frame) }

func (c *testClient) Safely(work func()) { work() }

// pictureChannel is a viewer's channel whose pictures arrive on the channel it
// answers, in order.
func pictureChannel(id string) (*testClient, chan []byte) {
	pictures := make(chan []byte, 1000)
	allow := lanes.NewAllowance()
	c := newTestClient(id, allow)
	c.lanes = lanes.NewLanes(nil, func(plain []byte, _ bool) error {
		if len(plain) > 0 && plain[0] == wire.FramePicture {
			pictures <- plain[1:]
		}
		return nil
	}, func() *direct.Direct { return nil }, allow)
	return c, pictures
}

func next(t *testing.T, pictures chan []byte) []byte {
	t.Helper()
	select {
	case picture := <-pictures:
		return picture
	case <-time.After(2 * time.Second):
		t.Fatal("no picture")
		return nil
	}
}

func whole(picture []byte) bool { return !bytes.HasPrefix(picture, []byte(screen.TilesMagic)) }

// A viewer that asks for nothing while the screen changes is sent, once it
// asks, one picture of the screen as it is now: drawn over what it had, it is
// the screen, whether what changed meanwhile went as tiles or as a whole
// picture.
func TestPictureAfterSkippedGrabsIsNow(t *testing.T) {
	capture := newBusyCapture(newBusyScreen())
	c, pictures := pictureChannel("c")
	defer c.lanes.Close()
	c.view.Asks = 1
	c.view.MarkEverything()
	tick(t, capture, c)
	canvas, err := drawPicture(nil, next(t, pictures))
	if err != nil {
		t.Fatal(err)
	}
	// Three grabs of two tiles each, then twenty with two of more than half
	// the tiles among them.
	for _, skipped := range []int{3, 20} {
		for range skipped {
			tick(t, capture, c)
		}
		select {
		case <-pictures:
			t.Fatal("a picture went with nothing asked for")
		case <-time.After(50 * time.Millisecond):
		}
		c.view.Ask(1)
		tick(t, capture, c)
		picture := next(t, pictures)
		if skipped == 3 && whole(picture) {
			t.Errorf("after %d grabs: a whole picture for six tiles", skipped)
		}
		if skipped == 20 && !whole(picture) {
			t.Errorf("after %d grabs: tiles for more than half the screen", skipped)
		}
		if canvas, err = drawPicture(canvas, picture); err != nil {
			t.Fatal(err)
		}
		if off := unlike(t, canvas, capture.Img); off > jpegSlack {
			t.Errorf("after %d grabs: drawn %d off the screen", skipped, off)
		}
	}
}

// However long a viewer goes without asking, what is marked for it is at most
// every tile of the one screen, and goes as one picture no larger than the
// whole screen.
func TestMarksNeverPastOneScreen(t *testing.T) {
	capture := newBusyCapture(newBusyScreen())
	c, pictures := pictureChannel("c")
	defer c.lanes.Close()
	tick(t, capture, c)
	c.view.Marks = screen.Marks{}
	for range 200 {
		tick(t, capture, c)
		if n := len(c.view.Marks.Tiles); n > len(capture.Tiles) {
			t.Fatalf("%d tiles marked on a screen of %d", n, len(capture.Tiles))
		}
	}
	c.view.Asks = 1
	tick(t, capture, c)
	picture := next(t, pictures)
	full, err := screen.EncodeFull(capture.Img, capture.Quality)
	if err != nil {
		t.Fatal(err)
	}
	if !whole(picture) || len(picture) > len(full) {
		t.Fatalf("a picture of %d bytes, whole %v, for a screen of %d", len(picture), whole(picture), len(full))
	}
}

// screen.full after many small changes, with no ask open, is one picture of
// the whole screen, which drawn on nothing is the screen as it is now.
func TestScreenFullIsTheWholeScreen(t *testing.T) {
	capture := newBusyCapture(newBusyScreen())
	c, pictures := pictureChannel("c")
	defer c.lanes.Close()
	c.view.Asks = screen.MaxAsks
	tick(t, capture, c)
	last := next(t, pictures)
	for range 15 {
		tick(t, capture, c)
		last = next(t, pictures)
	}
	if whole(last) {
		t.Fatal("the last change was not a picture of tiles")
	}
	c.view.Asks = 0
	c.view.Full()
	tick(t, capture, c)
	picture := next(t, pictures)
	if !whole(picture) {
		t.Fatal("screen.full answered with tiles")
	}
	canvas, err := drawPicture(nil, picture)
	if err != nil {
		t.Fatal(err)
	}
	if off := unlike(t, canvas, capture.Img); off > jpegSlack {
		t.Errorf("drawn alone, %d off the screen", off)
	}
}

// testViewer is a page on a channel of its own: it draws every picture it is
// sent, one at a time, taking take over each, and asks for one more once it
// has, which reaches the Device lag later.
type testViewer struct {
	c      *testClient
	mu     sync.Mutex
	canvas *image.RGBA
	got    int
	err    error
	// Whether a picture is answered with an ask: not between a pause and the
	// screen starting again, as the page does.
	answering atomic.Bool
}

func newTestViewer(id string, take, lag time.Duration) *testViewer {
	v := &testViewer{}
	v.answering.Store(true)
	var pictures chan []byte
	v.c, pictures = pictureChannel(id)
	go func() {
		for picture := range pictures {
			v.mu.Lock()
			v.got++
			v.mu.Unlock()
			answer := v.answering.Load()
			time.Sleep(take)
			v.mu.Lock()
			canvas, err := drawPicture(v.canvas, picture)
			v.canvas = canvas
			if v.err == nil {
				v.err = err
			}
			v.mu.Unlock()
			if answer {
				time.AfterFunc(lag, func() { v.c.view.Ask(1) })
			}
		}
	}()
	return v
}

func (v *testViewer) pictures() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.got
}

// ahead is the page's asks ahead for a round trip at 20 a second.
func ahead(trip time.Duration) int {
	return min(30, max(2, int(math.Ceil(trip.Seconds()*20))+1))
}

// Each viewer is sent pictures at its own pace. One that draws at once keeps
// the capture's 20 a second beside one that takes 150 ms over each, and one
// whose asks take 0.6 s to arrive, asking ahead for that round trip, gets the
// full 20 too: nothing but its asks holds it back. Once the screen holds
// still, each has drawn the screen as it is.
func TestEachViewerAtItsOwnPace(t *testing.T) {
	if raced {
		t.Skip("counts pictures a second, which the race detector slows")
	}
	busy := newBusyScreen()
	capture := newBusyCapture(busy)
	quick := newTestViewer("quick", 0, 0)
	far := newTestViewer("far", 0, 600*time.Millisecond)
	slow := newTestViewer("slow", 150*time.Millisecond, 0)
	viewers := []*testViewer{quick, far, slow}
	s := &screen.Screens{Capturer: capture, Fps: 20, Quality: 90, Watchers: map[string]*screen.Viewer{}}
	for _, v := range viewers {
		v.c.view.Asks = ahead(0)
		v.c.view.MarkEverything()
		s.Watchers[v.c.id] = v.c.view
	}
	far.c.view.Asks = ahead(600 * time.Millisecond)
	ctx, stop := context.WithCancel(context.Background())
	pumped := make(chan struct{})
	go func() {
		s.Pump(ctx)
		close(pumped)
	}()

	time.Sleep(3 * time.Second)
	fast, distant, slowly := quick.pictures(), far.pictures(), slow.pictures()
	t.Logf("in 3s: quick %d pictures, far %d, slow %d", fast, distant, slowly)
	// At 20 a second, up to 60. Held to the slow one's 150 ms a picture, the
	// quick one would have had 20 or so; the far one, held to its round trip
	// with two asks, 10 or so.
	if fast < 45 || distant < 45 || slowly*3 > fast*2 {
		t.Errorf("in 3s the quick viewer had %d pictures, the far one %d, the slow one %d", fast, distant, slowly)
	}

	busy.still.Store(true)
	time.Sleep(time.Second)
	stop()
	<-pumped
	for _, v := range viewers {
		v.mu.Lock()
		if v.err != nil {
			t.Errorf("%s: %v", v.c.id, v.err)
		}
		if off := unlike(t, v.canvas, capture.Img); off > jpegSlack {
			t.Errorf("%s: drawn %d off the screen as it is", v.c.id, off)
		}
		v.mu.Unlock()
	}
}

// A viewer that stops reading is skipped, and keeps its asks for when it has
// room again: the screen goes on to everybody else at its pace.
func TestStalledViewerHoldsUpNobody(t *testing.T) {
	capture := newBusyCapture(newBusyScreen())
	quick := newTestViewer("quick", 0, 0)
	defer quick.c.lanes.Close()
	// A channel whose path never takes another frame, its allowance full.
	stuck := make(chan struct{})
	defer close(stuck)
	stalled := newTestClient("stalled", lanes.NewAllowance())
	stalled.lanes = lanes.NewLanes(nil, func([]byte, bool) error { <-stuck; return nil },
		func() *direct.Direct { return nil }, stalled.allow)
	defer stalled.lanes.Close()
	stalled.allow.ForceOut(lanes.AllowanceBytes)

	s := &screen.Screens{Capturer: capture, Fps: 20, Quality: 60, Watchers: map[string]*screen.Viewer{}}
	for _, c := range []*testClient{quick.c, stalled} {
		c.view.Asks = screen.MaxAsks
		c.view.MarkEverything()
		s.Watchers[c.id] = c.view
	}
	ctx, stop := context.WithCancel(context.Background())
	pumped := make(chan struct{})
	go func() {
		s.Pump(ctx)
		close(pumped)
	}()
	time.Sleep(1500 * time.Millisecond)
	stop()
	select {
	case <-pumped:
	case <-time.After(2 * time.Second):
		t.Fatal("the pump is waiting on the stalled viewer")
	}
	if n := quick.pictures(); n < 20 {
		t.Errorf("in 1.5s the viewer beside a stalled one had %d pictures", n)
	}
	stalled.view.Mu.Lock()
	asks, marked := stalled.view.Asks, !stalled.view.Marks.Empty()
	stalled.view.Mu.Unlock()
	if asks != screen.MaxAsks || !marked {
		t.Errorf("the stalled viewer was left %d asks and marks %v", asks, marked)
	}
}

// Pause with pictures never answered, and Play: the pause forgets the viewer's
// asks and marks, Play starts it again as the page does, and the pictures
// come at the rate they came before.
func TestPausePlayBackToRate(t *testing.T) {
	if raced {
		t.Skip("counts pictures a second, which the race detector slows")
	}
	s := screen.NewScreens(role.Role{Kind: role.Session}, desktop.New(role.Role{Kind: role.Session}, nil))
	s.Capturer = newBusyCapture(newBusyScreen())
	// Another viewer, asking for nothing, keeps the capture open across the
	// pause.
	other, _ := pictureChannel("other")
	defer other.lanes.Close()
	other.view.Watching = false
	if err := s.Watch(other.view, 90, 20, func(int, int, bool) {}); err != nil {
		t.Fatal(err)
	}
	defer s.End(other.view, nil, false)
	v := newTestViewer("c", 0, 0)
	v.c.view.Watching = false
	play := func() int {
		if err := s.Watch(v.c.view, 90, 20, func(int, int, bool) {}); err != nil {
			t.Fatal(err)
		}
		v.answering.Store(true)
		v.c.view.Ask(1)
		was := v.pictures()
		time.Sleep(1500 * time.Millisecond)
		return v.pictures() - was
	}
	before := play()
	v.answering.Store(false)
	time.Sleep(300 * time.Millisecond)
	s.End(v.c.view, nil, false)
	v.c.view.Mu.Lock()
	if v.c.view.Asks != 0 || !v.c.view.Marks.Empty() {
		t.Errorf("paused with %d asked for and marks %v", v.c.view.Asks, v.c.view.Marks)
	}
	v.c.view.Mu.Unlock()
	after := play()
	t.Logf("in 1.5s: %d pictures before the pause, %d after Play", before, after)
	if before < 20 || after*10 < before*8 {
		t.Errorf("in 1.5s, %d pictures before the pause and %d after Play", before, after)
	}
	s.End(v.c.view, nil, false)
}

// An agent's one picture comes the same way: on the capture as a viewer with
// everything marked and one picture asked for, it is the whole screen.
func TestAgentPictureIsWhole(t *testing.T) {
	capture := newBusyCapture(newBusyScreen())
	s := screen.NewScreens(role.Role{Kind: role.Session}, desktop.New(role.Role{Kind: role.Session}, nil))
	s.Capturer = capture
	// Somewhere to say things: on a computer at its sign-in screen the grab
	// says the secure desktop is up.
	c, _ := pictureChannel("agent")
	defer c.lanes.Close()
	c.view.Watching = false
	picture := make(chan []byte, 1)
	c.view.SendTo(picture)
	if err := s.Watch(c.view, 60, 1, func(int, int, bool) {}); err != nil {
		t.Fatal(err)
	}
	defer s.End(c.view, nil, false)
	canvas, err := drawPicture(nil, next(t, picture))
	if err != nil {
		t.Fatal(err)
	}
	if off := unlike(t, canvas, capture.Img); off > jpegSlack {
		t.Errorf("the agent's picture is %d off the screen", off)
	}
}
