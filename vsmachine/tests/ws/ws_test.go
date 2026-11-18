package ws_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A Device takes any certificate: an app server on a self-signed one answers
// its socket and its HTTP clients both.
func TestAnyCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Sec-WebSocket-Key") == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + ws.Magic))
		conn, out, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		fmt.Fprintf(out, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(sum[:]))
		out.Flush()
	}))
	defer server.Close()

	response, err := (&http.Client{Timeout: 5 * time.Second, Transport: ws.AnyCertificateTransport}).Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := ws.Dial(ctx, "wss"+strings.TrimPrefix(server.URL, "https"), http.Header{})
	if err != nil {
		t.Fatal(err)
	}
	conn.Conn.Close()
}

// Close does not wait for good behind a write the other end never takes: it
// gives up on the close frame, drops the socket, and the stuck write ends too.
func TestCloseBehindStuckWrite(t *testing.T) {
	near, far := net.Pipe()
	defer far.Close()
	c := &ws.Conn{Conn: near}
	wrote := make(chan error, 1)
	go func() { wrote <- c.WriteMessage(ws.OpBinary, make([]byte, 1<<20)) }()
	time.Sleep(100 * time.Millisecond)

	closed := make(chan struct{})
	go func() { c.Close(1000, "closed"); close(closed) }()
	select {
	case <-closed:
	case <-time.After(ws.CloseWait + 2*time.Second):
		t.Fatal("Close is still waiting behind the stuck write")
	}
	select {
	case <-wrote:
	case <-time.After(time.Second):
		t.Fatal("the stuck write did not end with the socket")
	}
}
