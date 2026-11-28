package jumpdevice_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/jumpdevice"
	"golang.org/x/crypto/ssh"
)

// carrying is the Jump Devices kept in dir, carrying ids: what an SSH login
// keeps its host key in.
func carrying(dir string, ids ...string) *jumpdevice.List {
	r := jumpdevice.NewList(dir, func() bool { return false }, func(wire.JumpDevicesStateParams) {})
	var held []wire.JumpDevice
	for _, id := range ids {
		held = append(held, wire.JumpDevice{ID: id, Protocol: "ssh", Address: "127.0.0.1", Port: 22})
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
	target := jumpdevice.Target{ID: "mch_a", Protocol: "ssh", Address: "127.0.0.1", Port: port, User: "u", Password: "wrong"}
	if _, err := jumpdevice.Open(target, keys, func([]byte) {}, func(error) {}); err == nil || err.Error() != "SSH refused: authentication failed." {
		t.Fatalf("a wrong password answered %v", err)
	}
	target.Password = "right"
	var out collected
	s, err := jumpdevice.Open(target, keys, out.add, func(error) {})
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
	first := jumpdevice.Target{ID: "mch_b", Protocol: "ssh", Address: "127.0.0.1", Port: sshServer(t, "p"), User: "u", Password: "p"}
	s, err := jumpdevice.Open(first, keys, func([]byte) {}, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	// Same Device, another key: read back from its config.json, so it
	// outlasts a restart.
	second := first
	second.Port = sshServer(t, "p")
	if _, err := jumpdevice.Open(second, jumpdevice.NewList(dir, func() bool { return false }, func(wire.JumpDevicesStateParams) {}), func([]byte) {}, func(error) {}); wire.CodeOf(err) != wire.CodeOf(wire.ErrHostKeyChanged) {
		t.Fatalf("a changed key answered %v", err)
	}
}

func TestAnswers(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if !jumpdevice.Answers("127.0.0.1", port) {
		t.Error("an open port did not answer")
	}
	listener.Close()
	if jumpdevice.Answers("127.0.0.1", port) {
		t.Error("a closed port answered: " + strconv.Itoa(port))
	}
}

// A host key is pinned for the host at an address: the same address keeps
// it, and a Jump Device pointed at another address or port pins the next.
func TestHostKeyFollowsTheAddress(t *testing.T) {
	r := carrying(t.TempDir(), "mch_c")
	if got := r.Pin("mch_c", "first"); got != "first" {
		t.Fatalf("pinned %q", got)
	}
	r.Set([]wire.JumpDevice{{ID: "mch_c", Protocol: "ssh", Address: "127.0.0.1", Port: 22, Name: "renamed"}}, true)
	if got := r.Pin("mch_c", "second"); got != "first" {
		t.Fatalf("the same address pinned %q", got)
	}
	r.Set([]wire.JumpDevice{{ID: "mch_c", Protocol: "ssh", Address: "10.0.0.9", Port: 22}}, true)
	if got := r.Pin("mch_c", "second"); got != "second" {
		t.Fatalf("another address kept %q", got)
	}
}
