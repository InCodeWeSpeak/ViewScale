package wire

import (
	"encoding/json"
	"errors"
	"github.com/pion/webrtc/v4"
	"slices"
)

// The Go half of the wire the Durable Object speaks (workers/worker-durable-object). Field names are the wire.

type Audience string

const (
	AudiencePerson Audience = "person"
	AudienceAgent  Audience = "agent"
)

// Valid is whether a is one of the two audiences.
func (a Audience) Valid() bool { return a == AudiencePerson || a == AudienceAgent }

// ErrAudience is a call that says neither audience.
var ErrAudience = MustBe("bad_audience", "audience", "person or agent")

// Level is what one Policy setting says for one audience: disabled refuses,
// prompt asks the person at the computer, allow goes ahead with no question.
type Level string

const (
	LevelOff    Level = "disabled"
	LevelPrompt Level = "prompt"
	LevelAllow  Level = "allow"
)

// Kind is one Policy setting, and what the person at the computer may be
// asked to allow. Elevate is a setting and never one of these questions: its
// prompt is Windows' own.
type Kind string

const (
	KindConnect       Kind = "connect"
	KindCommands      Kind = "commands"
	KindScreenView    Kind = "screen_view"
	KindScreenControl Kind = "screen_control"
	KindFiles         Kind = "files"
	KindElevate       Kind = "elevate"
	KindJumpServer    Kind = "jump_server"
)

// How an ask to elevate is made: a UAC prompt at the computer, or an
// administrator's own name and password, used once.
const (
	ElevateByPrompt      = "prompt"
	ElevateByCredentials = "credentials"
)

// PolicyForDevice is what the app server hands over: one level a setting, held
// apart for people and agents -- a person's level is not their agent's.
type PolicyForDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Opening a channel: the gate before every other setting, chat included.
	PersonConnect  Level `json:"person_connect"`
	AgentConnect   Level `json:"agent_connect"`
	PersonCommands Level `json:"person_commands"`
	AgentCommands  Level `json:"agent_commands"`
	// Watching, choosing a screen to watch, and the sound.
	PersonScreenView Level `json:"person_screen_view"`
	AgentScreenView  Level `json:"agent_screen_view"`
	// The pointer, the keyboard and the clipboard; never above Screen View.
	PersonScreenControl Level `json:"person_screen_control"`
	AgentScreenControl  Level `json:"agent_screen_control"`
	// The computer's files: listing, transfer, and text file tools.
	PersonFiles Level `json:"person_files"`
	AgentFiles  Level `json:"agent_files"`
	// Raising this Device to administrator. Prompt is a UAC prompt at the
	// computer; allow is that, or an administrator's own name and password.
	PersonElevate Level `json:"person_elevate"`
	AgentElevate  Level `json:"agent_elevate"`
	// Whether this Device carries connections to Jump Devices at all, and
	// so whether one can be added through it. The Device's own, not an
	// audience's.
	JumpServer Level `json:"jump_server"`
}

// JumpDevice is one Device this one reaches for others, held to its own
// Policy, which is kept under the hash it was offered with, as this Device's
// own is.
type JumpDevice struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Address  string          `json:"address"`
	Port     int             `json:"port"`
	Protocol string          `json:"protocol"`
	Path     string          `json:"path,omitempty"`
	Policy   PolicyForDevice `json:"policy"`
	Hash     string          `json:"hash"`
}

// OnScreen is whether a Jump Device's protocol is shown on the Screen, as
// pictures driven by its pointer and keys: a Web page or an RDP desktop.
// Anything else is a terminal.
func OnScreen(protocol string) bool { return OnPage(protocol) || protocol == "rdp" }

// OnPage is whether a Jump Device's protocol is a Web page, opened in a
// browser on the Jump Server.
func OnPage(protocol string) bool { return protocol == "http" || protocol == "https" }

// jump_devices.set: every Device this one carries, on connect and at each change.
type JumpDevicesSetParams struct {
	Devices []JumpDevice `json:"devices"`
}

