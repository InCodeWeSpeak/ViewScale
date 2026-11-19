// Package server is the app server's front door: what every request goes through
// before and after its route, and the table of routes.
package routes

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// Server is the app server as one http.Handler.
type Server struct {
	cfg  common.Config
	db   *sql.DB
	site *common.Site
	mail common.MailSender
	// limits are the rate limits, kept for as long as the app server runs.
	limits *common.Limits
	hub    *common.Hub
	agent  *MCP
	log    *slog.Logger
	mux    *http.ServeMux
	// allowed is each path a method was registered at, refused for the
	// others.
	allowed map[string]bool
}

// New is the app server over db, serving the web app's files from site.
func NewServer(cfg common.Config, db *sql.DB, site *common.Site, mail common.MailSender, log *slog.Logger) *Server {
	s := &Server{cfg: cfg, db: db, site: site, mail: mail, limits: common.Defaults(), log: log, mux: http.NewServeMux(), allowed: map[string]bool{}}
	s.hub = common.New(db, log)
	s.routes()
	return s
}

// serverPublicKey is the public half of the key this app server signs its
// releases with, as a Device keeps it; empty with no key, as in a test that
// gives none.
func (s *Server) serverPublicKey() string {
	if s.cfg.ServerPrivateKey == nil {
		return ""
	}
	return common.ServerPublicKey(s.cfg.ServerPrivateKey)
}

// The most a request may carry. Nothing but an agent's file upload needs more
// than a few kilobytes, and a body is read into memory before anything else
// decides whether it is wanted. One agent's message is 8 MiB at most.
const (
	BodyMax  = 64 << 10
	agentMax = 8 << 20
)

// sessionCookie is a cookie a person or a guest signs in with.
var sessionCookie = regexp.MustCompile(`(^|;\s*)vs_(session|guest)=`)

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A method is matched in capitals: get is GET, to the routes and to the
	// trail alike.
	r.Method = strings.ToUpper(r.Method)
	// The path as its parts say it, as they were written: a slash written
	// %2F stays inside its part.
	escaped := r.URL.EscapedPath()
	parts := PartsOf(escaped)
	clean := "/" + strings.Join(parts, "/")
	routed := clean
	if strings.HasSuffix(escaped, "/") && clean != "/" {
		clean += "/"
	}
	// What is decided about a path is decided on its parts decoded, as the
	// router matches them: /%61pi/members/me is /api/members/me to every check too.
	decoded := unescaped(parts)
	c := &common.Call{Method: r.Method, Path: clean, Parts: decoded, IP: s.ipOf(r)}
	r = r.WithContext(common.APIWith(r.Context(), c))
	out := &ServerAnswer{ResponseWriter: w, framable: framable(decoded)}
	// What the web app's files are looked up by keeps a trailing slash.
	files, err := url.PathUnescape(clean)
	if err != nil {
		files = clean
	}

	// The trail is written once the answer is decided, even when the caller
	// has gone by then.
	defer func() {
		done := context.WithoutCancel(r.Context())
		if err := common.RecordTrail(done, s.db, c, out.Status()); err != nil {
			s.log.Error("trail", "method", r.Method, "path", r.URL.Path, "err", err)
		}
	}()
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler {
				panic(v)
			}
			s.fault(out, r, fmt.Errorf("panic: %v", v))
			// Part of an answer already went: ending the connection is the
			// one way to say it is not all there.
			if out.code != 0 {
				panic(http.ErrAbortHandler)
			}
		}
	}()

	if err := s.admit(out, r, c, decoded); err != nil {
		s.answerError(out, r, err)
		return
	}
	// The routes see the path as its parts say it, so //api/members/me is
	// /api/members/me.
	req := r.Clone(withFiles(r.Context(), files))
	req.URL.RawPath = routed
	if req.URL.Path, err = url.PathUnescape(routed); err != nil {
		req.URL.Path, req.URL.RawPath = routed, ""
	}
	s.mux.ServeHTTP(out, req)
}

type filesKey struct{}

// withFiles is ctx carrying the path as it came, for the web app's files.
func withFiles(ctx context.Context, p string) context.Context {
	return context.WithValue(ctx, filesKey{}, p)
}

