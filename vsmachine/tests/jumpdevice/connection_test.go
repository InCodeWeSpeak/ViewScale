package jumpdevice_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"net"
	"strconv"
	"strings"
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
	return sshServerHolding(t, password, edSigner(t))
}

func edSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

// sshServerHolding is sshServer with these host keys.
func sshServerHolding(t *testing.T, password string, signers ...ssh.Signer) int {
	t.Helper()
	config := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if string(p) != password {
			return nil, net.ErrClosed
		}
		return nil, nil
	}}
	for _, signer := range signers {
		config.AddHostKey(signer)
	}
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
	again := jumpdevice.NewList(dir, func() bool { return false }, func(wire.JumpDevicesStateParams) {})
	_, err = jumpdevice.Open(second, again, func([]byte) {}, func(error) {})
	if wire.CodeOf(err) != wire.CodeHostKeyChanged {
		t.Fatalf("a changed key answered %v", err)
	}
	// The refusal names the key shown, which is trusted only by that name.
	shown := strings.TrimSuffix(strings.TrimPrefix(err.Error(), "SSH host key changed: "), ".")
	if !strings.HasPrefix(shown, "SHA256:") {
		t.Fatalf("the refusal named %q", err)
	}
	second.Trust = "SHA256:another"
	if _, err := jumpdevice.Open(second, again, func([]byte) {}, func(error) {}); wire.CodeOf(err) != wire.CodeHostKeyChanged {
		t.Fatalf("another fingerprint trusted: %v", err)
	}
	second.Trust = shown
	s, err = jumpdevice.Open(second, again, func([]byte) {}, func(error) {})
	if err != nil {
		t.Fatalf("the key trusted was refused: %v", err)
	}
	s.Close()
	if _, held := again.Pinned("mch_b"); held != shown {
		t.Fatalf("held %q after trusting %q", held, shown)
	}
	// Trusted, it is the one held: the first key is now the changed one.
	if _, err := jumpdevice.Open(first, again, func([]byte) {}, func(error) {}); wire.CodeOf(err) != wire.CodeHostKeyChanged {
		t.Fatalf("the key replaced answered %v", err)
	}
}

// A host holding keys of several types shows the type held, so the key it
// shows is the same each time.
func TestSSHAsksForTheKeyTypeHeld(t *testing.T) {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaSigner, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	ed := edSigner(t)
	keys := carrying(t.TempDir(), "mch_t")
	keys.Pin("mch_t", ed.PublicKey().Type(), ssh.FingerprintSHA256(ed.PublicKey()))
	target := jumpdevice.Target{ID: "mch_t", Protocol: "ssh", Address: "127.0.0.1", Port: sshServerHolding(t, "p", rsaSigner, ed), User: "u", Password: "p"}
	s, err := jumpdevice.Open(target, keys, func([]byte) {}, func(error) {})
	if err != nil {
		t.Fatalf("the type held was not asked for: %v", err)
	}
	s.Close()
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
	r.Pin("mch_c", "ssh-ed25519", "first")
	r.Set([]wire.JumpDevice{{ID: "mch_c", Protocol: "ssh", Address: "127.0.0.1", Port: 22, Name: "renamed"}}, true)
	if keyType, got := r.Pinned("mch_c"); got != "first" || keyType != "ssh-ed25519" {
		t.Fatalf("the same address held %q %q", keyType, got)
	}
	r.Set([]wire.JumpDevice{{ID: "mch_c", Protocol: "ssh", Address: "10.0.0.9", Port: 22}}, true)
	if keyType, got := r.Pinned("mch_c"); got != "" || keyType != "" {
		t.Fatalf("another address kept %q %q", keyType, got)
	}
}

// Only a port that does not answer is the Target not responding. A sign-in
// the host turns down says so, and anything else after the port answered says
// what SSH said.
func TestSSHSaysWhatFailed(t *testing.T) {
	keys := carrying(t.TempDir(), "mch_e")
	target := jumpdevice.Target{ID: "mch_e", Protocol: "ssh", Address: "127.0.0.1", Port: sshServer(t, "p"), User: "u", Password: "wrong"}
	if _, err := jumpdevice.Open(target, keys, func([]byte) {}, func(error) {}); wire.CodeOf(err) != "sign_in_refused" || err.Error() != "SSH refused: authentication failed." {
		t.Fatalf("a wrong password answered %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	target.Port = port
	if _, err := jumpdevice.Open(target, keys, func([]byte) {}, func(error) {}); wire.CodeOf(err) != "did_not_answer" {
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
	if _, err := jumpdevice.Open(target, keys, func([]byte) {}, func(error) {}); err == nil || !strings.HasPrefix(err.Error(), "SSH connection failed: ") {
		t.Fatalf("a port that hung up answered %v", err)
	}
}
