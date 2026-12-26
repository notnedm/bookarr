// Package webui serves the embedded single-page application.
package webui

import (
	"bytes"
	"embed"
	"html"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed all:static
var static embed.FS

const notBuilt = "Frontend not built: run `make web`"

// Handler serves static/dist as a SPA. Request paths are relative to the
// application root (the caller strips urlBase); urlBase only sets the
// document's <base href>.
func Handler(urlBase string) http.Handler {
	dist, err := fs.Sub(static, "static/dist")
	if err != nil {
		panic(err) // the path is a valid constant
	}
	return newHandler(dist, urlBase)
}

func newHandler(dist fs.FS, urlBase string) http.Handler {
	// The document is rewritten once; a missing index means no frontend build.
	index, err := fs.ReadFile(dist, "index.html")
	if err == nil {
		base := []byte(`<base href="` + html.EscapeString(strings.TrimSuffix(urlBase, "/")+"/") + `" />`)
		for _, tag := range []string{`<base href="/" />`, `<base href="/">`} {
			index = bytes.Replace(index, []byte(tag), base, 1)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if index == nil {
			http.Error(w, notBuilt, http.StatusServiceUnavailable)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		asset := strings.HasPrefix(name, "assets/")
		if name != "" && name != "index.html" {
			if info, err := fs.Stat(dist, name); err == nil && !info.IsDir() {
				if asset {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					// Unhashed files (service worker, manifest, icons) must revalidate
					// so a new release reaches installed apps.
					w.Header().Set("Cache-Control", "no-cache")
				}
				if strings.HasSuffix(name, ".webmanifest") {
					w.Header().Set("Content-Type", "application/manifest+json")
				}
				http.ServeFileFS(w, r, dist, name)
				return
			}
		}
		// A stale hashed asset must fail rather than return HTML as script.
		if asset {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	})
}
