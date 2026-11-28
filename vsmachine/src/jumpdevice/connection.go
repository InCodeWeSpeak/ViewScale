package jumpdevice

// ---- the connection ---- A Device reaching something on its network for
// somebody else: a connection to one Jump Device, carrying a terminal's bytes
// each way. It knows nothing of channels or Policies; the Device decides
// whether it runs.

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"net"
	"slices"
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
	// Key identifies it for its host key: the Jump Device's id.
	ID       string
	Protocol string
	Address  string
	Port     int
	User     string
	Password string
	Key      string
	// Trust is an SSH host key fingerprint taken in place of the one held:
	// the one a host_key_changed refusal named.
	Trust string
	Cols  int
	Rows  int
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
// middle looks like, unless that other is trusted in its place.
type HostKeys interface {
	// Pinned is the type and fingerprint of the key held for id, empty for
	// none.
	Pinned(id string) (keyType, fingerprint string)
	// Pin holds keyType and fingerprint for id, in place of any held.
	Pin(id, keyType, fingerprint string)
}

// check takes the key t's host showed: the one held, the first it showed, or
// the one t trusts in place of the one held.
func check(keys HostKeys, t Target, key ssh.PublicKey) error {
	print := ssh.FingerprintSHA256(key)
	_, held := keys.Pinned(t.ID)
	switch {
	case held == print:
		return nil
	case held != "" && t.Trust != print:
		return wire.HostKeyChanged(print)
	}
	keys.Pin(t.ID, key.Type(), print)
	return nil
}

// hostKeyAlgorithms asks for the key type held first, so a host holding keys
// of several types shows the same one each time.
func hostKeyAlgorithms(keyType string) []string {
	all := ssh.SupportedAlgorithms().HostKeys
	first := []string{keyType}
	if keyType == ssh.KeyAlgoRSA {
		first = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	var out []string
	for _, a := range first {
		if slices.Contains(all, a) {
			out = append(out, a)
		}
	}
	for _, a := range all {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// sshRefusal is a handshake that failed, as the templates say it: the host
// key, a sign-in the host turned down, or what SSH said.
func sshRefusal(err, keyErr error) error {
	said := err.Error()
	switch {
	case keyErr != nil:
		return keyErr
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
			keyErr = check(keys, t, key)
			return keyErr
		},
	}
	if keyType, _ := keys.Pinned(t.ID); keyType != "" {
		config.HostKeyAlgorithms = hostKeyAlgorithms(keyType)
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
		return nil, sshRefusal(err, keyErr)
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