// original is r as it arrived, before the routes saw its path as its parts.
func original(r *http.Request) *http.Request {
	o := r.Clone(r.Context())
	o.URL.Path, _ = r.Context().Value(filesKey{}).(string)
	o.URL.RawPath = ""
	return o
}

// admit is what is refused before any route runs, and the body read for the
// app server's own routes.
func (s *Server) admit(w http.ResponseWriter, r *http.Request, c *common.Call, parts []string) error {
	if !common.Addressed(r) {
		return common.MustBe("Request path", "a valid path")
	}
	own := len(parts) > 0 && parts[0] == "api"

	// A Session cookie crosses sites, so a framed page can use it. A request
	// carrying one from another site, as a form, a fetch or a socket some
	// other page opened, is refused before anything reads it. A page in a
	// frame still asks from this origin.
	if origin := r.Header.Get("Origin"); own && origin != "" && origin != common.Reached(r) && sessionCookie.MatchString(strings.Join(r.Header.Values("Cookie"), "; ")) {
		return common.ErrCrossOrigin
	}

	if !own || r.Method == http.MethodGet || r.Method == http.MethodHead {
		return nil
	}
	// An agent's call is read only once its token is good: anybody can post
	// to an endpoint.
	if agentCall(parts) {
		var once sync.Once
		var err error
		c.ReadBody = func() (string, error) {
			once.Do(func() { c.Body, err = readBody(w, r, agentMax) })
			return c.Body, err
		}
		return nil
	}
	b, err := readBody(w, r, BodyMax)
	c.Body = b
	return err
}

var tooLarge = common.BodyExceeds("the size limit")

// bodyTime is how long a body may take to arrive. A caller dripping one a
// byte at a time otherwise holds its request open for as long as it likes.
const bodyTime = 30 * time.Second

// readBody is r's body, refused when its declared length is over max before
// a byte is read, and stopped as it passes max when it declared none.
func readBody(w http.ResponseWriter, r *http.Request, max int64) (string, error) {
	if r.ContentLength > max {
		return "", tooLarge
	}
	rc := http.NewResponseController(w)
	if err := rc.SetReadDeadline(time.Now().Add(bodyTime)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return "", err
	}
	defer rc.SetReadDeadline(time.Time{})
	b, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, max))
	if mbe := (*http.MaxBytesError)(nil); errors.As(err, &mbe) {
		return "", tooLarge
	}
	return string(b), err
}

// handle is pattern answered by h, and every other method at the same path
// refused in the error shape, rather than in the mux's own words.
func (s *Server) Handle(pattern string, h func(http.ResponseWriter, *http.Request) error) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			s.answerError(w, r, err)
		}
	})
	if method, path, ok := strings.Cut(pattern, " "); ok && method != "" {
		if !s.allowed[path] {
			s.allowed[path] = true
			s.mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) { s.answerError(w, r, common.NotAllowed()) })
		}
	}
}

// answerError answers err: in its words when it is a refusal, and as
// common.ErrInternal otherwise, the fault itself only in the log.
func (s *Server) answerError(w http.ResponseWriter, r *http.Request, err error) {
	e, ok := common.As(err)
	if !ok {
		s.log.Error("fault", "method", r.Method, "path", r.URL.Path, "err", err)
		e = common.ErrInternal.(*common.Error)
	}
	if a, ok := w.(*ServerAnswer); ok && a.code != 0 {
		return
	}
	// The error is an answer of its own: nothing the route meant to send
	// with what it was answering, a cookie least of all, goes with it.
	clear(w.Header())
	common.WriteError(w, e)
}

func (s *Server) fault(w http.ResponseWriter, r *http.Request, err error) { s.answerError(w, r, err) }

// ipOf is the caller's address: the header the proxy in front sets, when
// one is configured, and the connection's own otherwise.
func (s *Server) ipOf(r *http.Request) string {
	if s.cfg.ProxyIPHeader != "" {
		// The last value is the one the proxy in front added; any before it
		// are the caller's to choose.
		values := strings.Split(r.Header.Get(s.cfg.ProxyIPHeader), ",")
		if ip, err := netip.ParseAddr(strings.TrimSpace(values[len(values)-1])); err == nil {
			return ip.Unmap().String()
		}
		return "unknown"
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return "unknown"
}

// PartsOf is a path's parts as written, the empty ones dropped and dot
// segments resolved, spelled out or percent-encoded, as a browser resolves
// them, so /a/../api is /api to everything after.
func PartsOf(escaped string) []string {
	out := []string{}
	for _, p := range strings.Split(escaped, "/") {
		switch strings.ToLower(p) {
		case "", ".", "%2e":
		case "..", ".%2e", "%2e.", "%2e%2e":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, p)
		}
	}
	return out
}

