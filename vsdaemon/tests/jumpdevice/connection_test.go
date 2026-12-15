package jumpdevice_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/jumpdevice"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"golang.org/x/crypto/ssh"
)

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
// of its own, new each time. It answers its port.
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

// trusted is target with its host's key trusted: the key a first Open was
// refused for, kept in a folder of the test's own.
func trusted(t *testing.T, target jumpdevice.Target) jumpdevice.Target {
	t.Helper()
	if target.Pin == "" {
		target.Pin = filepath.Join(t.TempDir(), jumpdevice.HostKeyFile)
	}
	_, err := jumpdevice.Open(target, func([]byte) {}, func(error) {})
	var c *wire.CodedError
	if !errors.As(err, &c) || c.Code != wire.CodeHostKeyNew || c.Data["received"] == "" {
		t.Fatalf("a host key nobody trusted answered %v", err)
	}
	target.HostKey = c.Data["received"]
	return target
}

func TestSSHSignsInAndCarries(t *testing.T) {
	port := sshServer(t, "right")
	target := trusted(t, jumpdevice.Target{Protocol: "ssh", Address: "127.0.0.1", Port: port, User: "u", Password: "wrong"})
	if _, err := jumpdevice.Open(target, func([]byte) {}, func(error) {}); err == nil || err.Error() != "SSH refused: authentication failed." {
		t.Fatalf("a wrong password answered %v", err)
	}
	target.Password = "right"
	var out collected
	s, err := jumpdevice.Open(target, out.add, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Write([]byte("hello"))
	out.wait(t, "echo:hello")
	s.Resize(120, 40)
}

// A host key is taken only once somebody trusted it, and kept: the next
// sign-in needs no trust. Another key at the same address and port is
// refused, naming both; one kept for another port is no key at all.
func TestSSHPinsHostKey(t *testing.T) {
	target := trusted(t, jumpdevice.Target{Protocol: "ssh", Address: "127.0.0.1", Port: sshServer(t, "p"), User: "u", Password: "p"})
	first := target.HostKey
	for range 2 {
		s, err := jumpdevice.Open(target, func([]byte) {}, func(error) {})
		if err != nil {
			t.Fatalf("a trusted host key was refused: %v", err)
		}
		s.Close()
		target.HostKey = ""
	}
	// Another host behind the same address and port: the kept key is moved
	// to its port, as a host whose key changed would be.
	other := sshServer(t, "p")
	var kept map[string]any
	raw, _ := os.ReadFile(target.Pin)
	json.Unmarshal(raw, &kept)
	kept["port"] = other
	raw, _ = json.Marshal(kept)
	os.WriteFile(target.Pin, raw, 0o600)
	target.Port = other
	_, err := jumpdevice.Open(target, func([]byte) {}, func(error) {})
	var c *wire.CodedError
	if !errors.As(err, &c) || c.Code != wire.CodeHostKeyChanged || c.Data["saved"] != first || c.Data["received"] == first {
		t.Fatalf("a changed host key answered %v", err)
	}
	if !strings.HasPrefix(err.Error(), "SSH host key changed: ssh-ed25519 SHA256:") {
		t.Fatalf("a changed host key said %q", err)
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

// Only a port that does not answer is the Target not responding. A sign-in
// the host turns down says so, and anything else after the port answered says
// what SSH said.
func TestSSHSaysWhatFailed(t *testing.T) {
	target := trusted(t, jumpdevice.Target{Protocol: "ssh", Address: "127.0.0.1", Port: sshServer(t, "p"), User: "u", Password: "wrong"})
	if _, err := jumpdevice.Open(target, func([]byte) {}, func(error) {}); wire.CodeOf(err) != "sign_in_refused" || err.Error() != "SSH refused: authentication failed." {
		t.Fatalf("a wrong password answered %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	target.Port = port
	if _, err := jumpdevice.Open(target, func([]byte) {}, func(error) {}); wire.CodeOf(err) != "did_not_answer" {
		t.Fatalf("a closed port answered %v", err)
	}
	// A port that answers and hangs up, speaking no SSH.
	listener, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	target.Port = listener.Addr().(*net.TCPAddr).Port
	if _, err := jumpdevice.Open(target, func([]byte) {}, func(error) {}); err == nil || !strings.HasPrefix(err.Error(), "SSH connection failed: ") {
		t.Fatalf("a port that hung up answered %v", err)
	}
}