// jump_devices.state: which ports answered.
type JumpDevicesStateParams struct {
	Online  []string `json:"online"`
	Offline []string `json:"offline"`
}

// session.open: the channel joins the session everybody on it shares, the
// Terminal on a Device or a Jump Device's page or login. Sealed, like
// everything on a person's channel. The user, password and key sign in to an
// SSH Jump Device not signed in yet, are used once and not kept.
type SessionOpenParams struct {
	User     string `json:"user"`
	Password string `json:"password"`
	Key      string `json:"key"`
	// HostKey is the SSH host key or RDP certificate the person trusted,
	// as a host_key refusal said it: kept for next time when it is the
	// host's.
	HostKey string `json:"host_key,omitempty"`
	Cols     int    `json:"cols"`
	Rows     int    `json:"rows"`
}

type SessionSizeParams struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

type SessionClosedParams struct {
	Why
}

// terminal.type, an agent's: what it types into the Terminal, a named key
// pressed after it (ctrl+c, esc, up and the rest the terminal package names),
// and whether Return is pressed after both. A key is how a control character
// arrives: a tool call cannot carry one in text.
type SessionTypeParams struct {
	Text  string `json:"text"`
	Key   string `json:"key,omitempty"`
	Enter bool   `json:"enter"`
}

// sign_in.create: an agent signing in to an SSH or RDP Jump Device nobody
// is signed in to, as user with a password or a key. An agent holds no key to
// seal it with, so it arrives through the app server in the clear, and is
// used once and kept nowhere, as a person's is.
type JumpDeviceSignInParams struct {
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
	Key      string `json:"key,omitempty"`
	HostKey  string `json:"host_key,omitempty"`
}

// terminal.run: a command typed into the shared shell, answered with what it
// printed once it ends.
type TerminalRunParams struct {
	Command string `json:"command"`
}

// terminal.run answered: what the command printed and its exit code, or,
// still running when the wait ran out, what it printed so far.
type TerminalRunResult struct {
	Output   string `json:"output"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Running  bool   `json:"running,omitempty"`
}

// terminal.read answered: what the Terminal shows, as text.
type SessionReadResult struct {
	Text string `json:"text"`
}

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// InputEvent is every kind of input the page sends, in one shape. Type says which fields carry anything.
type InputEvent struct {
	Type   string  `json:"type"`
	X      float64 `json:"x,omitempty"`
	Y      float64 `json:"y,omitempty"`
	Notch  float64 `json:"notch,omitempty"`
	From   *Point  `json:"from,omitempty"`
	To     *Point  `json:"to,omitempty"`
	Text   string  `json:"text,omitempty"`
	Key    string  `json:"key,omitempty"`
	Button string  `json:"button,omitempty"`
	MS     int     `json:"ms,omitempty"`
}

// ---- the envelope ----

// RPCError is an error in a reply, as JSON-RPC carries it: the words for a
// person, and the reason, a code, for anything that acts on it.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Reason  Code   `json:"reason,omitempty"`
	// Data is the CodedError's, for the code that reads it.
	Data map[string]string `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return e.Message }

// Is makes errors.Is compare reasons, as CodedError's does.
func (e *RPCError) Is(target error) bool {
	t, ok := target.(*CodedError)
	return ok && e.Reason != "" && t.Code == e.Reason
}

// Refused carries a reason a person can read; asking again changes nothing.
func Refused(reason Code, text string) *RPCError {
	return &RPCError{Code: CodeRefused, Message: text, Reason: reason}
}

// RefusedBy is err refused, its code its reason: CodeFailed for an error
// with none, which nothing tells apart from another.
func RefusedBy(err error) *RPCError {
	r := Refused(reasonOf(err), err.Error())
	var c *CodedError
	if errors.As(err, &c) {
		r.Data = c.Data
	}
	return r
}

// Unavailable carries a reason that may pass, so asking again later can work.
func Unavailable(reason Code, text string) *RPCError {
	return &RPCError{Code: CodeUnavailable, Message: text, Reason: reason}
}

