package jumpdevice

// ---- the connection ---- A Device reaching something on its network for
// somebody else: a connection to one Jump Device, carrying a terminal's bytes
// each way. It knows nothing of channels or Policies; the Device decides
// whether it runs.

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// dialWait is how long a port is given to answer, and handshakeWait how
// long an SSH host then has to agree keys and take a sign-in.
const (
	dialWait      = 5 * time.Second
	handshakeWait = 20 * time.Second
)

// Target is where a connection goes and who it signs in as. A password and a
// key arrive with the connection and are never kept.
type Target struct {
	Protocol string
	Address  string
	Port     int
	// Path is where a Web page opens on its host: / unless given.
	Path     string
	User     string
	Password string
	Key      string
	Cols     int
	Rows     int
	// Browser is the folder the page's browser keeps its sign-ins in, from one
	// opening to the next.
	Browser string
	// Pin is the host-key.json an SSH or RDP host's key is checked against,
	// and HostKey the key the person trusted this time, if any.
	Pin     string
	HostKey string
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
func Open(t Target, out func([]byte), closed func(error)) (Session, error) {
	switch t.Protocol {
	case "ssh":
		return openSSH(t, out, closed)
	case "http", "https":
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

// sshRefusal is a handshake that failed, as the templates say it: a sign-in
// the host turned down, or what SSH said.
func sshRefusal(err error) error {
	said := err.Error()
	switch {
	case strings.Contains(said, "unable to authenticate"), strings.Contains(said, "Too many authentication failures"),
		strings.Contains(said, "no supported methods remain"):
		return wire.PeerRefused("sign_in_refused", "SSH", "authentication failed")
	}
	said = strings.TrimPrefix(strings.TrimPrefix(said, "ssh: "), "handshake failed: ")
	return wire.Failed(wire.CodeFailed, "SSH connection", strings.TrimPrefix(said, "ssh: "))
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

func openSSH(t Target, out func([]byte), closed func(error)) (Session, error) {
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
	// The host key is checked before any sign-in is sent. Its refusal is kept
	// apart, as SSH wraps what the callback says in words of its own.
	var keyRefused error
	config := &ssh.ClientConfig{
		User: t.User, Auth: auth, Timeout: dialWait,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			keyRefused = checkHostKey("SSH", t, sshHostKey(key))
			return keyRefused
		},
	}
	// Only a port that does not answer is the Target not responding: once it
	// has, what SSH said is what failed.
	addr := net.JoinHostPort(t.Address, strconv.Itoa(t.Port))
	conn, err := net.DialTimeout("tcp", addr, dialWait)
	if err != nil {
		return nil, wire.NoResponse("did_not_answer", "Target")
	}
	conn.SetDeadline(time.Now().Add(handshakeWait))
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	if err != nil {
		conn.Close()
		if keyRefused != nil {
			return nil, keyRefused
		}
		return nil, sshRefusal(err)
	}
	conn.SetDeadline(time.Time{})
	client := ssh.NewClient(c, chans, reqs)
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