// unescaped is parts decoded, each on its own, so a slash written %2F stays
// inside its part.
func unescaped(parts []string) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = p
		if d, err := url.PathUnescape(p); err == nil {
			out[i] = d
		}
	}
	return out
}

// agentCall is the agent endpoint, /api/mcp.
func agentCall(parts []string) bool {
	return len(parts) == 2 && parts[0] == "api" && parts[1] == "mcp"
}

// framable is whether any site may show the page in a frame: the Connect
// page, a Device's or a guest link's, and the sign-in it sends a person to,
// so a helpdesk can put a Device's screen inside a ticket. Every other page
// is shown in none. A frame on a site nobody signed in through holds no
// Session: the cookie is Partitioned, kept apart for each site a frame is
// on.
func framable(parts []string) bool {
	if len(parts) < 2 || parts[0] != "web" {
		return false
	}
	switch len(parts) {
	case 2:
		return parts[1] == "login"
	case 3:
		return parts[1] == "connect"
	case 5:
		return parts[1] == "guest"
	}
	return false
}

// answer is the ResponseWriter a route writes to. Whatever it answers is
// never taken for any type but the one it declares, and says which sites may
// frame it: on anything but a framable page, none. A socket's upgrade is
// handed back as it is.
type ServerAnswer struct {
	http.ResponseWriter
	framable bool
	code     int
}

func (a *ServerAnswer) WriteHeader(code int) {
	if a.code != 0 {
		return
	}
	// An interim answer, such as 103, goes as it is; the answer is still to
	// come.
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		a.ResponseWriter.WriteHeader(code)
		return
	}
	a.code = code
	if code != http.StatusSwitchingProtocols {
		h := a.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		ancestors := "'none'"
		if a.framable && strings.HasPrefix(h.Get("Content-Type"), "text/html") {
			ancestors = "*"
		}
		h.Set("Content-Security-Policy", "frame-ancestors "+ancestors)
	}
	a.ResponseWriter.WriteHeader(code)
}

func (a *ServerAnswer) Write(b []byte) (int, error) {
	if a.code == 0 {
		if a.Header().Get("Content-Type") == "" {
			a.Header().Set("Content-Type", http.DetectContentType(b))
		}
		a.WriteHeader(http.StatusOK)
	}
	return a.ResponseWriter.Write(b)
}

// Flush sends what is written so far, its headers decided first.
func (a *ServerAnswer) Flush() {
	if a.code == 0 {
		a.WriteHeader(http.StatusOK)
	}
	http.NewResponseController(a.ResponseWriter).Flush()
}

// Hijack hands the connection to a socket, which the trail records as the
// upgrade it is.
func (a *ServerAnswer) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(a.ResponseWriter).Hijack()
	if err == nil && a.code == 0 {
		a.code = http.StatusSwitchingProtocols
	}
	return conn, rw, err
}