func UnavailableBy(err error) *RPCError { return Unavailable(reasonOf(err), err.Error()) }

func reasonOf(err error) Code {
	if code := CodeOf(err); code != "" {
		return code
	}
	return CodeFailed
}

// Why is why something stopped or was refused, as a notice carries it: the
// words, and the code.
type Why struct {
	Reason string `json:"reason"`
	Code   Code   `json:"code,omitempty"`
}

// Err is the reason as an error again, nil for none.
func (w Why) Err() error {
	if w.Reason == "" && w.Code == "" {
		return nil
	}
	return Coded(w.Code, w.Reason)
}

// WhyOf is err as a notice says it; nil is no reason.
func WhyOf(err error) Why {
	if err == nil {
		return Why{}
	}
	return Why{Reason: err.Error(), Code: reasonOf(err)}
}

// The codes of an error in a reply: JSON-RPC's own, and two of ours.
const (
	CodeNoMethod    = -32601
	CodeBadParams   = -32602
	CodeRefused     = -32000
	CodeUnavailable = -32001
)

// NoMethod is a call to a method there is not, or not on this channel;
// BadParams is one whose params do not read.
var (
	NoMethod  = &RPCError{Code: CodeNoMethod, Message: TextNoMethod}
	BadParams = &RPCError{Code: CodeBadParams, Message: TextBadParams}
)

type Envelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
	// Audience is who a client's message is from (ChannelMessage).
	Audience Audience `json:"audience,omitempty"`
}

func Notify(method string, params any) ([]byte, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return json.Marshal(Envelope{JSONRPC: "2.0", Method: method, Params: raw})
}

func Answer(id json.RawMessage, result any, err error) ([]byte, error) {
	reply := Envelope{JSONRPC: "2.0", ID: id}
	// A result is always there on success, if only as {}.
	if result == nil {
		result = struct{}{}
	}
	if err != nil {
		var rpc *RPCError
		if !errors.As(err, &rpc) {
			rpc = RefusedBy(err)
		}
		reply.Error = rpc
	} else {
		reply.Result = result
	}
	return json.Marshal(reply)
}

// ---- params, one struct per message ----

// release.set: the release the app server runs, and the hash of this
// Device's build of it, told on the sealed socket as it connects.
type ReleaseSetParams struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

// device.hello: what a Device says it is, the first message on every socket,
// which proves it.
type HelloParams struct {
	Version    string  `json:"version"`
	Installed  bool    `json:"installed"`
	RunAs      string  `json:"run_as"`
	PolicyHash *string `json:"policy_hash"`
	OS         string  `json:"os"`
	OSVersion  string  `json:"os_version"`
	Arch       string  `json:"arch"`
	Hostname   string  `json:"hostname"`
	// LocalIPs is this computer's own addresses, one per interface.
	LocalIPs []string `json:"local_ips"`
	// Desktop is whether there is a desktop to show: false on a computer with
	// no display server installed, where the page offers the Shell alone.
	Desktop bool `json:"desktop"`
}

type EndingParams struct {
	Reason string `json:"reason"`
}

type PolicySetParams struct {
	Policy PolicyForDevice `json:"policy"`
	Hash   string          `json:"hash"`
}

// policy.state, and the answer to policy.set: what this Device holds, said
// on connect and whenever it changes here, and whether that is what it was
// last offered. The comparison is made here; the app server records the hash.
type PolicyStateParams struct {
	Hash           *string `json:"hash"`
	AcceptsUpdates bool    `json:"accepts_updates"`
	Compliant      bool    `json:"compliant"`
	// Jump Devices is the hash of the Policy held for each Jump Device this
	// Device is the Jump Server for, by its id: taken or kept by the same switch.
	JumpDevices map[string]string `json:"jump_devices"`
}

