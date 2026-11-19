package helper

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/desktop"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/input"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/screen"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/sound"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// ---- every ask ----

// Every ask that crosses a copy's connection, by the number it crosses as.
const (
	askOpen byte = iota + 1
	askNext
	askPicture
	askScreens
	askClose
	askInject
	askClipboard
	askSetClipboard
	askSoundOpen
	askSoundRead
	askSoundClose
	// The service's question for the window, the word that somebody else
	// answered it, and the window's answer, each said unasked.
	tellApprove
	tellWithdraw
	tellApproved
	// The window's asks of the service.
	AskChatPoll
	AskChatSay
	AskChatEnd
	AskChatStopAllowing
	// The tray's switches, read and set.
	askSwitches
	askSetSwitches
)

// lane is where an ask waits its turn on the end that answers it.
type lane uint8

const (
	laneScreen lane = iota + 1
	laneKeys
	laneSound
	laneWindow
	laneChat
)

type ask struct {
	lane  lane
	serve func(e *end, c *Conn, body []byte) ([]byte, error)
}

// asks is every ask by its number: the lane it waits in, and how the end that
// answers it does. The copy answers the screen, the keys, the sound and the
// service's questions; the service answers the window's chat and its answers.
var asks = map[byte]ask{
	askOpen:             {laneScreen, (*end).open},
	askNext:             {laneScreen, (*end).next},
	askPicture:          {laneScreen, (*end).picture},
	askScreens:          {laneScreen, (*end).screens},
	askClose:            {laneScreen, (*end).closeScreen},
	askInject:           {laneKeys, (*end).inject},
	askClipboard:        {laneKeys, (*end).clipboard},
	askSetClipboard:     {laneKeys, (*end).setClipboard},
	askSoundOpen:        {laneSound, (*end).soundOpen},
	askSoundRead:        {laneSound, (*end).soundRead},
	askSoundClose:       {laneSound, (*end).soundClose},
	tellApprove:         {laneWindow, (*end).approve},
	tellWithdraw:        {laneWindow, (*end).withdraw},
	tellApproved:        {laneWindow, (*end).approved},
	AskChatPoll:         {laneChat, chatAsk(AskChatPoll)},
	AskChatSay:          {laneChat, chatAsk(AskChatSay)},
	AskChatEnd:          {laneChat, chatAsk(AskChatEnd)},
	AskChatStopAllowing: {laneChat, chatAsk(AskChatStopAllowing)},
	askSwitches:         {laneChat, (*end).switches},
	askSetSwitches:      {laneChat, (*end).setSwitches},
}

// end is what one end of a connection answers with, and what it holds open
// for the far end.
type end struct {
	// The copy's: its session's desktop, its window, and what the service has
	// open on them.
	desktop desktop.Desktop
	window  Window
	sound   bool
	osEnd
	capture    screen.Capturer
	opened     OpenAsk
	everOpened bool
	keys       input.Injector
	heard      sound.Source
	// The service's: the daemon the window's chat reaches, the window as it
	// listens to it, and the desk its answers go to.
	chat     Chat
	chatID   int
	chatting atomic.Bool
	approver *Approver
}

// leave lets go of what a lane held, once the connection has closed: the
// service that asked has gone.
func (e *end) leave(l lane) {
	switch l {
	case laneScreen:
		if e.capture != nil {
			e.capture.Close()
			e.capture = nil
		}
	case laneKeys:
		if e.keys != nil {
			e.keys.Close()
			e.keys = nil
		}
	case laneSound:
		if e.heard != nil {
			e.heard.Close()
			e.heard = nil
		}
	case laneWindow:
		if e.window != nil {
			e.window.WithdrawAll()
		}
	case laneChat:
		if e.chatting.Load() {
			e.chat.Unsubscribe(e.chatID)
		}
	}
	e.left(l)
}

// ---- the screen ----

// OpenAsk is the screen's open, and OpenReply its answer.
type OpenAsk struct {
	Quality int `json:"quality"`
	// Which screen, said again every time the capture opens rather than held
	// by the copy between opens.
	Screen string `json:"screen,omitempty"`
}

type OpenReply struct {
	Width  int `json:"width"`
	Height int `json:"height"`
	// Asleep is a screen opened with nobody drawing it: the size still holds
	// and the service says "Screen asleep." instead of stopping.
	Asleep bool `json:"asleep,omitempty"`
}

