package common

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// RedirectHTTP is a listener for the HTTPS port where a connection that opens
// with plain HTTP, such as an address typed as http://, is answered with a
// redirect to the same address over HTTPS instead of Go's 400. A TLS
// connection opens with a handshake record, 0x16; anything else is read as an
// HTTP request.
type RedirectHTTP struct{ net.Listener }

// Accept is the next connection, checked on its first read.
func (l RedirectHTTP) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &firstRead{Conn: c}, nil
}

type firstRead struct {
	net.Conn
	checked bool
}

func (c *firstRead) Read(p []byte) (int, error) {
	if c.checked {
		return c.Conn.Read(p)
	}
	c.checked = true
	n, err := c.Conn.Read(p)
	if n == 0 || p[0] == 0x16 {
		return n, err
	}
	c.redirect(bytes.Clone(p[:n]))
	return 0, io.EOF
}

// redirect answers the plain request that began with first, and closes.
func (c *firstRead) redirect(first []byte) {
	defer c.Conn.Close()
	c.Conn.SetDeadline(time.Now().Add(5 * time.Second))
	r, err := http.ReadRequest(bufio.NewReader(io.MultiReader(bytes.NewReader(first), c.Conn)))
	if err != nil || r.Host == "" || strings.ContainsAny(r.Host, "\r\n /\\@") {
		return
	}
	fmt.Fprintf(c.Conn, "HTTP/1.1 308 Permanent Redirect\r\nLocation: https://%s%s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
		r.Host, r.URL.RequestURI())
}
