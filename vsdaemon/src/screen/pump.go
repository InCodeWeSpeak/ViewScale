package screen

import (
	"context"
	"errors"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/audit"
)

// Capturer is the platform's screen. Next grabs it once and answers the tiles
// that changed since the grab before, by number, or that every tile did;
// Picture encodes tiles of the newest grab, or the whole of it.
type Capturer interface {
	Open(quality int) (width, height int, err error)
	Next() (changed []int, whole bool, err error)
	Picture(tiles []int, whole bool) ([]byte, error)
	Close()
}

// ---- one capture, any number of viewers ---- A capturer answers with what
// changed since its last grab, so the one capture marks it for every viewer,
// each sent it at its own pace: two viewers taking turns at one capturer would
// get half a picture each.
type Screens struct {
	mu           sync.Mutex
	Capturer     Capturer
	Watchers     map[string]*Viewer
	stop         context.CancelFunc
	Quality, Fps int
	// secure is a UAC prompt or the lock screen in front of a capture that
	// cannot see it, said to everybody watching as it changes.
	secure bool
	// desktop is where the screen is reached.
	desktop Desktop
}

// Desktop is the session being drawn, as the screen reaches it.
type Desktop interface {
	Capturer() (Capturer, error)
	// Screens is what is attached to it.
	Screens() []wire.ScreenInfo
	// Secure is a UAC prompt or the lock screen in front of a capture that
	// cannot see it.
	Secure() bool
}

func NewScreens(desktop Desktop) *Screens {
	return &Screens{Watchers: map[string]*Viewer{}, desktop: desktop}
}

// Viewer is one channel on the capture.
type Viewer struct {
	client wire.Client

	Mu sync.Mutex
	// Whether it is watching now.
	Watching bool
	// Where pictures go instead of down the channel, while an agent waits for
	// one.
	picture chan []byte
	// How many pictures the viewer has asked for and not been sent, and what
	// has changed on the screen since the last one it was sent. A picture goes
	// only while both are something, so none waits for it but the newest.
	Asks  int
	Marks Marks
}

func NewViewer(client wire.Client) *Viewer { return &Viewer{client: client} }

// On is whether this channel is watching now.
func (v *Viewer) On() bool {
	v.Mu.Lock()
	defer v.Mu.Unlock()
	return v.Watching
}

// Ask is more pictures asked for.
func (v *Viewer) Ask(n int) {
	v.Mu.Lock()
	defer v.Mu.Unlock()
	v.Asks = min(v.Asks+max(n, 0), MaxAsks)
}

// Full is the whole screen asked for: the next picture is all of it, and goes
// even with no ask open.
func (v *Viewer) Full() {
	v.Mu.Lock()
	defer v.Mu.Unlock()
	if v.Watching {
		v.MarkEverything()
		v.Asks = max(v.Asks, 1)
	}
}

// SendTo has pictures go here instead of down the channel; nil puts them back.
func (v *Viewer) SendTo(picture chan []byte) {
	v.Mu.Lock()
	defer v.Mu.Unlock()
	v.picture = picture
}

