package bridge

import (
	"bufio"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"sync/atomic"
)

// ---- the links ---- The computer's Device is a service with no desktop of
// its own -- SYSTEM in session 0 on Windows, root with no session on Linux --
// so a copy of this program it starts in somebody's session draws what
// somebody there sees, and links back to it over loopback. Each link opens
// with a line naming the secret the copy was started with and which link it
// is; after that, asks and answers cross it as frames.
//
// Every copy that draws the window holds two links, on both systems: chat,
// which the window asks on, and approve, which the service asks on. A copy in
// a session the service cannot reach from outside holds two more, for the
// screen and the keys (session.RunAgent): Windows' session helper always, with a sixth
// for the sound, and the Linux copy on a Wayland session.

// Every ask that crosses a link, whichever link it is.
const (
	AskOpen byte = iota + 1
	AskNext
	AskClose
	AskInject
	AskApprove
	AskClipboard
	AskSetClipboard
	AskScreens
	AskChatPoll
	AskChatSay
	// Somebody else answered, so the question still up over here can go.
	AskWithdraw
	// The computer's sound, on a link of its own: open, read, close.
	AskSoundOpen
	AskSoundRead
	AskSoundClose
	// An elevated session's window: end the session.
	AskChatEnd
	// Tiles of the newest grab, encoded.
	AskPicture
	// The window's Stop allowing: everything allowed for the session taken back.
	AskChatStopAllowing
)

const (
	ReplyOK byte = iota
	ReplyError
)

// The two links every window's copy holds, and the screen's, the keys' and the
// sound's.
const (
	RoleChat    = "chat"
	RoleApprove = "approve"
	RoleFrames  = "frames"
	RoleInput   = "input"
	RoleSound   = "sound"
)

// windowRole is whether a role is one of the window's own, which is all a
// secret handed to a window and nothing else opens.
func windowRole(role string) bool { return role == RoleChat || role == RoleApprove }

const linkFrameCap = 64 << 20

// A frame is [kind:1][id:4][length:4][body]. An ask carries an id and its
// answer carries the same one, so an answer is never taken for another ask's;
// what is said unasked -- a question on the approve link, its answer -- carries
// none.

// WriteFrame writes one frame.
func WriteFrame(conn net.Conn, kind byte, id uint32, body []byte) error {
	header := make([]byte, 9)
	header[0] = kind
	binary.BigEndian.PutUint32(header[1:], id)
	binary.BigEndian.PutUint32(header[5:], uint32(len(body)))
	if _, err := conn.Write(header); err != nil {
		return err
	}
	_, err := conn.Write(body)
	return err
}

// WriteMessage is a frame said unasked.
func WriteMessage(conn net.Conn, kind byte, body []byte) error {
	return WriteFrame(conn, kind, 0, body)
}

// bufferedConn is a link read through a reader that has already taken
// something from it, so nothing that reader buffered is lost.
type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c bufferedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

// ReadFrame reads one frame: its kind, its id and its body.
func ReadFrame(reader io.Reader) (byte, uint32, []byte, error) {
	header := make([]byte, 9)
	if _, err := io.ReadFull(reader, header); err != nil {
		return 0, 0, nil, err
	}
	length := binary.BigEndian.Uint32(header[5:])
	if length > linkFrameCap {
		return 0, 0, nil, errors.New("that is too much to be a frame")
	}
	body := make([]byte, length)
	_, err := io.ReadFull(reader, body)
	return header[0], binary.BigEndian.Uint32(header[1:]), body, err
}

// ReadMessage is ReadFrame for a frame whose id nobody needs.
func ReadMessage(reader io.Reader) (byte, []byte, error) {
	kind, _, body, err := ReadFrame(reader)
	return kind, body, err
}

// ErrNotAsked is a handler's answer to an ask its link does not take: nothing
// is written back.
var ErrNotAsked = errors.New("not an ask on this link")

// Serve is the answering end of a link, the counterpart of exchange: each
// ask is handed to handle in turn, and what it answers goes back -- its bytes,
// or its error's words. It ends, and closes the link, when the link closes or
// a reply does not go.
func Serve(conn net.Conn, handle func(kind byte, body []byte) ([]byte, error)) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	for {
		kind, id, body, err := ReadFrame(reader)
		if err != nil {
			return
		}
		answer, err := handle(kind, body)
		if errors.Is(err, ErrNotAsked) {
			continue
		}
		reply := ReplyOK
		if err != nil {
			reply, answer = ReplyError, ErrorBody(err)
		}
		if WriteFrame(conn, reply, id, answer) != nil {
			return
		}
	}
}