// Unwrap lets http.ResponseController reach what is underneath.
func (a *ServerAnswer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

// status is what was answered: 200 when a route wrote nothing at all.
func (a *ServerAnswer) Status() int {
	if a.code == 0 {
		return http.StatusOK
	}
	return a.code
}

var noRoute = common.NotFound("Endpoint")

// routes is every address the app server answers. The routes are matched against
// the path as its parts say it; anything they leave is a file of the web
// app's, matched against the path as it came.
func (s *Server) routes() {
	// The app server's own routes. Anything under them that none of them is, is
	// no route.
	auth := &Auth{DB: s.db, Cfg: s.cfg, Limits: s.limits, Mail: s.mail, Log: s.log}
	auth.Register(s.Handle)
	(&Connections{DB: s.db, Hub: s.hub, SignIn: auth.newSession}).Register(s.Handle)
	(&Settings{DB: s.db, Cfg: s.cfg, Hub: s.hub}).Register(s.Handle)
	(&Members{DB: s.db, Cfg: s.cfg, Hub: s.hub}).Register(s.Handle)
	(&Records{DB: s.db}).Register(s.Handle)
	(&Policies{DB: s.db, Hub: s.hub}).Register(s.Handle)
	(&Instructions{DB: s.db}).Register(s.Handle)
	(&Audit{DB: s.db}).Register(s.Handle)
	joinscript := &Joinscript{DB: s.db, Site: s.site, Limits: s.limits}
	joinscript.Register(s.Handle)
	(&Joincodes{DB: s.db, Check: joinscript.check}).Register(s.Handle)
	(&Daemon{DB: s.db, Hub: s.hub, Limits: s.limits, ServerPublicKey: s.serverPublicKey()}).Register(s.Handle)
	(&Devices{DB: s.db, Hub: s.hub}).Register(s.Handle)
	gate := &Connect{DB: s.db, Cfg: s.cfg, Hub: s.hub}
	gate.Register(s.Handle)
	agents := &Oauth{DB: s.db, Hub: s.hub, Limits: s.limits}
	agents.Register(s.Handle)
	s.agent = &MCP{DB: s.db, Hub: s.hub, Connect: gate, Mux: s.mux, Log: s.log}
	s.agent.Register(s.Handle)
	(&Invites{DB: s.db, Hub: s.hub}).Register(s.Handle)
	(&Guests{DB: s.db, Hub: s.hub, Limits: s.limits, Connect: gate}).Register(s.Handle)
	// The daemon's builds, its manifest and its join scripts are files, served
	// as the web app's are. Matched here rather than as a route of their own,
	// which /api/daemon/{device}/connect would overlap.
	s.Handle("/api", func(http.ResponseWriter, *http.Request) error { return noRoute })
	s.Handle("/api/", func(w http.ResponseWriter, r *http.Request) error {
		if strings.HasPrefix(r.URL.Path, "/api/daemon/downloads/") {
			s.site.ServeHTTP(w, original(r))
			return nil
		}
		return noRoute
	})

	// What an agent's client that looks only at the root reads before it
	// registers itself.
	for _, p := range []string{"/.well-known", "/.well-known/"} {
		s.Handle(p, func(w http.ResponseWriter, r *http.Request) error {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				return common.NotAllowed()
			}
			return agents.RootDiscovery(w, r)
		})
	}

	// The bare address is the web app's.
	s.Handle("GET /{$}", func(w http.ResponseWriter, r *http.Request) error {
		http.Redirect(w, r, common.Web+"/", http.StatusTemporaryRedirect)
		return nil
	})
	// The web app's own address, /web/, is the sign-in for somebody signed
	// out, and Devices once signed in. The routes see it without its slash.
	s.Handle("GET /web", func(w http.ResponseWriter, r *http.Request) error {
		if original(r).URL.Path != common.Web+"/" {
			http.Redirect(w, r, common.Web+"/", http.StatusTemporaryRedirect)
			return nil
		}
		_, err := common.Person(r.Context(), s.db, r)
		if err != nil && !errors.Is(err, common.ErrSignIn) {
			s.log.Error("signed in?", "err", err)
		}
		if err != nil {
			return s.site.Page(w, r, "/login")
		}
		return s.site.Page(w, r, "/")
	})

	// A Device's Connect page, and a guest link, which is the Connect page
	// too; and each section of the console, with a record open or not, on
	// one of its tabs or not.
	s.Handle("GET /web/connect/{device}", s.page("/connect"))
	s.Handle("GET /web/guest/{device}/{invite}/{secret}", s.page("/connect"))
	for _, name := range common.Sections {
		h := s.sectionPage()
		at := common.Web + "/" + name
		s.Handle(at, h)
		s.Handle(at+"/{id}", h)
		for _, tab := range common.Tabs[name] {
			s.Handle(at+"/"+tab, h)
			s.Handle(at+"/"+tab+"/{id}", h)
		}
	}

	// Everything else is the web app's files, by the address as it came.
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.site.ServeHTTP(w, original(r))
	})
}

// page answers the web app's page name.
func (s *Server) page(name string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error { return s.site.Page(w, r, name) }
}

// sectionPage answers a section of the console: the console's one document,
// index.html, which draws whichever section the address names.
func (s *Server) sectionPage() func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			return common.NotAllowed()
		}
		return s.site.Page(w, r, "/")
	}
}
