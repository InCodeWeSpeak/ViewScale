// Site: serves the web app's files: a page is held in html/ and answers at its
// name without .html, the console's sections with a record open as well, and
// each file is sent with the headers _headers gives it.

package common

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// Site is the files, by the path they are served at: a file of html/ at the
// root, anything else where it is, and a mounted folder's under its path. Each
// is read from the folder it came from as it is asked for.
type Site struct {
	fsys  fs.FS
	files map[string]*file
	rules []rule
}

type file struct {
	fsys fs.FS
	name string
	kind string
	// body is the file itself when it is held in memory rather than read
	// from a folder.
	body []byte
}

// rule is one block of _headers: the headers for each path pattern matches.
type rule struct {
	pattern string
	headers http.Header
}

// NewSite reads what files fsys holds. Names starting with a dot and the
// folder's own tooling are left out, not being part of the app.
func NewSite(fsys fs.FS) (*Site, error) {
	s := &Site{fsys: fsys, files: map[string]*file{}}
	return s, s.add(fsys, "", true)
}

// Mount serves what fsys holds under at, such as /api/daemon/downloads.
func (s *Site) Mount(at string, fsys fs.FS) error {
	return s.add(fsys, strings.TrimSuffix(at, "/")+"/", false)
}

// Put serves body at at, such as /api/daemon/downloads/manifest.json, over whatever a
// folder holds there.
func (s *Site) Put(at string, body []byte) {
	s.files[at] = &file{kind: kindOf(at), body: body}
}

// Move serves what was at from at to instead, and nothing at from.
func (s *Site) Move(from, to string) {
	if f := s.files[from]; f != nil {
		s.files[to] = f
		delete(s.files, from)
	}
}

// add reads what fsys holds into the files, under prefix. Only the web app's
// own folder has pages in html/ and the _headers rules.
func (s *Site) add(fsys fs.FS, prefix string, own bool) error {
	return fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(name, ".mjs") || strings.HasPrefix(path.Base(name), ".") {
			return err
		}
		if own && name == "_headers" {
			body, err := fs.ReadFile(fsys, name)
			if err == nil {
				s.rules, err = parseHeaders(body)
			}
			return err
		}
		f, err := fsys.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, ok := f.(io.ReadSeeker); !ok {
			return fmt.Errorf("%s cannot be served in parts", name)
		}
		at := prefix + name
		if own {
			at = "/" + strings.TrimPrefix(name, "html/")
		}
		s.files[at] = &file{fsys: fsys, name: name, kind: kindOf(name)}
		return nil
	})
}

// Page answers the page at name, such as /login for login.html, whatever
// address it was asked for at, with that address's headers: a browser keeps
// what it is sent by address, not by page.
func (s *Site) Page(w http.ResponseWriter, r *http.Request, name string) error {
	f := s.files[name+".html"]
	if name == "/" {
		f = s.files["/index.html"]
	}
	if f == nil {
		return fmt.Errorf("no page %s", name)
	}
	return s.serve(w, r, r.URL.Path, f)
}

// Sections are the sections of the console, all drawn by html/index.html, as
// the address names them: /<name>, and /<name>/<record> with a record open or
// /<name>/<tab> with a tab of it shown.
var Sections = []string{"devices", "groups", "segments", "policy", "instructions", "team",
	"audit", "agents", "docs", "profile"}

// Tabs are the tabs of a section past its first, each /<name>/<tab>, and
// /<name>/<tab>/<record> with a record open. Each is drawn by its section's
// page.
var Tabs = map[string][]string{
	"devices": {"personal", "join-codes", "settings"},
	"team":    {"connections", "settings"},
	"audit":   {"settings"},
}

// ServeHTTP is any other file, by its address. A page is at its name without
// .html, and a folder's at the folder with a slash, so the other spellings
// redirect there; nothing else answers but the file itself, and a name that
// is no file is a 404 with nothing in it.
func (s *Site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := s.serveHTTP(w, r); err != nil {
		if e, ok := As(err); ok {
			WriteError(w, e)
			return
		}
		WriteError(w, ErrInternal.(*Error))
	}
}

func (s *Site) serveHTTP(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return NotAllowed()
	}
	p := r.URL.Path
	switch {
	case strings.HasSuffix(p, "/index.html") && s.files[p] != nil:
		return redirect(w, r, strings.TrimSuffix(p, "index.html"))
	case strings.HasSuffix(p, ".html") && s.files[p] != nil:
		return redirect(w, r, strings.TrimSuffix(p, ".html"))
	case strings.HasSuffix(p, "/"):
		if f := s.files[p+"index.html"]; f != nil {
			return s.serve(w, r, p, f)
		}
		if bare := strings.TrimSuffix(p, "/"); bare != "" && s.files[bare+".html"] != nil {
			return redirect(w, r, bare)
		}
	default:
		if f := s.files[p]; f != nil {
			return s.serve(w, r, p, f)
		}
		if f := s.files[p+".html"]; f != nil {
			return s.serve(w, r, p, f)
		}
		if s.files[p+"/index.html"] != nil {
			return redirect(w, r, p+"/")
		}
	}
	w.WriteHeader(http.StatusNotFound)
	return nil
}

// serve answers f as the file at address p, with p's headers.
func (s *Site) serve(w http.ResponseWriter, r *http.Request, p string, f *file) error {
	h := w.Header()
	h.Set("Content-Type", f.kind)
	for _, ru := range s.rules {
		if matches(ru.pattern, p) {
			for k, v := range ru.headers {
				h[k] = v
			}
		}
	}
	if f.body != nil {
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.body))
		return nil
	}
	body, err := f.fsys.Open(f.name)
	if err != nil {
		return err
	}
	defer body.Close()
	http.ServeContent(w, r, "", time.Time{}, body.(io.ReadSeeker))
	return nil
}

func redirect(w http.ResponseWriter, r *http.Request, to string) error {
	if r.URL.RawQuery != "" {
		to += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, to, http.StatusTemporaryRedirect)
	return nil
}

// parseHeaders reads _headers: a path pattern on a line of its own, then the
// headers for it, each indented, until the next pattern. A later block that
// matches a path replaces what an earlier one set for the same header.
func parseHeaders(b []byte) ([]rule, error) {
	var rules []rule
	sc := bufio.NewScanner(bytes.NewReader(b))
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		text := strings.TrimSpace(line)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			rules = append(rules, rule{pattern: text, headers: http.Header{}})
			continue
		}
		name, value, ok := strings.Cut(text, ":")
		if !ok || len(rules) == 0 {
			return nil, fmt.Errorf("_headers line %d: %q is not a header under a path", n, text)
		}
		rules[len(rules)-1].headers.Set(strings.TrimSpace(name), strings.TrimSpace(value))
	}
	return rules, sc.Err()
}

// matches is whether p is pattern's: the pattern itself, or anything in
// place of a trailing *.
func matches(pattern, p string) bool {
	if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(p, prefix)
	}
	return pattern == p
}

// kindOf is the type a file is sent as, by its extension. Fixed here rather
// than asked of the system, which answers differently on each.
func kindOf(name string) string {
	switch path.Ext(name) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".txt":
		return "text/plain; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		return "font/woff2"
	case ".sh", ".ps1":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

// Read is the text of the file served at name, such as /api/daemon/join.sh.
func (s *Site) Read(name string) ([]byte, error) {
	f := s.files[name]
	if f == nil {
		return nil, fs.ErrNotExist
	}
	return fs.ReadFile(f.fsys, f.name)
}