func (e *end) open(_ *Conn, body []byte) ([]byte, error) {
	if e.desktop == nil {
		return nil, errNotOffered
	}
	var ask OpenAsk
	json.Unmarshal(body, &ask)
	e.onScreen()
	e.opened, e.everOpened = ask, true
	screen.ChooseScreen(ask.Screen)
	if e.capture != nil {
		e.capture.Close()
		e.capture = nil
	}
	capture, err := e.desktop.Capturer()
	if err != nil {
		return nil, err
	}
	e.capture = capture
	var reply OpenReply
	reply.Width, reply.Height, err = capture.Open(ask.Quality)
	if errors.Is(err, wire.ErrNotDrawn) {
		reply.Asleep, err = true, nil
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(reply)
}

// reopen makes the capture again, opened as it last was, on the desktop the
// lane is attached to now.
func (e *end) reopen() {
	if e.capture == nil || !e.everOpened {
		return
	}
	e.capture.Close()
	e.capture = nil
	if made, err := e.desktop.Capturer(); err == nil {
		if _, _, err := made.Open(e.opened.Quality); err == nil || errors.Is(err, wire.ErrNotDrawn) {
			e.capture = made
		} else {
			made.Close()
		}
	}
}

var errNotOpen = wire.InState(wire.CodeFailed, "Screen capture", "not open")

func (e *end) next(_ *Conn, _ []byte) ([]byte, error) {
	e.onScreen()
	if e.capture == nil {
		return nil, errNotOpen
	}
	changed, whole, err := e.capture.Next()
	if err != nil {
		return nil, err
	}
	return TileList(changed, whole), nil
}

func (e *end) picture(_ *Conn, body []byte) ([]byte, error) {
	e.onScreen()
	if e.capture == nil {
		return nil, errNotOpen
	}
	return e.capture.Picture(ReadTileList(body))
}

// screens is what monitors are attached, asked here rather than answered by
// the service.
func (e *end) screens(_ *Conn, _ []byte) ([]byte, error) {
	if e.desktop == nil {
		return nil, errNotOffered
	}
	return json.Marshal(e.desktop.Screens())
}

func (e *end) closeScreen(_ *Conn, _ []byte) ([]byte, error) {
	if e.capture != nil {
		e.capture.Close()
		e.capture = nil
	}
	return nil, nil
}

// TileList is tiles by number as they cross, either way: a byte that is 1 for
// every tile, then each number in two bytes.
func TileList(tiles []int, whole bool) []byte {
	out := make([]byte, 1, 1+2*len(tiles))
	if whole {
		out[0] = 1
	}
	for _, t := range tiles {
		out = binary.BigEndian.AppendUint16(out, uint16(t))
	}
	return out
}

func ReadTileList(raw []byte) (tiles []int, whole bool) {
	if len(raw) == 0 {
		return nil, false
	}
	for at := 1; at+2 <= len(raw); at += 2 {
		tiles = append(tiles, int(binary.BigEndian.Uint16(raw[at:])))
	}
	return tiles, raw[0] == 1
}

// ---- the keys and the clipboard ----

// The pointer and keyboard are made when first asked for, kept for every
// channel the service asks for, and closed with the connection.
func (e *end) inject(_ *Conn, body []byte) ([]byte, error) {
	if e.desktop == nil {
		return nil, errNotOffered
	}
	e.onKeys()
	var events []wire.InputEvent
	err := json.Unmarshal(body, &events)
	if err == nil && e.keys == nil {
		e.keys, err = e.desktop.Injector()
	}
	if err == nil {
		err = e.keys.Inject(events)
	}
	return nil, err
}

func (e *end) clipboard(_ *Conn, _ []byte) ([]byte, error) {
	if e.desktop == nil {
		return nil, errNotOffered
	}
	e.onKeys()
	text, err := e.desktop.ReadClipboard()
	return []byte(text), err
}

// ClipboardTyped is the copy's answer when it typed the text rather than put
// it on the clipboard.
const ClipboardTyped = "typed"

func (e *end) setClipboard(c *Conn, body []byte) ([]byte, error) {
	if e.desktop == nil {
		return nil, errNotOffered
	}
	if e.onKeys() == "Winlogon" {
		// The sign-in box on Winlogon's desktop ignores a paste, so text meant
		// for it is typed into it instead.
		events, err := json.Marshal([]wire.InputEvent{{Type: "type", Text: string(body)}})
		if err == nil {
			_, err = e.inject(c, events)
		}
		if err != nil {
			return nil, err
		}
		return []byte(ClipboardTyped), nil
	}
	_, err := e.desktop.WriteClipboard(string(body))
	return nil, err
}

// ---- the sound ----

func (e *end) soundOpen(_ *Conn, _ []byte) ([]byte, error) {
	if !e.sound {
		return nil, errNotOffered
	}
	if e.heard == nil {
		heard, err := e.desktop.Sound()
		if err != nil {
			return nil, err
		}
		e.heard = heard
	}
	return nil, nil
}

// soundWait is the most a read of the sound waits for some to arrive.
const soundWait = 40 * time.Millisecond

// soundRead is what has been captured since the last read, waited for a
// moment; none is an empty answer.
func (e *end) soundRead(_ *Conn, _ []byte) ([]byte, error) {
	if e.heard == nil {
		return nil, sound.ErrSoundClosed
	}
	ctx, cancel := context.WithTimeout(context.Background(), soundWait)
	defer cancel()
	samples, err := e.heard.Read(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(samples)*2)
	for i, s := range samples {
		binary.LittleEndian.PutUint16(out[i*2:], uint16(s))
	}
	return out, nil
}

func (e *end) soundClose(_ *Conn, _ []byte) ([]byte, error) {
	if e.heard != nil {
		e.heard.Close()
		e.heard = nil
	}
	return nil, nil
}

// ---- the window's questions ----

// Window is the window a copy puts the service's questions in.
type Window interface {
	// Ask puts a question up, and calls answer once with what was chosen.
	Ask(q ApproveAsk, answer func(wire.Choice))
	Withdraw(id string)
	WithdrawAll()
}

// ApproveAsk is a question with its id, which its answer carries: a command
// waiting to run, or a connection waiting to be let in.
type ApproveAsk struct {
	ID string `json:"id"`
	wire.Question
	WaitMS int `json:"wait_ms"`
}

// ApproveReply is what was chosen; none for a question that ran out or was put
// away.
type ApproveReply struct {
	ID     string      `json:"id"`
	Choice wire.Choice `json:"choice"`
}

type ApproveWithdraw struct {
	ID string `json:"id"`
}

// approve puts the question up here, before the next word is taken, so a
// withdrawal right behind it finds it.
func (e *end) approve(c *Conn, body []byte) ([]byte, error) {
	var ask ApproveAsk
	if e.window == nil || json.Unmarshal(body, &ask) != nil {
		return nil, nil
	}
	e.window.Ask(ask, func(said wire.Choice) {
		if raw, err := json.Marshal(ApproveReply{ID: ask.ID, Choice: said}); err == nil {
			c.tell(tellApproved, raw)
		}
	})
	return nil, nil
}

func (e *end) withdraw(_ *Conn, body []byte) ([]byte, error) {
	var gone ApproveWithdraw
	if e.window != nil && json.Unmarshal(body, &gone) == nil {
		e.window.Withdraw(gone.ID)
	}
	return nil, nil
}

func (e *end) approved(_ *Conn, body []byte) ([]byte, error) {
	var answer ApproveReply
	if e.approver != nil && json.Unmarshal(body, &answer) == nil {
		Desk.answered(e.approver, answer)
	}
	return nil, nil
}

// ---- the chat ----

// Chat is the daemon as the chat window reaches it: answered in this process
// for a Device in somebody's own session, and across the connection for the
// service's copies.
type Chat interface {
	// SaidHere takes a line typed at this computer.
	SaidHere(text string)
	// Drain is what has been said since this window last asked; Subscribe and
	// Unsubscribe are a window starting and stopping.
	Drain(id int) []wire.ChatMessage
	Subscribe() int
	Unsubscribe(id int)
	// People is who is on this Device, for the strip across the window's top.
	People() []wire.PresentOn
	// Allowed is whether anything allowed for the session stands, and
	// StopAllowing takes it back.
	Allowed() bool
	StopAllowing()
	// SessionNow is whether an elevated session's service is still a
	// session, and EndSession ends it.
	SessionNow() bool
	EndSession()
	// Switches is the Policy switches the tray shows, and SetSwitch changes
	// them: the daemon writes the file, nobody else.
	Switches() store.PolicyFile
	SetSwitch(change func(*store.PolicyFile))
}

// switchesSaid is the tray's switches as they cross.
type switchesSaid struct {
	AcceptsUpdates bool `json:"accepts_updates"`
	GetPolicy      bool `json:"get_policy"`
}

func (e *end) switches(_ *Conn, _ []byte) ([]byte, error) {
	if e.chat == nil {
		return nil, errNotOffered
	}
	f := e.chat.Switches()
	return json.Marshal(switchesSaid{AcceptsUpdates: f.AcceptsUpdates, GetPolicy: f.GetPolicy})
}

func (e *end) setSwitches(_ *Conn, body []byte) ([]byte, error) {
	var said switchesSaid
	if e.chat == nil || json.Unmarshal(body, &said) != nil {
		return nil, errNotOffered
	}
	e.chat.SetSwitch(func(f *store.PolicyFile) {
		f.AcceptsUpdates = said.AcceptsUpdates
		f.GetPolicy = f.GetPolicy || said.GetPolicy
	})
	return nil, nil
}

// Switches is the service's Policy switches, as a tray shows them.
func (c *Conn) Switches() store.PolicyFile {
	f := store.DefaultPolicyFile()
	var said switchesSaid
	if answer, err := c.ask(askSwitches, nil, 0); err == nil && json.Unmarshal(answer, &said) == nil {
		f.AcceptsUpdates, f.GetPolicy = said.AcceptsUpdates, said.GetPolicy
	}
	return f
}

// SetSwitch changes the service's Policy switches from a tray: the change is
// made to what the service holds now, and the switches sent back.
func (c *Conn) SetSwitch(change func(*store.PolicyFile)) {
	f := c.Switches()
	change(&f)
	if raw, err := json.Marshal(switchesSaid{AcceptsUpdates: f.AcceptsUpdates, GetPolicy: f.GetPolicy}); err == nil {
		c.ask(askSetSwitches, raw, 0)
	}
}

type ChatSayAsk struct {
	Text string `json:"text"`
}

type ChatReply struct {
	Messages []wire.ChatMessage `json:"messages"`
	People   []wire.PresentOn   `json:"people"`
	// Allowed is anything allowed for the session standing, which the window
	// says above its message box with Stop allowing.
	Allowed bool `json:"allowed"`
	// Session is the service being an elevated session, so its window behaves
	// as a temporary session's: up from the start, Install, and a close box
	// that ends it.
	Session bool   `json:"session"`
	Error   string `json:"error,omitempty"`
}

// chatAsk is one of the window's asks, at the service's end: the window
// listens from its first.
func chatAsk(kind byte) func(e *end, c *Conn, body []byte) ([]byte, error) {
	return func(e *end, _ *Conn, body []byte) ([]byte, error) {
		if e.chat == nil {
			return nil, errNotOffered
		}
		if !e.chatting.Load() {
			e.chatID = e.chat.Subscribe()
			e.chatting.Store(true)
		}
		reply := AnswerChat(e.chat, e.chatID, kind, body)
		return json.Marshal(reply)
	}
}

// AnswerChat is one ask of the window's, answered by chat for the window
// listening as id: what it asked done, and then what has been said since its
// last ask, who is here, and whether anything allowed stands.
func AnswerChat(chat Chat, id int, kind byte, body []byte) ChatReply {
	switch kind {
	case AskChatSay:
		var ask ChatSayAsk
		json.Unmarshal(body, &ask)
		chat.SaidHere(ask.Text)
	case AskChatEnd:
		go chat.EndSession()
	case AskChatStopAllowing:
		chat.StopAllowing()
	}
	return ChatReply{Session: chat.SessionNow(), Messages: chat.Drain(id), People: chat.People(), Allowed: chat.Allowed()}
}

// chatWait is what the window's asks are given beyond Limit: Install hands
// the Device to a service before it answers.
const chatWait = 2 * time.Minute

// Chat is one of the window's asks of the service, from a copy.
func (c *Conn) Chat(kind byte, body any) (ChatReply, bool) {
	raw, err := json.Marshal(body)
	if err != nil {
		return ChatReply{}, false
	}
	answer, err := c.ask(kind, raw, chatWait)
	if err != nil {
		return ChatReply{}, false
	}
	var out ChatReply
	if json.Unmarshal(answer, &out) != nil {
		return ChatReply{}, false
	}
	return out, true
}
