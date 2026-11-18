// Package route is a Device reaching something on its network for somebody
// else: a connection to one Appliance, carrying a terminal's bytes each way.
// It knows nothing of channels or Policies; the Device decides whether it runs.
package route

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// dialWait is how long a port is given to answer.
const dialWait = 5 * time.Second

// Target is where a connection goes and who it signs in as. A password and a
// key arrive with the connection and are never kept.
type Target struct {
	// Key identifies it for its host key: the Appliance's id.
	ID       string
	Protocol string
	Address  string
	Port     int
	User     string
	Password string
	Key      string
	Cols     int
	Rows     int
	// Profile is where a page keeps its profile, its sign-ins in it, from one
	// opening to the next.
	Profile string
}

// Session is one open connection.
type Session interface {
	// Write sends what was typed.
	Write(b []byte) error
	// Resize says the terminal's new size.
	Resize(cols, rows int)
	// Close ends it.
	Close()
}

// Open connects to t. What comes back is handed to out, and closed is called
// once with why, when it ends by any means but Close.
func Open(t Target, keys *HostKeys, out func([]byte), closed func(error)) (Session, error) {
	switch t.Protocol {
	case "ssh":
		return openSSH(t, keys, out, closed)
	case "web":
		return openWeb(t, out, closed)
	}
	return nil, wire.Unknown("not_supported", "protocol", t.Protocol)
}

// Answers is whether something listens at address and port.
func Answers(address string, port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(address, strconv.Itoa(port)), dialWait)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// HostKeys is the key each SSH target showed first. A target showing another
// is refused, since that is what somebody in the middle looks like. Beside the
// credentials, so it lasts; a temporary session has no directory and holds
// them as long as it runs.
type HostKeys struct {
	mu   sync.Mutex
	path string
	seen map[string]string
}

// OpenHostKeys reads what dir holds.
func OpenHostKeys(dir string) *HostKeys {
	k := &HostKeys{seen: map[string]string{}}
	if dir == "" {
		return k
	}
	k.path = filepath.Join(dir, "routed_hosts.json")
	if b, err := os.ReadFile(k.path); err == nil {
		json.Unmarshal(b, &k.seen)
	}
	return k
}

func (k *HostKeys) check(id string, key ssh.PublicKey) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	print := ssh.FingerprintSHA256(key)
	if had, ok := k.seen[id]; ok {
		if had != print {
			return wire.ErrHostKeyChanged
		}
		return nil
	}
	k.seen[id] = print
	if k.path != "" {
		if b, err := json.Marshal(k.seen); err == nil {
			os.WriteFile(k.path, b, 0o600)
		}
	}
	return nil
}

// errPipes is an SSH session whose pipes would not open.
var errPipes = wire.PeerRefused(wire.CodeFailed, "SSH", "session request denied")

type sshSession struct {
	client  *ssh.Client
	session *ssh.Session
	in      interface{ Write([]byte) (int, error) }
	once    sync.Once
}

func openSSH(t Target, keys *HostKeys, out func([]byte), closed func(error)) (Session, error) {
	var auth []ssh.AuthMethod
	if t.Key != "" {
		signer, err := ssh.ParsePrivateKey([]byte(t.Key))
		if err != nil {
			return nil, wire.MustBe("key_not_readable", "key", "an OpenSSH or PEM private key")
		}
		auth = append(auth, ssh.PublicKeys(signer))
	}
	if t.Password != "" {
		auth = append(auth, ssh.Password(t.Password),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = t.Password
				}
				return answers, nil
			}))
	}
	var keyErr error
	config := &ssh.ClientConfig{
		User: t.User, Auth: auth, Timeout: dialWait,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			keyErr = keys.check(t.ID, key)
			return keyErr
		},
	}
	client, err := ssh.Dial("tcp", net.JoinHostPort(t.Address, strconv.Itoa(t.Port)), config)
	if err != nil {
		switch {
		case keyErr != nil:
			return nil, keyErr
		case strings.Contains(err.Error(), "unable to authenticate"):
			return nil, wire.PeerRefused("sign_in_refused", "SSH", "authentication failed")
		}
		return nil, wire.NoResponse("did_not_answer", "Target")
	}
	session, err := client.NewSession()
	if err != nil {
		client.Close()
		return nil, wire.PeerRefused("session_refused", "SSH", "session request denied")
	}
	s := &sshSession{client: client, session: session}
	fail := func(said error) (Session, error) {
		s.Close()
		return nil, said
	}
	in, err := session.StdinPipe()
	if err != nil {
		return fail(errPipes)
	}
	s.in = in
	stdout, err := session.StdoutPipe()
	if err != nil {
		return fail(errPipes)
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		return fail(errPipes)
	}
	modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 38400, ssh.TTY_OP_OSPEED: 38400}
	if err := session.RequestPty("xterm-256color", within(t.Rows, 24), within(t.Cols, 80), modes); err != nil {
		return fail(wire.PeerRefused(wire.CodeFailed, "SSH", "pty request denied"))
	}
	if err := session.Shell(); err != nil {
		return fail(wire.PeerRefused(wire.CodeFailed, "SSH", "shell request denied"))
	}
	pump := func(from interface{ Read([]byte) (int, error) }) {
		buffer := make([]byte, 32<<10)
		for {
			n, err := from.Read(buffer)
			if n > 0 {
				out(append([]byte(nil), buffer[:n]...))
			}
			if err != nil {
				return
			}
		}
	}
	go pump(stderr)
	go func() {
		pump(stdout)
		session.Wait()
		s.once.Do(func() { client.Close(); closed(wire.ErrDisconnected) })
	}()
	return s, nil
}

func within(n, fallback int) int {
	if n < 1 || n > 1000 {
		return fallback
	}
	return n
}

func (s *sshSession) Write(b []byte) error {
	_, err := s.in.Write(b)
	return err
}

func (s *sshSession) Resize(cols, rows int) {
	s.session.WindowChange(within(rows, 24), within(cols, 80))
}

func (s *sshSession) Close() {
	s.once.Do(func() {
		s.session.Close()
		s.client.Close()
	})
}
