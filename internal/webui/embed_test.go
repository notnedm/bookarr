package webui

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSPA(t *testing.T) {
	dist := fstest.MapFS{
		"index.html":           {Data: []byte(`<head><base href="/" /></head>`)},
		"assets/a-1.js":        {Data: []byte("js")},
		"favicon.svg":          {Data: []byte("<svg/>")},
		"sw.js":                {Data: []byte("self")},
		"manifest.webmanifest": {Data: []byte("{}")},
	}
	h := newHandler(dist, "/bookarr")
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	for _, path := range []string{"/", "/index.html", "/book/ol:1", "/assets"} {
		w := get(path)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `<base href="/bookarr/" />`) || w.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %d %q %v", path, w.Code, w.Body, w.Header())
		}
	}
	if w := get("/assets/a-1.js"); w.Body.String() != "js" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("asset: %d %v", w.Code, w.Header())
	}
	if w := get("/assets/gone.js"); w.Code != 404 {
		t.Errorf("missing asset: %d", w.Code)
	}
	if w := get("/favicon.svg"); w.Body.String() != "<svg/>" {
		t.Errorf("favicon: %q", w.Body)
	}
	// A cached service worker would pin installed apps to an old release.
	if w := get("/sw.js"); w.Body.String() != "self" || w.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("sw.js: %q %v", w.Body, w.Header())
	}
	if w := get("/manifest.webmanifest"); w.Header().Get("Content-Type") != "application/manifest+json" {
		t.Errorf("manifest: %v", w.Header())
	}

	w := httptest.NewRecorder()
	newHandler(fstest.MapFS{}, "").ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 503 || !strings.Contains(w.Body.String(), "make web") {
		t.Errorf("unbuilt: %d %q", w.Code, w.Body)
	}
}
