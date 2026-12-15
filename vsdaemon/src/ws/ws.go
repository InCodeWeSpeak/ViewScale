// Package ws is a WebSocket client: RFC 6455, the client half only.
package ws

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Opcodes, as they travel.
const (
	OpText   = 1
	OpBinary = 2
	OpClose  = 8
	OpPing   = 9
	OpPong   = 10
)

// MaxMessage is the largest message that will be reassembled, and the
// largest anything sends: one message, either way, anywhere, is 8 MiB at most.
const MaxMessage = 8 << 20

const Magic = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// Connecting and the upgrade together get this long. An app server that accepts
// the connection and then says nothing is not a connection.
const handshakeLimit = 30 * time.Second

// AnyCertificate is the TLS of every connection a Device makes to an app
// server, and it verifies nothing. This is deliberate: the owner chose not to
// verify, so an app server on a self-signed certificate, or one whose
// certificate changes, takes a Device with nothing to install or trust. What
// tells the app server apart from anything standing in for it on the network
// path is its key instead: the Device's socket is sealed with keys only the
// app server and the Device can work out (seal/socket.go), and an update is
// taken only with the hash said on it. A Device that joins through a
// stand-in learns the stand-in's key; the join is the one moment the network
// path is trusted.
var AnyCertificate = &tls.Config{InsecureSkipVerify: true}

// AnyCertificateTransport is the transport of every HTTP client a Device
// has: joining, the update and its downloads.
var AnyCertificateTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	// A copy: the transport adds "h2" to its config's ALPN the first time it is
	// used, and on the shared one that made every later WebSocket dial offer
	// HTTP/2 too, which a proxy such as Cloudflare then picks.
	t.TLSClientConfig = AnyCertificate.Clone()
	return t
}()

// CloseError is what ReadMessage returns when the peer closed the socket.
type CloseError struct {
	Code   int
	Reason string
}

func (e *CloseError) Error() string {
	return fmt.Sprintf("websocket closed: %d %s", e.Code, e.Reason)
}

// Conn is one open socket. Writes are serialised; reads are not.
type Conn struct {
	Conn net.Conn
	br   *bufio.Reader
	wmu  sync.Mutex
	once sync.Once
	// How long a read waits for the next frame before the socket counts as
	// gone; zero waits for good.
	idle time.Duration
}

// LimitSendBuffer keeps what the kernel holds for this socket to n bytes, so a
// sender that waits for room on it waits behind little.
func (c *Conn) LimitSendBuffer(n int) {
	conn := c.Conn
	if t, ok := conn.(*tls.Conn); ok {
		conn = t.NetConn()
	}
	if t, ok := conn.(*net.TCPConn); ok {
		t.SetWriteBuffer(n)
	}
}

// ReadWithin ends a read that hears nothing, not even a pong, for this long.
// A link that dies without a word otherwise reads as open until the kernel
// gives up on it, which can be a quarter of an hour.
func (c *Conn) ReadWithin(d time.Duration) { c.idle = d }

// Dial opens one.
func Dial(ctx context.Context, rawURL string, header http.Header) (*Conn, *http.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, err
	}
	secure := u.Scheme == "wss" || u.Scheme == "https"
	port := u.Port()
	if port == "" {
		if secure {
			port = "443"
		} else {
			port = "80"
		}
	}
	address := net.JoinHostPort(u.Hostname(), port)

	var conn net.Conn
	dialer := &net.Dialer{Timeout: handshakeLimit}
	if secure {
		config := AnyCertificate.Clone()
		config.ServerName = u.Hostname()
		// The upgrade below is HTTP/1.1, so that is the only protocol offered.
		config.NextProtos = []string{"http/1.1"}
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: config}).DialContext(ctx, "tcp", address)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return nil, nil, err
	}
	conn.SetDeadline(time.Now().Add(handshakeLimit))

	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		conn.Close()
		return nil, nil, err
	}
	key := base64.StdEncoding.EncodeToString(nonce)

	path := u.RequestURI()
	request := &strings.Builder{}
	fmt.Fprintf(request, "GET %s HTTP/1.1\r\nHost: %s\r\n", path, u.Host)
	request.WriteString("Upgrade: websocket\r\nConnection: Upgrade\r\n")
	fmt.Fprintf(request, "Sec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n", key)
	for name, values := range header {
		for _, value := range values {
			fmt.Fprintf(request, "%s: %s\r\n", name, value)
		}
	}
	request.WriteString("\r\n")
	if _, err := conn.Write([]byte(request.String())); err != nil {
		conn.Close()
		return nil, nil, err
	}

	br := bufio.NewReader(conn)
	response, err := http.ReadResponse(br, &http.Request{Method: "GET", URL: u})
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
		response.Body.Close()
		conn.Close()
		response.Body = io.NopCloser(strings.NewReader(string(body)))
		return nil, response, fmt.Errorf("websocket upgrade refused: %s", response.Status)
	}
	sum := sha1.Sum([]byte(key + Magic))
	if response.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(sum[:]) {
		conn.Close()
		return nil, response, errors.New("websocket accept key does not match")
	}
	conn.SetDeadline(time.Time{})
	return &Conn{Conn: conn, br: br}, response, nil
}