// LinkLimit is the most one exchange may take, its ask written and its answer
// read, beyond any wait the ask itself carries. A copy that has stopped
// answering would otherwise hold whatever asked -- the screen lock among them
// -- for as long as it stays stopped.
const LinkLimit = 5 * time.Second

// ExchangeWithin is one exchange, given LinkLimit and wait on top. Each
// connection carries one exchange at a time, and each answer the id of its
// ask: one that comes back with another closes the link rather than be taken
// for this ask's. One whose ask or answer fails to cross, in time or at all,
// closes the link: an answer left half read would be taken for the next
// ask's, and a copy whose link closes is started again.
func ExchangeWithin(turn *sync.Mutex, conn net.Conn, kind byte, body []byte, wait time.Duration) ([]byte, error) {
	answer, err, _ := exchange(turn, conn, kind, body, wait)
	return answer, err
}

// exchange is ExchangeWithin, saying besides whether the link broke rather
// than answer with an error.
func exchange(turn *sync.Mutex, conn net.Conn, kind byte, body []byte, wait time.Duration) ([]byte, error, bool) {
	turn.Lock()
	defer turn.Unlock()
	if conn == nil {
		return nil, wire.ErrNobodySignedIn, false
	}
	conn.SetDeadline(time.Now().Add(LinkLimit + wait))
	defer conn.SetDeadline(time.Time{})
	id := asks.Add(1)
	if err := WriteFrame(conn, kind, id, body); err != nil {
		conn.Close()
		return nil, err, true
	}
	reply, answered, answer, err := ReadFrame(conn)
	if err == nil && answered != id {
		err = errCrossed
	}
	if err != nil {
		conn.Close()
		return nil, err, true
	}
	if reply == ReplyError {
		return nil, linkError(string(answer)), false
	}
	return answer, nil, false
}

// Link is one of a helper's links, as the service asks on it: one exchange at
// a time, and the helper told when one breaks it. A nil Link is a helper that
// has not linked, and answers that nobody is signed in.
type Link struct {
	conn net.Conn
	turn sync.Mutex
	// broke is the helper hearing that an exchange did not cross this link.
	broke func(*Link)
}

func newLink(conn net.Conn, broke func(*Link)) *Link { return &Link{conn: conn, broke: broke} }

func (l *Link) Exchange(kind byte, body []byte) ([]byte, error) {
	return l.ExchangeWithin(kind, body, 0)
}

func (l *Link) ExchangeWithin(kind byte, body []byte, wait time.Duration) ([]byte, error) {
	if l == nil {
		return nil, wire.ErrNobodySignedIn
	}
	answer, err, broken := exchange(&l.turn, l.conn, kind, body, wait)
	if broken && l.broke != nil {
		l.broke(l)
	}
	return answer, err
}

func (l *Link) close() {
	if l != nil {
		l.conn.Close()
	}
}

// asks numbers every exchange this process makes.
var asks atomic.Uint32

// errCrossed is an answer to another ask than the one just made.
var errCrossed = errors.New("an answer to another ask")

// ErrorBody is how an error crosses a link: its code, a zero byte and its
// words, or its words alone when it has no code.
func ErrorBody(err error) []byte {
	if code := wire.CodeOf(err); code != "" {
		return []byte(string(code) + "\x00" + err.Error())
	}
	return []byte(err.Error())
}

// linkError is an error read off a link: coded again where it came with a
// code, which errors.Is then matches against its sentinel.
func linkError(body string) error {
	if code, words, coded := strings.Cut(body, "\x00"); coded {
		return wire.Coded(wire.Code(code), words)
	}
	return errors.New(body)
}

func newSecret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return wire.B64.EncodeToString(raw), nil
}

// ---- the greeting ----

