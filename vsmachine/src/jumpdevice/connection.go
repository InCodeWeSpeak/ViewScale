package jumpdevice

// ---- the connection ---- A Device reaching something on its network for
// somebody else: a connection to one Jump Device, carrying a terminal's bytes
// each way. It knows nothing of channels or Policies; the Device decides
// whether it runs.

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"net"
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
	// Key identifies it for its host key: the Jump Device's id.
	ID       string
	Protocol string
	Address  string
	Port     int
	User     string
	Password string
	Key      string
	Cols     int
	Rows     int
	// Browser is the folder the page's browser keeps its sign-ins in, from one
	// opening to the next.
	Browser string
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
func Open(t Target, keys HostKeys, out func([]byte), closed func(error)) (Session, error) {
	switch t.Protocol {
	case "ssh":
		return openSSH(t, keys, out, closed)
	case "web":
		return openWeb(t, out, closed)
	case "rdp":
		return openRDP(t, out, closed)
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

// HostKeys is where the key each SSH target showed first is kept, by its id.
// A target showing another is refused, since that is what somebody in the
// middle looks like.
type HostKeys interface {
	// Pin answers the fingerprint held for id, keeping fingerprint as it when
	// there is none.
	Pin(id, fingerprint string) string
}

func check(keys HostKeys, id string, key ssh.PublicKey) error {
	print := ssh.FingerprintSHA256(key)
	if keys.Pin(id, print) != print {
		return wire.ErrHostKeyChanged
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
	// cols and rows are the terminal's size, as last asked for.
	mu         sync.Mutex
	cols, rows int
}

func openSSH(t Target, keys HostKeys, out func([]byte), closed func(error)) (Session, error) {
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
			keyErr = check(keys, t.ID, key)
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
	s.cols, s.rows = within(t.Cols, 80), within(t.Rows, 24)
	if err := session.RequestPty("xterm-256color", s.rows, s.cols, modes); err != nil {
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
	s.mu.Lock()
	s.cols, s.rows = within(cols, 80), within(rows, 24)
	s.mu.Unlock()
	s.session.WindowChange(within(rows, 24), within(cols, 80))
}

func (s *sshSession) Size() (cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cols, s.rows
}

func (s *sshSession) Close() {
	s.once.Do(func() {
		s.session.Close()
		s.client.Close()
	})
}
