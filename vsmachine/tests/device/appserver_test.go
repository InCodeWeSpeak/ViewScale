package device_test

import (
	"bufio"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/seal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/device"
)

// ---- an app server the daemon dials ----
//
// fakeAppServer answers a Device's socket as the app server does, as far as a
// lifecycle needs: it takes the upgrade, notes every message the Device says,
// and can say something back, close the socket with a code, or refuse the
// upgrade with a status.

type fakeAppServer struct {
	t      *testing.T
	server *httptest.Server
	// key is its X25519 key, as the app server's is; public is its public
	// half as a Device holds it; device is the public key of the Device the
	// tests run, made from an all-zero seed.
	key    *ecdh.PrivateKey
	public string
	device []byte

	mu sync.Mutex
	// refuse is a status the next upgrades are answered with; 0 takes them.
	refuse int
	// version is the release said in release.set on each socket taken.
	version string
	conns   []*serverConn
	said    []said
	dials   int
	heard   chan said
	opened  chan *serverConn
	// frames, when set, is every channel frame the Device sends, in the order
	// it arrived; nil drops them.
	frames chan []byte
}

// said is one message from the Device: its method, or "answer" for an answer.
type said struct {
	Method string          `json:"method"`
	ID     json.RawMessage `json:"id"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

func newAppServer(t *testing.T) *fakeAppServer {
	key, _ := ecdh.X25519().GenerateKey(rand.Reader)
	device, _ := store.IdentityFrom(make([]byte, 32))
	a := &fakeAppServer{t: t, key: key, public: base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()),
		device: device.Key.PublicKey().Bytes(), heard: make(chan said, 256), opened: make(chan *serverConn, 16)}
	a.server = httptest.NewTLSServer(http.HandlerFunc(a.serve))
	t.Cleanup(func() {
		a.mu.Lock()
		for _, c := range a.conns {
			c.conn.Close()
		}
		a.mu.Unlock()
		a.server.Close()
	})
	return a
}

func (a *fakeAppServer) serve(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.dials++
	refuse, version := a.refuse, a.version
	a.mu.Unlock()
	if refuse != 0 {
		w.WriteHeader(refuse)
		return
	}
	deviceOnce, err := wire.B64.DecodeString(r.Header.Get("X-Device-Key"))
	if err != nil || r.Header.Get("Sec-WebSocket-Key") == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	once, _ := ecdh.X25519().GenerateKey(rand.Reader)
	keys, err := seal.ServerSocket(a.key, once, a.device, deviceOnce, "dev_test")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + ws.Magic))
	raw, rw, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\nX-ViewScale-Key: %s\r\n\r\n",
		base64.StdEncoding.EncodeToString(sum[:]), wire.B64.EncodeToString(once.PublicKey().Bytes()))
	rw.Flush()
	c := &serverConn{conn: raw, reader: rw.Reader, keys: keys}
	// The Device's first message is what it is, and proves it.
	if opcode, payload, err := c.read(); err != nil || opcode != ws.OpText || !strings.Contains(string(payload), `"device.hello"`) {
		raw.Close()
		return
	}
	if version != "" {
		c.notify("release.set", wire.ReleaseSetParams{Version: version, SHA256: strings.Repeat("ab", 32)})
	}
	a.mu.Lock()
	a.conns = append(a.conns, c)
	a.mu.Unlock()
	a.opened <- c
	for {
		opcode, payload, err := c.read()
		if err != nil {
			raw.Close()
			return
		}
		if opcode == ws.OpBinary && a.frames != nil {
			a.frames <- payload
			continue
		}
		if opcode != ws.OpText || string(payload) == "ping" {
			continue
		}
		var m said
		if json.Unmarshal(payload, &m) != nil {
			continue
		}
		if m.Method == "" {
			m.Method = "answer"
		}
		a.mu.Lock()
		a.said = append(a.said, m)
		a.mu.Unlock()
		a.heard <- m
	}
}

// url is where the Device dials.
func (a *fakeAppServer) url() string { return a.server.URL }

func (a *fakeAppServer) refuseWith(status int) {
	a.mu.Lock()
	a.refuse = status
	a.mu.Unlock()
}

func (a *fakeAppServer) dialled() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.dials
}

// methods is every method the Device has said, in order.
func (a *fakeAppServer) methods() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]string, 0, len(a.said))
	for _, m := range a.said {
		out = append(out, m.Method)
	}
	return out
}

// connection is the next socket the Device opens.
func (a *fakeAppServer) connection(t *testing.T) *serverConn {
	t.Helper()
	select {
	case c := <-a.opened:
		return c
	case <-time.After(10 * time.Second):
		t.Fatal("the Device never connected")
	}
	return nil
}

// next is the next message the Device says with this method, skipping others.
func (a *fakeAppServer) next(t *testing.T, method string) said {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case m := <-a.heard:
			if m.Method == method {
				return m
			}
		case <-deadline:
			t.Fatalf("the Device never said %s; it said %v", method, a.methods())
		}
	}
}

// serverConn is the app server's end of one socket.
type serverConn struct {
	conn   net.Conn
	reader *bufio.Reader
	wmu    sync.Mutex
	// keys seal what it writes and open what it reads; last is the last
	// message it sealed, as it went on the wire.
	keys *seal.Socket
	mu   sync.Mutex
	last []byte
}

func (c *serverConn) read() (int, []byte, error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(c.reader, head); err != nil {
		return 0, nil, err
	}
	opcode := int(head[0] & 0x0f)
	masked := head[1]&0x80 != 0
	length := uint64(head[1] & 0x7f)
	switch length {
	case 126:
		ext := make([]byte, 2)
		if _, err := io.ReadFull(c.reader, ext); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext))
	case 127:
		ext := make([]byte, 8)
		if _, err := io.ReadFull(c.reader, ext); err != nil {
			return 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext)
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(c.reader, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(c.reader, payload); err != nil {
		return 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	if opcode == ws.OpClose {
		return 0, nil, errors.New("closed")
	}
	if opcode == ws.OpText || opcode == ws.OpBinary {
		plain, err := c.keys.Open(byte(opcode), payload)
		return opcode, plain, err
	}
	return opcode, payload, nil
}

// write sends payload, sealed when it is a message.
func (c *serverConn) write(opcode int, payload []byte) error {
	if opcode == ws.OpText || opcode == ws.OpBinary {
		c.wmu.Lock()
		payload = c.keys.Seal(byte(opcode), payload)
		c.wmu.Unlock()
		c.mu.Lock()
		c.last = payload
		c.mu.Unlock()
	}
	return c.writeRaw(opcode, payload)
}

// writeRaw sends payload as it is.
func (c *serverConn) writeRaw(opcode int, payload []byte) error {
	header := []byte{byte(0x80 | opcode)}
	switch n := len(payload); {
	case n < 126:
		header = append(header, byte(n))
	case n < 1<<16:
		header = append(header, 126, byte(n>>8), byte(n))
	default:
		header = append(header, 127)
		header = binary.BigEndian.AppendUint64(header, uint64(n))
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.conn.Write(append(header, payload...))
	return err
}

// notify tells the Device something it does not answer.
func (c *serverConn) notify(method string, params any) {
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	c.write(ws.OpText, raw)
}

// request asks the Device something, as the app server asks a request.
func (c *serverConn) request(id int, method string, params any) {
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	c.write(ws.OpText, raw)
}

// closeWith closes the socket with a code, as the app server does.
func (c *serverConn) closeWith(code int) {
	c.write(ws.OpClose, binary.BigEndian.AppendUint16(nil, uint16(code)))
	c.conn.Close()
}

// ---- the computer's service manager ----

// fakeServices notes what a Device asks of the service manager, and whether
// its key was still on disk when it asked.
type fakeServices struct {
	keys store.Folder

	mu    sync.Mutex
	asked []string
	// keyHeld is whether credentials were on disk at each ask, in order.
	keyHeld []bool
	// elevated is what Elevated answers; updated is a new build found.
	elevated error
	updated  bool
}

func (s *fakeServices) note(what string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, what)
	s.keyHeld = append(s.keyHeld, s.keys.Installed())
}

func (s *fakeServices) calls() ([]string, []bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked), slices.Clone(s.keyHeld)
}

func (s *fakeServices) Uninstall() error   { s.note("Uninstall"); return nil }
func (s *fakeServices) UninstallSelf()     { s.note("UninstallSelf") }
func (s *fakeServices) KeepService() error { s.note("KeepService"); return nil }
func (s *fakeServices) Restart() int       { s.note("Restart"); return 3 }
func (s *fakeServices) UpdateTo(_, version, _ string) bool {
	s.note("UpdateTo " + version)
	return s.updated
}
func (s *fakeServices) Elevate(_, _, _, adopt string) error {
	s.note("Elevate")
	os.Remove(adopt)
	return nil
}
func (s *fakeServices) Elevated(adopt, _ string) error {
	s.note("Elevated")
	os.Remove(adopt)
	return s.elevated
}

// ---- a daemon to run ----

// quietUI is a person at the computer who never answers.
type quietUI struct{}

func (quietUI) Ask(_ wire.Question, wait time.Duration, gone <-chan struct{}) (wire.Choice, string) {
	select {
	case <-time.After(wait):
	case <-gone:
	}
	return wire.ChoiceNone, ""
}
func (quietUI) Status(string) {}
func (quietUI) Log(string)    {}

// running is one daemon run by a test, and the code it ended with.
type running struct {
	keys     store.Folder
	services *fakeServices
	done     chan struct{}
	code     int
	// stop ends it as an interrupt does.
	stop func()
}

// runDaemon runs a Device against the app server: installed for the computer
// with its key on disk, or a temporary session holding nothing. ending is
// what it is told to say when it stops.
func runDaemon(t *testing.T, a *fakeAppServer, mode device.Mode) *running {
	t.Helper()
	return runDaemonWith(t, a, mode, func(*fakeServices) {})
}

// runDaemonWith is runDaemon with its service manager set up first.
func runDaemonWith(t *testing.T, a *fakeAppServer, mode device.Mode, set func(*fakeServices)) *running {
	t.Helper()
	return runDaemonHolding(t, a, mode, set, a.public)
}

// runDaemonHolding is runDaemonWith on a Device that holds serverKey, the app
// server's public key, as one that joined does.
func runDaemonHolding(t *testing.T, a *fakeAppServer, mode device.Mode, set func(*fakeServices), serverKey string) *running {
	t.Helper()
	dir := t.TempDir()
	keys := store.Folder{Dir: dir}
	if mode == device.Temporary {
		keys = store.Folder{Logs: dir}
	} else if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"device_id":"dev_test"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	seed := make([]byte, 32)
	ctx, stop := context.WithCancel(context.Background())
	r := &running{keys: keys, services: &fakeServices{keys: keys}, done: make(chan struct{}), stop: stop}
	set(r.services)
	t.Cleanup(func() {
		stop()
		select {
		case <-r.done:
		case <-time.After(10 * time.Second):
		}
	})
	go func() {
		defer close(r.done)
		r.code = device.RunDaemon(device.Config{
			Version: "test", Keys: keys, Held: &store.Config{DeviceID: "dev_test", ServerPublicKey: serverKey}, Seed: seed,
			AppServer: a.url(), Mode: mode,
			UI: quietUI{}, Services: r.services, Context: ctx,
		})
	}()
	return r
}

// end waits for the daemon to end, and answers the code it ended with.
func (r *running) end(t *testing.T) int {
	t.Helper()
	select {
	case <-r.done:
		return r.code
	case <-time.After(15 * time.Second):
		t.Fatal("the daemon did not end")
	}
	return -1
}

// stillRunning fails if the daemon ended within d.
func (r *running) stillRunning(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case <-r.done:
		t.Fatalf("the daemon ended (%d)", r.code)
	case <-time.After(d):
	}
}
