// Config: is how the app server is told where it runs and what it serves:
// flags, each defaulting to the environment variable of the same name
// (-owner-email and OWNER_EMAIL), and secrets, which come from the environment
// only, so they never show in a process list. Where its files live is fixed:
// -data and -web move them, for running from source, and are flags alone.

package common

import (
	"crypto/ed25519"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Where the app server keeps its files, the same in Docker and in a Linux
// install.
const (
	DataDir      = "/data"
	WebDir       = "/web"
	DownloadsDir = "/downloads"
	// DefaultDB is the SQLite file the sql command opens.
	DefaultDB = DataDir + "/app-server.db"
)

// Config is everything the app server reads at start.
type Config struct {
	// Port is where it listens, on every interface.
	Port int
	// Data is the folder of everything it keeps: the SQLite file, the
	// certificate it makes and its server key.
	Data string
	// Web is the folder of pages it serves.
	Web string
	// Downloads is the folder of the daemon's builds and the join scripts,
	// served at /api/daemon/downloads beside the manifest made from them.
	Downloads string
	// DB is the SQLite file, in Data.
	DB string
	// TLSCert and TLSKey are a certificate of the app server's own. With
	// neither, it makes a self-signed one in Data.
	TLSCert, TLSKey string

	// OwnerEmail is the email of the owner, and OwnerPassword, a secret, their
	// password. Both are read only when there is no account, so neither is
	// checked here: a start with accounts does without them.
	OwnerEmail string

	// ProxyIPHeader names the header the proxy in front puts the caller's
	// address in. Empty, the address is the connection's own: a header anybody
	// can send is not believed unless something in front sets it.
	ProxyIPHeader string

	// STUNURLs are the STUN servers both ends of a channel use. With none, a
	// direct path is tried on the local network alone.
	STUNURLs []string

	// Secrets.
	OwnerPassword string
	// SealKey is what the single sign-on client secret, the mail password and
	// each TOTP secret are sealed with before they are written, and ServerPrivateKey what this app server
	// signs its daemon builds' manifest with; a Device is given its public half
	// as it joins. Neither is a setting: both are derived from server.key,
	// which the app server makes in Data at first start and main reads at
	// every start.
	SealKey          []byte
	ServerPrivateKey ed25519.PrivateKey
}

// LoadConfig reads args and the environment, as getenv answers it.
func LoadConfig(args []string, getenv func(string) string) (Config, error) {
	var c Config
	fs := flag.NewFlagSet("app-server", flag.ContinueOnError)
	str := func(p *string, name, def, usage string) {
		if v := getenv(envName(name)); v != "" {
			def = v
		}
		fs.StringVar(p, name, def, usage)
	}
	var port, stun string
	// Flags alone: no variable moves them in a deployment.
	fs.StringVar(&c.Data, "data", DataDir, "the folder of everything it keeps, for running from source")
	fs.StringVar(&c.Web, "web", WebDir, "the folder of pages to serve, for running from source")
	fs.StringVar(&c.Downloads, "downloads", DownloadsDir, "the folder of the daemon's builds, served at /api/daemon/downloads, for running from source")
	str(&port, "port", "8080", "the port to listen on, on every interface")
	str(&c.TLSCert, "tls-cert", "", "the certificate file, with -tls-key; with neither it makes a self-signed one")
	str(&c.TLSKey, "tls-key", "", "the certificate's key file")
	str(&c.OwnerEmail, "owner-email", "", "the owner's email, required while there is no account and read at no other time")
	str(&c.ProxyIPHeader, "proxy-ip-header", "", "the header the proxy in front puts the caller's address in, such as CF-Connecting-IP")
	str(&stun, "stun-urls", "", "the STUN servers, comma separated; none if blank")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	// Addresses are kept in lower case, as sign-in reads them.
	c.OwnerEmail = strings.ToLower(strings.TrimSpace(c.OwnerEmail))
	// Trimmed, as what is typed at sign-in is.
	c.OwnerPassword = strings.TrimSpace(getenv("OWNER_PASSWORD"))
	c.STUNURLs = list(stun)
	c.DB = filepath.Join(c.Data, "app-server.db")

	var errs []error
	var err error
	if c.Port, err = strconv.Atoi(port); err != nil || c.Port < 1 || c.Port > 65535 {
		errs = append(errs, fmt.Errorf("-port: %q is not a port", port))
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		errs = append(errs, errors.New("-tls-cert and -tls-key go together"))
	}
	return c, errors.Join(errs...)
}

// envName is a flag's environment variable: owner-email is OWNER_EMAIL.
func envName(flag string) string { return strings.ToUpper(strings.ReplaceAll(flag, "-", "_")) }

// reachedHost is a Host a browser could have sent. Go lets characters such as
// ' and $ through, and the join script writes this address into a shell.
var reachedHost = regexp.MustCompile(`^[a-z0-9.:\[\]-]+$`)

// Addressed is whether the request names an address a browser could have
// sent. The router refuses one that does not, so Reached is always an address.
func Addressed(r *http.Request) bool { return reachedHost.MatchString(strings.ToLower(r.Host)) }

// Reached is the origin this request arrived at, for every same-origin check
// and every answer the caller reads, so the app server works at any address
// that reaches it. A proxy may name the default port, and a browser does not.
func Reached(r *http.Request) string {
	return "https://" + strings.TrimSuffix(strings.ToLower(r.Host), ":443")
}

// list is a comma separated value as its parts.
func list(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