// A client's one channel: who it is and its key, and nothing about what it
// will do on it, which travels sealed once it is open.
type ChannelOpenParams struct {
	ChannelID string   `json:"channel_id"`
	Audience  Audience `json:"audience"`
	ViewerKey string   `json:"viewer_key,omitempty"`
	// Who is on the other end, as the app server knows them: the account, its name
	// and address, and what they came in on -- a browser, an API key or an
	// agent.
	Who    string `json:"who,omitempty"`
	Email  string `json:"email,omitempty"`
	UserID string `json:"user_id,omitempty"`
	Client string `json:"client,omitempty"`
	// The ICE servers the app server handed this end for the channel, which its
	// direct path is answered with: STUN. None for an agent's.
	ICEServers []ICEServer `json:"ice_servers,omitempty"`
	// The Jump Device it is for, when it is not for this Device.
	JumpDevice string `json:"jump_device,omitempty"`
}

// One client on this Device, as everybody on it is told.
type PersonOn struct {
	UserID string `json:"user_id"`
	Who    string `json:"who"`
	Client string `json:"client"`
}

// people.list: everybody with a channel open here, one entry a channel.
type ChannelPeopleParams struct {
	People []PersonOn `json:"people"`
}

// channel.ping answered: when this Device read the ping and when it answered
// it, in its own clock's Unix milliseconds.
type ChannelPongParams struct {
	Arrived  int64 `json:"arrived"`
	Answered int64 `json:"answered"`
}

// ---- the computer's sound ----

// audio.start answered: the sound is on its way, as blocks of IMA ADPCM at
// this rate, one channel.
type SoundStartedParams struct {
	Rate int `json:"rate"`
}

// audio.ask: n more frames of sound asked for.
type SoundAskParams struct {
	N int `json:"n"`
}

// audio.stopped: why it stopped. final is a stop the client should not answer
// by asking again: this Device switched the sound off, or has none.
type SoundStoppedParams struct {
	Why
	Final bool `json:"final,omitempty"`
}

// elevation.create answered: administrator rights given. Also device.elevated,
// pushed to a client that arrives at an elevated session, so it shows it and
// offers to end it.
type DeviceElevatedParams struct {
	Active  bool `json:"active,omitempty"`
	Session bool `json:"session,omitempty"`
}

// elevation.create: a person or an agent asking to raise this Device to
// administrator for the session. Mode is "prompt" (a UAC prompt at the
// computer) or "credentials" (an administrator's own name and password, used
// once). The name and password travel inside a person's sealed channel, or in
// an agent's ask, and are never written.
type DeviceElevateParams struct {
	Mode     string `json:"mode,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

// An agent's ask on its held channel, carried by the app server as one request and
// answered as one.
type AgentAskParams struct {
	ChannelID string `json:"channel_id"`
	// Sealed is an AgentAsk sealed with the channel's keys, base64url.
	Sealed string `json:"sealed"`
}

// AgentAsk is what an ask carried by the app server holds, sealed: the
// method, its params, and the audience it is made for, which the app server
// writes as agent whatever its caller sent.
type AgentAsk struct {
	Method   string          `json:"method"`
	Params   json.RawMessage `json:"params,omitempty"`
	Audience Audience        `json:"audience"`
}

// What an agent's asks carry, where it is not what the same message carries on
// a channel.
type ScreenUseAsk struct {
	Actions json.RawMessage `json:"actions"`
}

// ScreenElement is one visible UI element on the screen, read from the OS
// accessibility tree or a Web Jump Device's page, with its center in 0..1
// coordinates ready for screen.use.
type ScreenElement struct {
	Role    string  `json:"role"`
	Name    string  `json:"name,omitempty"`
	Value   string  `json:"value,omitempty"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	W       float64 `json:"w,omitempty"`
	H       float64 `json:"h,omitempty"`
	Focused bool    `json:"focused,omitempty"`
	Checked *bool   `json:"checked,omitempty"`
}

// ScreenReadResult is screen.read's answer: the screen's dimensions and its
// visible UI elements, in tree order.
type ScreenReadResult struct {
	Width     int             `json:"width,omitempty"`
	Height    int             `json:"height,omitempty"`
	Elements  []ScreenElement `json:"elements"`
	Truncated bool            `json:"truncated,omitempty"`
}

// FilesReadAsk is an agent's text read of one file, by 1-indexed line range.
type FilesReadAsk struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
}