// Watch adds a viewer, opening the capture if this is the first one. started is
// called once the viewer is on the capture and before any frame can reach it,
// so what it says arrives ahead of the first picture.
func (s *Screens) Watch(v *Viewer, quality, fps int, started func(width, height int, drawn bool)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Capturer == nil {
		capturer, err := newScreenCapture(s.desktop)
		if err != nil {
			return err
		}
		s.Capturer = capturer
		s.Quality, s.Fps = quality, fps
	} else {
		// The most a viewer asks for is what everybody gets: nobody's picture is made
		// worse by somebody else joining.
		s.Quality = max(s.Quality, quality)
		s.Fps = max(s.Fps, fps)
	}
	width, height, err := s.Capturer.Open(s.Quality)
	if errors.Is(err, wire.ErrAccessLost) && len(s.Watchers) > 0 {
		// The capture closed under viewers that have not asked for a picture
		// since, so the pump never found out. They are told, as the pump
		// would tell them, and this viewer gets a capture of its own.
		s.closeUnder(err)
		capturer, made := newScreenCapture(s.desktop)
		if made != nil {
			return made
		}
		s.Capturer = capturer
		s.Quality, s.Fps = quality, fps
		width, height, err = s.Capturer.Open(s.Quality)
	}
	drawn := true
	if errors.Is(err, wire.ErrNotDrawn) {
		drawn, err = false, nil
	}
	if err != nil {
		if len(s.Watchers) == 0 {
			s.Capturer.Close()
			s.Capturer = nil
		}
		return err
	}
	s.Watchers[v.client.ID()] = v
	// A viewer starts with everything marked and one picture asked for, so the
	// first goes as soon as it can rather than a round trip after this.
	v.Mu.Lock()
	v.Asks = 1
	v.MarkEverything()
	v.Watching = true
	v.Mu.Unlock()
	// The pump takes its viewers under this lock, so nothing reaches this
	// viewer before this has been said, and nothing taken from an ask before it.
	// What started says goes at once, never waiting on the channel.
	started(width, height, drawn)
	if s.secure {
		v.client.SayNow("screen.secure", wire.ScreenSecureParams{Secure: true})
	}
	if s.stop == nil {
		ctx, stop := context.WithCancel(context.Background())
		s.stop = stop
		go s.Pump(ctx)
	}
	return nil
}

// closeUnder ends every viewer's watch on a capture that failed, and the
// capture with them; each is told why, and asks again. Called under s.mu.
func (s *Screens) closeUnder(why error) {
	for id, v := range s.Watchers {
		delete(s.Watchers, id)
		v.Mu.Lock()
		was := v.Watching
		v.Watching = false
		v.Asks, v.Marks = 0, Marks{}
		v.Mu.Unlock()
		if was {
			v.client.Safely(func() {
				v.client.SayNow("screen.stopped", wire.ScreenStoppedParams{Why: wire.WhyOf(why), Final: false})
			})
		}
	}
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
	s.Capturer.Close()
	s.Capturer = nil
}

// unwatch drops a viewer, and the capture with the last of them.
func (s *Screens) unwatch(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.Watchers, id)
	if len(s.Watchers) > 0 {
		return
	}
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
	if s.Capturer != nil {
		s.Capturer.Close()
		s.Capturer = nil
	}
	s.Quality, s.Fps = 0, 0
}

// End ends one client's view of the screen, telling it why when this end is
// the one stopping it. final is a stop the client should not answer by asking
// again: this Device switched the screen off.
func (s *Screens) End(v *Viewer, why error, final bool) {
	v.Mu.Lock()
	was := v.Watching
	v.Watching = false
	v.Asks, v.Marks = 0, Marks{}
	v.Mu.Unlock()
	if !was {
		return
	}
	s.unwatch(v.client.ID())
	if why != nil {
		v.client.SayNow("screen.stopped", wire.ScreenStoppedParams{Why: wire.WhyOf(why), Final: final})
	}
}