func Dial(link, secret, role string) (net.Conn, error) {
	conn, err := net.Dial("tcp", link)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write([]byte(secret + " " + role + "\n")); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// hello is the line a link opens with: the secret its copy was started with,
// which link it is, and, from a Windows tray, the session the tray is in.
type hello struct {
	secret, role, session string
}

// readHello reads a link's greeting, closing the link when there is none. The
// link is read through the reader that took the greeting from then on.
// Whatever arrived behind the greeting is already in its buffer: a chat
// window's first ask follows its greeting at once, and reading the socket
// directly lost it -- the window then waited on an answer that never came, and
// every ask after it waited behind that one.
func readHello(conn net.Conn) (net.Conn, hello, bool) {
	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\n')
	fields := strings.Fields(strings.TrimSpace(line))
	if err != nil || len(fields) == 0 {
		conn.Close()
		return nil, hello{}, false
	}
	h := hello{secret: fields[0]}
	if len(fields) > 1 {
		h.role = fields[1]
	}
	if len(fields) > 2 {
		h.session = fields[2]
	}
	return bufferedConn{Conn: conn, reader: reader}, h, true
}

// ---- the chat link ---- The window is on the desktop and the socket is in the
// service, and on an installed Device those are two processes.

type ChatPollAsk struct{}

type ChatSayAsk struct {
	Text string `json:"text"`
}

type ChatReply struct {
	Messages []wire.ChatMessage `json:"messages"`
	People   []wire.PresentOn   `json:"people"`
	// Allowed is anything allowed for the session standing, which the window says above
	// its message box with Stop allowing.
	Allowed bool `json:"allowed"`
	// Session is the service being an elevated session, so its window behaves
	// as a temporary session's: up from the start, Install, and a close box
	// that ends it.
	Session bool   `json:"session"`
	Error   string `json:"error,omitempty"`
}

var chatTurn sync.Mutex

// serveChat is the service's end: the window asks, chat answers.
func serveChat(conn net.Conn, chat Chat) {
	if chat == nil {
		conn.Close()
		return
	}
	// This link is one window, so it listens from now and stops when the window's
	// link closes.
	id := chat.Subscribe()
	defer chat.Unsubscribe(id)
	Serve(conn, func(kind byte, body []byte) ([]byte, error) {
		reply, err := AnswerChat(chat, id, kind, body)
		if err != nil {
			return nil, err
		}
		return json.Marshal(reply)
	})
}

// ChatExchange is the window's end of the chat link, in a copy the service
// started.
func ChatExchange(kind byte, body any) (ChatReply, bool) {
	raw, err := json.Marshal(body)
	if err != nil || ChatUp == nil {
		return ChatReply{}, false
	}
	// Install hands the Device to a service before it answers, which takes
	// longer than an exchange is given.
	answer, err := ExchangeWithin(&chatTurn, ChatUp, kind, raw, chatWait)
	if err != nil {
		return ChatReply{}, false
	}
	var out ChatReply
	if json.Unmarshal(answer, &out) != nil {
		return ChatReply{}, false
	}
	return out, true
}

// ChatUp is the link, in the copy drawing the desktop.
var ChatUp net.Conn

// ChatLinked is whether this copy's chat link is up.
func ChatLinked() bool { return ChatUp != nil }

// chatWait is what the window's asks are given beyond LinkLimit.
const chatWait = 2 * time.Minute

// ---- the approve link ---- The service asks on it, and the window answers.

// A question carries an id, and so does the answer to it: a command waiting
// to run, or a connection waiting to be let in.
type ApproveAsk struct {
	ID string `json:"id"`
	wire.Question
	WaitMS int `json:"wait_ms"`
}

// What was chosen; none for a question that ran out or was put away.
type ApproveReply struct {
	ID     string      `json:"id"`
	Choice wire.Choice `json:"choice"`
}

type ApproveWithdraw struct {
	ID string `json:"id"`
}

// A grabber's source went away -- a desktop switch, a display change -- and
// has to be opened again.
var ErrAccessLost = wire.InState(wire.CodeScreenClosed, "Screen capture", "closed")

// ErrInputBlocked is input the desktop would not take. On Windows that is a
// UAC prompt or the lock screen in front of a copy that is not SYSTEM, which
// the picture already says (screen.secure); nothing else is said about it.
var ErrInputBlocked = wire.FeatureUnavailable(wire.CodeInputBlocked, "Input", "blocked by the secure desktop")

var ErrNotDrawn = wire.InState(wire.CodeScreenAsleep, "Display", "asleep")

var ErrNoSound = wire.FeatureUnavailable(wire.CodeNoSound, "Audio", "no audio output device")

// ErrScreenUnreadable is a screen that could be found and not read: the
// drawing surfaces a grab needs could not be made.
var ErrScreenUnreadable = wire.Failed(wire.CodeScreenUnreadable, "Screen capture", "drawing surfaces not created")