// FilesReadResult is files.read's answer.
type FilesReadResult struct {
	Path       string `json:"path"`
	StartLine  int    `json:"start_line"`
	EndLine    int    `json:"end_line"`
	TotalLines int    `json:"total_lines"`
	Truncated  bool   `json:"truncated,omitempty"`
	Content    string `json:"content"`
}

// FilesUpdateAsk is an exact search-and-replace edit of a text file.
type FilesUpdateAsk struct {
	Path        string `json:"path"`
	Target      string `json:"target"`
	Replacement string `json:"replacement"`
	All         bool   `json:"all,omitempty"`
}

// FilesCreateAsk writes a text file, refusing to clobber an existing one unless
// Overwrite is true.
type FilesCreateAsk struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	Overwrite bool   `json:"overwrite,omitempty"`
}

type SayAsk struct {
	Text string `json:"text"`
}

// screens.update: the screen shown.
type ScreensUpdateParams struct {
	Chosen string `json:"chosen"`
}

// page.update: a Web Jump Device's page sent to a URL, or back or forward in
// its history. A URL without a scheme or host is read against the page's
// own address.
type PageUpdateParams struct {
	To string `json:"to"`
}

// What the client may use now, so it can show what is there: each setting's
// level for this audience, a prompt already allowed this session read as
// allow. Each use is checked again when it arrives.
type ChannelOpenOk struct {
	ChannelID string `json:"channelId"`
	Sealed    bool   `json:"sealed"`
	// The public half of the key this Device made for this channel alone,
	// which the client derives the channel's keys with.
	DeviceKey string `json:"deviceKey,omitempty"`
	Commands  Level  `json:"commands"`
	View      Level  `json:"view"`
	Control   Level  `json:"control"`
	Files     Level  `json:"files"`
	// How this audience may elevate. The page shows the right control; the
	// Device checks again when asked.
	Elevate Level `json:"elevate"`
}

// ask.waiting: something asked on a channel waits for the person at the
// computer to answer -- the screen, Control or the files -- so the client can
// say so. A person's page is told on its channel; for an agent's held channel
// it goes to the app server instead, naming the channel, and the app server waits for
// the agent's call that much longer.
type AskWaitingParams struct {
	ChannelID string `json:"channel_id,omitempty"`
	Kind      Kind   `json:"kind"`
}

// screen.control answered: the client watching without Control has it now.
type ScreenControlParams struct {
	Input bool `json:"input,omitempty"`
}

// ---- the screen ----

// A Web Jump Device's page and an RDP Jump Device's desktop are the size
// asked for when it opens, PageWidth by PageHeight when none is, and keep it
// for everybody who joins: each viewer scales the picture to fit, so viewers
// never fight over its size.
const (
	PageWidth  = 1920
	PageHeight = 1080
)

// PageSize is the size a page or desktop opens at: width by height when both
// are a size a screen has, PageWidth by PageHeight otherwise, and always an
// even width, which RDP asks for.
func PageSize(width, height int) (int, int) {
	if width < 200 || width > 4000 || height < 200 || height > 4000 {
		return PageWidth, PageHeight
	}
	return width &^ 1, height
}

type ScreenStartParams struct {
	FPS     int `json:"fps,omitempty"`
	Quality int `json:"quality,omitempty"`
	// The size a Web Jump Device's page or an RDP Jump Device's desktop opens
	// at when nobody has it open, PageSize's; a computer's desktop is the size
	// it is, and ignores these.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
	// Who an RDP Jump Device's desktop signs in as when none is open: a user,
	// which may be DOMAIN\user or user@domain, and a password used once and
	// kept nowhere.
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	// HostKey is the RDP certificate the person trusted, as SessionOpenParams'.
	HostKey string `json:"host_key,omitempty"`
}

// screen.start answered: the picture's size and pace, and whether this client
// drives it.
type ScreenStartedParams struct {
	Width  int  `json:"width"`
	Height int  `json:"height"`
	FPS    int  `json:"fps"`
	Input  bool `json:"input"`
}