// Pump grabs the one capture at the highest rate a viewer asked for, marks what
// changed for every viewer, and sends a picture to each that has asked for one.
// A tick in which no viewer has asked grabs nothing: the next grab is compared
// against the last, so what changed meanwhile is marked then. It never waits
// on a viewer: one whose channel has no room is skipped for the tick. The lock
// is held only to read and write the capture's state, never across a grab or
// an encoding, so a viewer joining or leaving never waits behind one; the
// capture takes its calls one at a time itself.
func (s *Screens) Pump(ctx context.Context) {
	for ctx.Err() == nil {
		began := time.Now()
		s.mu.Lock()
		// Stopped while it waited for the lock: a pump started since is the
		// capture's now.
		if ctx.Err() != nil {
			s.mu.Unlock()
			return
		}
		capturer, interval, quality := s.Capturer, time.Second/time.Duration(max(1, s.Fps)), s.Quality
		watchers := slices.Collect(maps.Values(s.Watchers))
		s.mu.Unlock()
		var err error
		turned, secure := false, false
		if capturer == nil {
			err = wire.ErrAccessLost
		} else if asked(watchers) {
			var changed []int
			var whole bool
			changed, whole, err = capturer.Next()
			var fresh Capturer
			if errors.Is(err, ErrGrabStuck) {
				// A capture that stopped answering is dropped, not waited on, and a
				// fresh one takes its place; with none to be had, the capture has
				// failed. The stuck one closes once its grab comes back, if it ever
				// does, never alongside it.
				go capturer.Close()
				fresh = freshCapture(s.desktop, quality)
			}
			if fresh == nil {
				secure = s.desktop.Secure()
			}
			s.mu.Lock()
			if ctx.Err() != nil {
				// The last viewer left during the grab, and closed the capture.
				s.mu.Unlock()
				if fresh != nil {
					fresh.Close()
				}
				return
			}
			if errors.Is(err, ErrGrabStuck) {
				s.Capturer = fresh
			}
			if fresh == nil {
				turned, s.secure = secure != s.secure, secure
			}
			s.mu.Unlock()
			if fresh != nil {
				continue
			}
			if err == nil {
				Mark(watchers, changed, whole)
				SendPictures(capturer, watchers)
			}
		}
		if turned {
			for _, v := range watchers {
				v.client.Safely(func() { v.client.SayNow("screen.secure", wire.ScreenSecureParams{Secure: secure}) })
			}
		}
		if err != nil {
			// The capture failed under everybody watching it. Each is told, and
			// asks for the screen again; the rest of each channel carries on. The
			// last of them leaving stops this pump, and the next to ask starts
			// another.
			for _, v := range watchers {
				v.client.Safely(func() { s.End(v, err, false) })
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval - time.Since(began)):
		}
	}
}

// GrabLimit is the most one call into the capture may take, and twice it the
// most an open may, which grabs the whole screen besides. One that has not
// answered by then -- a helper, an X server or a compositor that stopped -- is
// left behind rather than waited on, so the screen lock is never held behind
// it.
const GrabLimit = 5 * time.Second

var ErrGrabStuck = wire.NoResponse("screen_not_answering", "Screen capture")

// ErrNoDesktop is what a computer with no desktop answers for its screen and
// its clipboard: there is no session for either to belong to.
var ErrNoDesktop = wire.FeatureUnavailable("no_desktop", "Screen", "no desktop session")

// ErrCaptureFault is a capture that panicked: the capture fails, and the
// Device goes on.
var ErrCaptureFault = wire.Failed("screen_failed", "Screen capture", "internal error")

// HeldCapture is a capture as the screen uses it. Its calls are taken one at
// a time, so a Close never runs alongside a Next that is still going, and each
// is given its limit: one past it is ErrGrabStuck and is left to finish on its
// own, and until it has, every call but Close is ErrGrabStuck at once.
type HeldCapture struct {
	Inner Capturer
	Limit time.Duration
	// Held across each call into inner.
	mu     sync.Mutex
	closed bool
	// A call that outran its limit and has not come back.
	stuck atomic.Bool
}

// newScreenCapture is the platform's capture, held.
func newScreenCapture(desktop Desktop) (Capturer, error) {
	inner, err := desktop.Capturer()
	if err != nil {
		return nil, err
	}
	return &HeldCapture{Inner: inner, Limit: GrabLimit}, nil
}