// ReadMessage returns one whole message, reassembling fragments and answering
// pings on the way.
func (c *Conn) ReadMessage() (int, []byte, error) {
	var message []byte
	messageOp := 0
	for {
		final, opcode, payload, err := c.readFrame()
		if err != nil {
			return 0, nil, err
		}
		switch opcode {
		case OpPing:
			if err := c.WriteMessage(OpPong, payload); err != nil {
				return 0, nil, err
			}
			continue
		case OpPong:
			continue
		case OpClose:
			code, reason := 1005, ""
			if len(payload) >= 2 {
				code = int(binary.BigEndian.Uint16(payload[:2]))
				reason = string(payload[2:])
			}
			c.Close(1000, "")
			return 0, nil, &CloseError{Code: code, Reason: reason}
		case 0:
			if messageOp == 0 {
				return 0, nil, errors.New("continuation with nothing to continue")
			}
		case OpText, OpBinary:
			if messageOp != 0 {
				return 0, nil, errors.New("a new message inside a fragmented one")
			}
			messageOp = opcode
		default:
			return 0, nil, fmt.Errorf("opcode %d is not one of these", opcode)
		}
		if len(message)+len(payload) > MaxMessage {
			return 0, nil, errors.New("message larger than this will read")
		}
		message = append(message, payload...)
		if final {
			return messageOp, message, nil
		}
	}
}

func (c *Conn) readFrame() (bool, int, []byte, error) {
	if c.idle > 0 {
		c.Conn.SetReadDeadline(time.Now().Add(c.idle))
	}
	head := make([]byte, 2)
	if _, err := io.ReadFull(c.br, head); err != nil {
		return false, 0, nil, err
	}
	final := head[0]&0x80 != 0
	opcode := int(head[0] & 0x0f)
	masked := head[1]&0x80 != 0
	length := uint64(head[1] & 0x7f)
	switch length {
	case 126:
		extended := make([]byte, 2)
		if _, err := io.ReadFull(c.br, extended); err != nil {
			return false, 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(extended))
	case 127:
		extended := make([]byte, 8)
		if _, err := io.ReadFull(c.br, extended); err != nil {
			return false, 0, nil, err
		}
		length = binary.BigEndian.Uint64(extended)
	}
	if length > MaxMessage {
		return false, 0, nil, errors.New("frame larger than this will read")
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(c.br, mask[:]); err != nil {
			return false, 0, nil, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(c.br, payload); err != nil {
		return false, 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return final, opcode, payload, nil
}

// WriteMessage sends one whole message, masked as a client must.
func (c *Conn) WriteMessage(opcode int, payload []byte) error {
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	header := make([]byte, 0, 14)
	header = append(header, byte(0x80|opcode))
	switch length := len(payload); {
	case length < 126:
		header = append(header, byte(0x80|length))
	case length < 1<<16:
		header = append(header, 0x80|126, byte(length>>8), byte(length))
	default:
		header = append(header, 0x80|127)
		header = binary.BigEndian.AppendUint64(header, uint64(length))
	}
	header = append(header, mask[:]...)
	body := make([]byte, len(payload))
	for i := range payload {
		body[i] = payload[i] ^ mask[i%4]
	}

	c.wmu.Lock()
	defer c.wmu.Unlock()
	if _, err := c.Conn.Write(append(header, body...)); err != nil {
		return err
	}
	return nil
}

// Close sends a close frame with the code and reason, then drops the socket.
// The frame waits its turn behind a write in progress for CloseWait at most: a
// write stuck on a dead network would otherwise hold it, and the socket, for
// good. Dropping the socket ends that write too.
func (c *Conn) Close(code int, reason string) error {
	var err error
	c.once.Do(func() {
		payload := binary.BigEndian.AppendUint16(nil, uint16(code))
		sent := make(chan struct{})
		go func() {
			c.WriteMessage(OpClose, append(payload, reason...))
			close(sent)
		}()
		select {
		case <-sent:
		case <-time.After(CloseWait):
		}
		err = c.Conn.Close()
	})
	return err
}

// How long Close waits to send its close frame.
const CloseWait = 2 * time.Second