// screen.ask: n more pictures asked for.
type ScreenAskParams struct {
	N int `json:"n"`
}

// screen.secure: a UAC prompt or the lock screen is in front of the desktop
// this copy captures, which it cannot see; the picture holds still until it
// goes.
type ScreenSecureParams struct {
	Secure bool `json:"secure"`
}

// The screen stopped from this end. Final is a stop the client should not
// answer by asking again: this Device switched the screen off.
type ScreenStoppedParams struct {
	Why
	Final bool `json:"final,omitempty"`
}

// ---- files ----

// An empty path is the roots: the drives on Windows, / elsewhere. From is the
// entry the page starts at, as the page before it said; none is the first.
type FilesListParams struct {
	Path string `json:"path,omitempty"`
	From int    `json:"from,omitempty"`
}

// Name is the whole path of the file to send.
type FilesGetParams struct {
	Name string `json:"name"`
}

// Into is the directory to write in; Name is one filename within it.
type FilesPutParams struct {
	Into   string `json:"into,omitempty"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest,omitempty"`
}

// Name is the whole path of the thing to remove.
type FilesDeleteParams struct {
	Name string `json:"name"`
}

// files.delete answered: what was removed, so the console can take it off the
// list it is showing without asking for the whole directory again.
type FilesGoneParams struct {
	Name string `json:"name"`
}

// files.list answered: one page of a directory. From is the entry it starts
// at, and Next the From to ask with for the page after it, none after the last.
type FilesListedParams struct {
	Path   string      `json:"path"`
	Parent string      `json:"parent"`
	Files  []FileEntry `json:"files"`
	From   int         `json:"from,omitempty"`
	Next   int         `json:"next,omitempty"`
}

// files.get answered: what is about to arrive on the frames, how much, and
// what it should add up to when it has.
type FilesSendingParams struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

// files.sent: the last of a download's bytes have gone.
type FilesSentParams struct {
	Name string `json:"name"`
}

// files.received carries the name it actually landed under, which is not always
// the name it was sent as -- a name already in use is numbered -- and the whole
// path, because it can land anywhere now.
type FilesReceivedParams struct {
	Name string `json:"name"`
	Path string `json:"path,omitempty"`
}

// How far into a download the client has asked for, counted from its start.
type FilesMoreParams struct {
	Upto int64 `json:"upto"`
}

// files.got: how much of an upload has landed.
type FilesGotParams struct {
	Got int64 `json:"got"`
}

// files.failed: a transfer that had started, stopped part way.
type FilesFailedParams struct {
	Name string `json:"name,omitempty"`
	Why
}

// channel.input: its events are left unread until it is known this client may
// drive, and then read an event at a time (ReadInput).
type ChannelInputParams struct {
	Events json.RawMessage `json:"events"`
}

// channel.input.refused: why a batch of input was not taken.
type InputRefusedParams struct {
	Why
}

// screens.list and screens.update: with chosen, that screen is captured; answered, which
// screens this Device has and which one is being sent.
type ChannelScreensParams struct {
	Screens []ScreenInfo `json:"screens,omitempty"`
	Chosen  string       `json:"chosen"`
}

// The picture changed shape -- a screen was chosen, or the one being shown was
// resized.
type ChannelSizeParams struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// clipboard.read: answered with the text on this computer's clipboard.
type ChannelClipboardParams struct {
	Text string `json:"text,omitempty"`
}

// channel.close, both ways between this Device and the app server, which reads
// which channel it is.
type ChannelCloseParams struct {
	ChannelID string `json:"channel_id"`
	Why
}

// channel.waiting, to the app server: a channel being opened waits for the person
// at the computer to let it in, so its viewer can say so and the app server waits
// for it that much longer.
type ChannelWaitingParams struct {
	ChannelID string `json:"channel_id"`
}

type ChannelStatusParams struct {
	Note string `json:"note"`
}

// ---- binary framing ----

const frameMagic = "VSF1"

