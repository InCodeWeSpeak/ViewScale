package common_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func testSite(t *testing.T) *common.Site {
	t.Helper()
	s, err := common.NewSite(fstest.MapFS{
		"index.html":      {Data: []byte("<p>console")},
		"join.html":       {Data: []byte("<p>join")},
		"app.js":          {Data: []byte("1")},
		"docs/index.html": {Data: []byte("<p>docs")},
		"check-ui.mjs":    {Data: []byte("tool")},
		".hidden":         {Data: []byte("x")},
		"_headers": {Data: []byte(`# a comment
/*
  Cache-Control: max-age=60
  X-Content-Type-Options: nosniff

/api/daemon/downloads/manifest.json
  Cache-Control: no-store

/
  Cache-Control: no-store
`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The daemon's builds come from a folder of their own.
	if err := s.Mount("/api/daemon/downloads", fstest.MapFS{
		"manifest.json": {Data: []byte("stale")},
		"vsmachine":     {Data: []byte("bin")},
	}); err != nil {
		t.Fatal(err)
	}
	// The manifest is made in memory, over any the folder holds.
	s.Put("/api/daemon/downloads/manifest.json", []byte("{}"))
	return s
}

func TestServe(t *testing.T) {
	s := testSite(t)
	for _, c := range []struct {
		method, path string
		status       int
		location     string
		cache        string
	}{
		{"GET", "/join", 200, "", "max-age=60"},
		{"HEAD", "/join", 200, "", "max-age=60"},
		{"GET", "/join.html", 307, "/join", ""},
		{"GET", "/join.html?code=1", 307, "/join?code=1", ""},
		{"GET", "/join/", 307, "/join", ""},
		{"GET", "/index.html", 307, "/", ""},
		{"GET", "/docs", 307, "/docs/", ""},
		{"GET", "/docs/", 200, "", "max-age=60"},
		{"GET", "/docs/index.html", 307, "/docs/", ""},
		{"GET", "/app.js", 200, "", "max-age=60"},
		{"GET", "/web/app.js", 404, "", ""},
		{"GET", "/web/join", 404, "", ""},
		{"GET", "/api/daemon/downloads/manifest.json", 200, "", "no-store"},
		{"GET", "/api/daemon/downloads/vsmachine", 200, "", "max-age=60"},
		{"GET", "/downloads/manifest.json", 404, "", ""},
		{"GET", "/check-ui.mjs", 404, "", ""},
		{"GET", "/_headers", 404, "", ""},
		{"GET", "/.assetsignore", 404, "", ""},
		{"GET", "/nothing", 404, "", ""},
		{"POST", "/join", 405, "", ""},
	} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(c.method, c.path, nil))
		if w.Code != c.status || w.Header().Get("Location") != c.location || w.Header().Get("Cache-Control") != c.cache {
			t.Errorf("%s %s: %d %q %q, want %d %q %q", c.method, c.path, w.Code, w.Header().Get("Location"), w.Header().Get("Cache-Control"), c.status, c.location, c.cache)
		}
	}
}

// Nothing is kept past its minute by a check: a file has no ETag, so every
// fetch is the whole file.
func TestNoRevalidate(t *testing.T) {
	s := testSite(t)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/app.js", nil))
	if w.Code != http.StatusOK || w.Header().Get("ETag") != "" || w.Header().Get("Last-Modified") != "" {
		t.Fatalf("answered %d, ETag %q, Last-Modified %q", w.Code, w.Header().Get("ETag"), w.Header().Get("Last-Modified"))
	}
}

func TestPage(t *testing.T) {
	s := testSite(t)
	w := httptest.NewRecorder()
	if err := s.Page(w, httptest.NewRequest("GET", "/anywhere", nil), "/"); err != nil {
		t.Fatal(err)
	}
	if w.Body.String() != "<p>console" || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("%q %q", w.Body.String(), w.Header().Get("Content-Type"))
	}
	// A page has the headers of the address it was asked at, which is what
	// the browser keeps it under: a page at / is never kept.
	w = httptest.NewRecorder()
	if err := s.Page(w, httptest.NewRequest("GET", "/", nil), "/join"); err != nil {
		t.Fatal(err)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("a page at / is kept: %q", w.Header().Get("Cache-Control"))
	}
	if err := s.Page(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), "/missing"); err == nil {
		t.Fatal("a page that is not there answered")
	}
}

// A file held in memory is what is served, not the folder's file of the same
// name, with the headers its path is given.
func TestPut(t *testing.T) {
	s := testSite(t)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/api/daemon/downloads/manifest.json", nil))
	if w.Body.String() != "{}" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%q %q", w.Body.String(), w.Header().Get("Cache-Control"))
	}
}
