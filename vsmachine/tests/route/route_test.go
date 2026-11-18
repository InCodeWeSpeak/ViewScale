package route_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/route"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/routes"
	"golang.org/x/crypto/ssh"
)

// carrying is the Appliances kept in dir, carrying ids: what an SSH login
// keeps its host key in.
func carrying(dir string, ids ...string) *routes.Routes {
	r := routes.New(dir, func() bool { return false }, func(wire.RoutedStateParams) {})
	var held []wire.RoutedDevice
	for _, id := range ids {
		held = append(held, wire.RoutedDevice{ID: id, Protocol: "ssh", Address: "127.0.0.1", Port: 22})
	}
	r.Set(held, true)
	return r
}

// collected is what a session handed back, waited on.
type collected struct {
	mu  sync.Mutex
	got []byte
}

func (c *collected) add(b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, b...)
}

func (c *collected) wait(t *testing.T, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		c.mu.Lock()
		has := bytes.Contains(c.got, []byte(want))
		c.mu.Unlock()
		if has {
			return
		}
	}
	t.Fatalf("never said %q, said %q", want, c.got)
}

// sshServer answers one password and echoes what it is sent, under a host key
// of its own. It answers its port.
func sshServer(t *testing.T, password string) int {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if string(p) != password {
			return nil, net.ErrClosed
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveSSH(conn, config)
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}

func serveSSH(conn net.Conn, config *ssh.ServerConfig) {
	_, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	for opening := range channels {
		channel, asked, err := opening.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range asked {
				r.Reply(r.Type == "pty-req" || r.Type == "shell" || r.Type == "window-change", nil)
			}
		}()
		go func() {
			buffer := make([]byte, 1024)
			for {
				n, err := channel.Read(buffer)
				if err != nil {
					return
				}
				channel.Write(append([]byte("echo:"), buffer[:n]...))
			}
		}()
	}
}

func TestSSHSignsInAndCarries(t *testing.T) {
	port := sshServer(t, "right")
	keys := carrying(t.TempDir(), "mch_a")
	target := route.Target{ID: "mch_a", Protocol: "ssh", Address: "127.0.0.1", Port: port, User: "u", Password: "wrong"}
	if _, err := route.Open(target, keys, func([]byte) {}, func(error) {}); err == nil || err.Error() != "SSH refused: authentication failed." {
		t.Fatalf("a wrong password answered %v", err)
	}
	target.Password = "right"
	var out collected
	s, err := route.Open(target, keys, out.add, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Write([]byte("hello"))
	out.wait(t, "echo:hello")
	s.Resize(120, 40)
}

func TestSSHRefusesAChangedHostKey(t *testing.T) {
	dir := t.TempDir()
	keys := carrying(dir, "mch_b")
	first := route.Target{ID: "mch_b", Protocol: "ssh", Address: "127.0.0.1", Port: sshServer(t, "p"), User: "u", Password: "p"}
	s, err := route.Open(first, keys, func([]byte) {}, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	// Same Device, another key: read back from its config.json, so it
	// outlasts a restart.
	second := first
	second.Port = sshServer(t, "p")
	if _, err := route.Open(second, routes.New(dir, func() bool { return false }, func(wire.RoutedStateParams) {}), func([]byte) {}, func(error) {}); wire.CodeOf(err) != wire.CodeOf(wire.ErrHostKeyChanged) {
		t.Fatalf("a changed key answered %v", err)
	}
}

func TestAnswers(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if !route.Answers("127.0.0.1", port) {
		t.Error("an open port did not answer")
	}
	listener.Close()
	if route.Answers("127.0.0.1", port) {
		t.Error("a closed port answered: " + strconv.Itoa(port))
	}
}