func FrameEncode(channelID string, payload []byte) []byte {
	out := make([]byte, 0, 5+len(channelID)+len(payload))
	out = append(out, frameMagic...)
	out = append(out, byte(len(channelID)))
	out = append(out, channelID...)
	return append(out, payload...)
}

func FrameDecode(buf []byte) (string, []byte, bool) {
	if len(buf) < 5 || string(buf[:4]) != frameMagic {
		return "", nil, false
	}
	length := int(buf[4])
	if len(buf) < 5+length {
		return "", nil, false
	}
	return string(buf[5 : 5+length]), buf[5+length:], true
}

// ---- what rides a channel ----
//
// Everything on a channel after it opens is a frame, sealed whole: one byte
// saying what the rest is (common/frames.go), then the rest. The app server adds and
// strips the channel header and reads nothing else, so which feature a frame
// belongs to travels inside the seal with what it says.

type ChannelMessage struct {
	// A call's own number, or nothing for a notification.
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
	// Audience is who the message is from, a person or an agent, set by
	// whoever sealed it; the Policy, the questions asked and the log follow it.
	Audience Audience `json:"audience"`
	// When it was read off the channel, in Unix milliseconds.
	Arrived int64 `json:"-"`
}

// p2p.offer and p2p.answer: a direct path's description, and p2p.candidate:
// one candidate found after it, sent the moment it is found. Each carries the
// number the client gave the setup it belongs to. Sealed on the channel like
// everything else on it.
type DirectParams struct {
	Setup int64  `json:"setup"`
	SDP   string `json:"sdp"`
}

type CandidateParams struct {
	Setup     int64  `json:"setup"`
	Candidate string `json:"candidate"`
}

// ---- chat ---- chat.create is a line said; it comes back as chat.said, as it
// reaches everybody.
type ChatSayParams struct {
	Text string `json:"text,omitempty"`
}

// chatHistoryParams answers "what has been said here", which only this Device
// can answer: it is the only place the thread is kept.

// ChatSaidParams is one message arriving at a console, whoever said it.
type ChatSaidParams struct {
	Message *ChatMessage `json:"message,omitempty"`
}

// Size is what a message holds while it waits.
// IsCall is whether m is a call, to be answered: it has an id, and not null.
func (m ChannelMessage) IsCall() bool { return len(m.ID) > 0 && string(m.ID) != "null" }

func (m ChannelMessage) Size() int { return len(m.ID) + len(m.Method) + len(m.Params) }

// ChatMessage is one line, in the shape it crosses the wire.
type ChatMessage struct {
	At   int64  `json:"at"`
	Side string `json:"side"` // device, person, agent or system
	Who  string `json:"who"`  // who said it, empty for whoever is at the Device
	// The account that said it, so a page can tell its own lines from another
	// operator's of the same name. Empty for whoever is at the Device.
	UserID string `json:"user_id,omitempty"`
	Text   string `json:"text"`
	// Joined is who a "joined." line is about, by name alone, so the window on
	// the computer keeps one such line for each person.
	Joined string `json:"joined,omitempty"`
}

// PresentOn is one account on this Device as the window's strip shows it:
// by name, and whether it is here itself -- a page, a script, the Bridge --
// with an agent, or both. An agent is its person's, not a second entry.
type PresentOn struct {
	Name   string `json:"name"`
	Person bool   `json:"person,omitempty"`
	Agent  bool   `json:"agent,omitempty"`
}

// FileEntry is one thing in a directory, as the console lists it.
type FileEntry struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	At   int64  `json:"at"`
	Dir  bool   `json:"dir,omitempty"`
}

// pair is one setting held once for people and once for agents.
type pair[T any] struct {
	Person T `json:"person"`
	Agent  T `json:"agent"`
}

// of is the half one audience reads.
func (p pair[T]) of(a Audience) T {
	if a == AudienceAgent {
		return p.Agent
	}
	return p.Person
}

// rank orders the levels, lowest first.
func (l Level) rank() int {
	switch l {
	case LevelPrompt:
		return 1
	case LevelAllow:
		return 2
	}
	return 0
}