// call runs do on the capture, given limit. A panic in it is the capture
// failing, not the Device.
func (h *HeldCapture) call(limit time.Duration, do func() error) error {
	if h.stuck.Load() {
		return ErrGrabStuck
	}
	done := make(chan error, 1)
	go func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		defer func() {
			if r := recover(); r != nil {
				audit.System("Error: " + audit.OneLine(fmt.Sprint(r), 300) + ".")
				done <- ErrCaptureFault
			}
		}()
		if h.closed {
			done <- wire.ErrAccessLost
			return
		}
		done <- do()
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		h.stuck.Store(true)
		go func() {
			<-done
			h.stuck.Store(false)
		}()
		return ErrGrabStuck
	}
}

func (h *HeldCapture) Open(quality int) (width, height int, err error) {
	err = h.call(2*h.Limit, func() (err error) {
		width, height, err = h.Inner.Open(quality)
		return err
	})
	return width, height, err
}

func (h *HeldCapture) Next() (changed []int, whole bool, err error) {
	err = h.call(h.Limit, func() (err error) {
		changed, whole, err = h.Inner.Next()
		return err
	})
	return changed, whole, err
}

func (h *HeldCapture) Picture(tiles []int, whole bool) (picture []byte, err error) {
	err = h.call(h.Limit, func() (err error) {
		picture, err = h.Inner.Picture(tiles, whole)
		return err
	})
	return picture, err
}

// Close closes the capture once any call still going has come back. It waits
// for that up to the limit; past it, the close happens when the call does.
func (h *HeldCapture) Close() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.mu.Lock()
		defer h.mu.Unlock()
		defer func() {
			if r := recover(); r != nil {
				audit.System("Error: " + audit.OneLine(fmt.Sprint(r), 300) + ".")
			}
		}()
		if !h.closed {
			h.closed = true
			h.Inner.Close()
		}
	}()
	timer := time.NewTimer(h.Limit)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

// freshCapture makes and opens a capture in place of one that stopped
// answering; nil is none to be had.
func freshCapture(desktop Desktop, quality int) Capturer {
	capturer, err := newScreenCapture(desktop)
	if err != nil {
		return nil
	}
	if _, _, err = capturer.Open(quality); err != nil && !errors.Is(err, wire.ErrNotDrawn) {
		go capturer.Close()
		return nil
	}
	return capturer
}

// Marks is what has changed on the screen since a viewer was last sent a
// picture: every tile, or these tiles of the capture's grid by number. A tile
// that changes again is marked once, so it never holds more than one screen,
// and nothing that changed is lost while the viewer waits.
type Marks struct {
	all   bool
	Tiles map[int]bool
}

func (m *Marks) add(tiles []int) {
	if m.all {
		return
	}
	if m.Tiles == nil {
		m.Tiles = map[int]bool{}
	}
	for _, t := range tiles {
		m.Tiles[t] = true
	}
}

func (m Marks) Empty() bool { return !m.all && len(m.Tiles) == 0 }

// MarkEverything makes the next picture a viewer is sent the whole screen: a
// screen started or asked for whole, and a capture taken afresh, opened again
// or at a new size. Under v.mu.
func (v *Viewer) MarkEverything() { v.Marks = Marks{all: true} }

// The most pictures a viewer may have asked for and not been sent: the most
// the page asks for ahead.
const MaxAsks = 30

// asked is whether any viewer has a picture asked for.
func asked(watchers []*Viewer) bool {
	return slices.ContainsFunc(watchers, func(v *Viewer) bool {
		v.Mu.Lock()
		defer v.Mu.Unlock()
		return v.Watching && v.Asks > 0
	})
}

// Mark adds what one grab changed to every viewer's marks.
func Mark(watchers []*Viewer, changed []int, whole bool) {
	for _, v := range watchers {
		v.Mu.Lock()
		switch {
		case !v.Watching:
		case whole:
			v.MarkEverything()
		default:
			v.Marks.add(changed)
		}
		v.Mu.Unlock()
	}
}