// Level is what the app server's Policy says for one audience and one setting. No
// Policy, a setting the audience does not have -- an agent's files -- and a
// value this build has no name for are all off. Screen Control is never read
// above Screen View: the app server refuses one set higher, and a Policy that
// carried one anyway drives no screen it may not show.
func (p *PolicyForDevice) Level(a Audience, k Kind) Level {
	if p == nil {
		return LevelOff
	}
	var l Level
	switch k {
	case KindConnect:
		l = pair[Level]{p.PersonConnect, p.AgentConnect}.of(a)
	case KindCommands:
		l = pair[Level]{p.PersonCommands, p.AgentCommands}.of(a)
	case KindScreenView:
		l = pair[Level]{p.PersonScreenView, p.AgentScreenView}.of(a)
	case KindScreenControl:
		l = pair[Level]{p.PersonScreenControl, p.AgentScreenControl}.of(a)
		if view := p.Level(a, KindScreenView); l.rank() > view.rank() {
			l = view
		}
	case KindFiles:
		l = pair[Level]{p.PersonFiles, p.AgentFiles}.of(a)
	case KindElevate:
		l = pair[Level]{p.PersonElevate, p.AgentElevate}.of(a)
	case KindJumpServer:
		// On or off: nobody is asked to carry a connection.
		if p.JumpServer == LevelAllow {
			return LevelAllow
		}
		return LevelOff
	}
	switch l {
	case LevelPrompt, LevelAllow:
		return l
	}
	return LevelOff
}

func Clamp(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

// ScreenInfo is one monitor as the console offers it.
type ScreenInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	W       int    `json:"w"`
	H       int    `json:"h"`
	Primary bool   `json:"primary"`
}

// Question is one thing the person at the computer is asked to allow, and the
// answers it may be given: only those the Policy can grant.
type Question struct {
	Kind     Kind     `json:"kind"`
	Audience Audience `json:"audience"`
	// Who is asking, as the question names them: the account's name and
	// address, "Name <email>", since a name is anybody's to change. An agent
	// is named as that account's.
	Who string `json:"who,omitempty"`
	// The account's name alone, which is how the window's strip and chat name
	// it.
	Name string `json:"name,omitempty"`
	// The command, exactly as it would run; empty for anything else.
	Command string `json:"command,omitempty"`
	// The answers offered, in the order they are drawn: Deny first, always.
	Offers []Choice `json:"offers"`
}

// Connecting is whether this is somebody waiting to connect.
func (q Question) Connecting() bool { return q.Kind == KindConnect }

// Takes is whether said is one of the answers this question offered.
func (q Question) Takes(said Choice) bool { return slices.Contains(q.Offers, said) }

// Choice is what the person at the computer said to a question.
type Choice string

const (
	// Nobody answered before the wait ran out, or the question was put away.
	ChoiceNone Choice = ""
	// Nobody is signed in to be asked.
	ChoiceNobody Choice = "nobody"
	ChoiceDeny   Choice = "deny"
	// Allow: this connection, this command, the files for the session.
	ChoiceAllow Choice = "allow"
	// Always Allow: this command and every later one from the same audience,
	// for the session.
	ChoiceAlways Choice = "always"
	// View, and View and Control: the screen, for the session.
	ChoiceView    Choice = "view"
	ChoiceControl Choice = "control"
	// Not an answer anybody gives: the question was not put, because the one
	// before it settled it.
	ChoiceCovered Choice = "covered"
)

// Label is an answer's button.
func (a Choice) Label() string {
	switch a {
	case ChoiceDeny:
		return "Deny"
	case ChoiceAllow:
		return "Allow"
	case ChoiceAlways:
		return "Always Allow"
	case ChoiceView:
		return "View"
	case ChoiceControl:
		return "View and Control"
	}
	return ""
}

// The answers each question offers, past Deny.
var OffersAllow = []Choice{ChoiceDeny, ChoiceAllow}

// ICEServer is one ICE server as the app server hands it out, in WebRTC's shape.
type ICEServer = webrtc.ICEServer