// SendPictures is a picture to each viewer that has asked for one and has
// something marked: the marked tiles of the newest grab, encoded now, for one
// ask, and the marks cleared. Viewers marked alike share one encoding. A
// viewer whose channel has no room for it now keeps its ask and its marks for
// the next grab.
func SendPictures(capturer Capturer, watchers []*Viewer) {
	made := map[string][]byte{}
	for _, v := range watchers {
		v.client.Safely(func() { v.sendPicture(capturer, made) })
	}
}

// sendPicture is SendPictures for one viewer.
func (v *Viewer) sendPicture(capturer Capturer, made map[string][]byte) {
	v.Mu.Lock()
	if !v.Watching || v.Asks == 0 || v.Marks.Empty() {
		v.Mu.Unlock()
		return
	}
	m, picture := v.Marks, v.picture
	v.Asks--
	v.Marks = Marks{}
	v.Mu.Unlock()
	tiles := slices.Sorted(maps.Keys(m.Tiles))
	key := fmt.Sprint(m.all, tiles)
	frame, ok := made[key]
	if !ok {
		var err error
		if frame, err = capturer.Picture(tiles, m.all); err != nil {
			// Asked for again, whole, at the next grab.
			v.Mu.Lock()
			v.Asks++
			v.MarkEverything()
			v.Mu.Unlock()
			return
		}
		made[key] = frame
	}
	if picture != nil {
		select {
		case picture <- frame:
		default:
		}
		return
	}
	if !v.client.TrySend(wire.Framed(wire.FramePicture, frame)) {
		v.Mu.Lock()
		if v.Watching {
			v.Asks++
			if m.all {
				v.MarkEverything()
			} else {
				v.Marks.add(tiles)
			}
		}
		v.Mu.Unlock()
	}
}

// Pick changes what is being captured, empty for every screen, and answers the
// reason it did not.
func (s *Screens) Pick(chosen string) error {
	if chosen != "" {
		known := false
		for _, m := range s.desktop.Screens() {
			known = known || m.ID == chosen
		}
		if !known {
			return wire.NotFound("no_such_screen", "Screen")
		}
	}
	ChooseScreen(chosen)
	s.restart()
	// Everybody watching, not only whoever asked: the picture just changed shape
	// under all of them.
	for _, v := range s.viewers() {
		v.client.SayNow("screens.list", wire.ChannelScreensParams{Screens: s.desktop.Screens(), Chosen: ChosenScreen()})
	}
	return nil
}

// viewers is every viewer of the one capture.
func (s *Screens) viewers() []*Viewer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Collect(maps.Values(s.Watchers))
}

// restart opens the grab again so the next frame is the new screen, whole.
func (s *Screens) restart() {
	s.mu.Lock()
	if s.Capturer == nil {
		s.mu.Unlock()
		return
	}
	s.Capturer.Close()
	capturer, err := newScreenCapture(s.desktop)
	var width, height int
	if err == nil {
		if width, height, err = capturer.Open(s.Quality); errors.Is(err, wire.ErrNotDrawn) {
			err = nil
		} else if err != nil {
			go capturer.Close()
		}
	}
	if err != nil {
		// No capture to be had: everybody watching is told, and the screen is
		// as it was before anybody watched, so the next to ask opens it afresh.
		s.Capturer = nil
		if s.stop != nil {
			s.stop()
			s.stop = nil
		}
		watchers := slices.Collect(maps.Values(s.Watchers))
		s.mu.Unlock()
		for _, v := range watchers {
			v.client.Safely(func() { s.End(v, err, false) })
		}
		return
	}
	s.Capturer = capturer
	// Told the same way a client is told when the screen starts, so a viewer
	// resizes its canvas instead of drawing the new screen into the old shape;
	// under the lock, so ahead of the whole picture that follows.
	for _, v := range s.Watchers {
		v.client.SayNow("channel.size", wire.ChannelSizeParams{Width: width, Height: height})
	}
	s.mu.Unlock()
}
