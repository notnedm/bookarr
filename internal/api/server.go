// Package api is Bookarr's HTTP server: router, JSON helpers, handlers and DTO
// builders.
package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/acquisition"
	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/config"
	"github.com/notnedm/bookarr/internal/downloadclient"
	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/imagecache"
	"github.com/notnedm/bookarr/internal/irc"
	"github.com/notnedm/bookarr/internal/jobs"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/notify"
	"github.com/notnedm/bookarr/internal/plex"
	"github.com/notnedm/bookarr/internal/prowlarrsync"
	"github.com/notnedm/bookarr/internal/shelfimport"
	"github.com/notnedm/bookarr/internal/store"
	"github.com/notnedm/bookarr/internal/webui"
)

// IRCService is the part of irc.Manager the API uses.
type IRCService interface {
	Test(ctx context.Context, src irc.Source) error
	Client(cfg irc.ClientConfig) downloadclient.Client
}

// Deps are the collaborators of the server.
type Deps struct {
	Store       *store.Store
	Config      config.Config
	Logger      *slog.Logger
	HTTPClient  *http.Client
	Jobs        *jobs.Scheduler
	Metadata    *metadata.Service
	Plex        *plex.Client
	Library     *library.Service
	Acquisition *acquisition.Service
	Prowlarr    *prowlarrsync.Service
	IRC         IRCService        // tests IRC indexers and irc download clients; nil fails them
	Events      *events.Hub       // live updates (SSE)
	Images      *imagecache.Cache // GET /api/v1/img
	Notify      *notify.Service   // external notification agents; nil sends nothing
	Version     string
	Commit      string    // short git commit the binary was built from, "" = unknown
	StartedAt   time.Time // process start
}

// Server serves the API and the SPA.
type Server struct {
	Deps
	pins    pinStore
	logins  auth.LoginLimiter
	updates *updateChecker
	imports *shelfimport.Service // Goodreads and StoryGraph imports

	// Background work outlives the request that started it, but not the server.
	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgMu     sync.Mutex // orders bg.Add against Close
	bg       sync.WaitGroup
}

// New returns a server over deps. Call Close when done with it.
func New(deps Deps) *Server {
	s := &Server{Deps: deps}
	s.updates = newUpdateChecker(deps.HTTPClient, deps.Logger, deps.Version, deps.Config.UpdateCheck)
	s.bgCtx, s.bgCancel = context.WithCancel(context.Background())
	return s
}

// runBackground runs fn in a goroutine whose context ends after timeout or when
// the server closes. Nothing is started on a closed server.
func (s *Server) runBackground(timeout time.Duration, fn func(ctx context.Context)) {
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	if s.bgCtx.Err() != nil {
		return
	}
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		ctx, cancel := context.WithTimeout(s.bgCtx, timeout)
		defer cancel()
		fn(ctx)
	}()
}

// Close cancels background work and waits at most wait for it to return.
func (s *Server) Close(wait time.Duration) {
	s.bgMu.Lock()
	s.bgCancel()
	s.bgMu.Unlock()
	done := make(chan struct{})
	go func() {
		s.bg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(wait):
		s.Logger.Warn("background work still running at shutdown")
	}
}

// Handler returns the root handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.routes(mux)
	api := auth.Middleware(s.Store)(mux)
	spa := webui.Handler(s.Config.URLBase)
	kobo := s.koboHandler()

	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			api.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, koboPath) {
			kobo.ServeHTTP(w, r)
			return
		}
		spa.ServeHTTP(w, r)
	})
	if s.Config.URLBase != "" {
		h = stripURLBase(s.Config.URLBase, h)
	}
	if s.Config.DevMode {
		h = devCORS(h)
	}
	return s.logRequests(s.recoverPanics(h))
}

// stripURLBase serves next below base; "/" redirects there and anything else
// outside base is not found.
func stripURLBase(base string, next http.Handler) http.Handler {
	stripped := http.StripPrefix(base, next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case p == base:
			r2 := r.Clone(r.Context())
			r2.URL.Path, r2.URL.RawPath = "/", ""
			next.ServeHTTP(w, r2)
		case strings.HasPrefix(p, base+"/"):
			stripped.ServeHTTP(w, r)
		case p == "/":
			http.Redirect(w, r, base+"/", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	})
}

// devCORS allows credentialed requests from the vite dev server.
func devCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin == "http://localhost:5173" || origin == "http://127.0.0.1:5173" {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Add("Vary", "Origin")
			if r.Method == http.MethodOptions {
				h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE")
				h.Set("Access-Control-Allow-Headers", "Content-Type, X-Api-Key")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// recorder captures the response status while keeping the underlying writer's
// flushing and sendfile support.
type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 && status >= http.StatusOK {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

func (r *recorder) ReadFrom(src io.Reader) (int64, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return io.Copy(r.ResponseWriter, src)
}

func (r *recorder) Flush() { _ = http.NewResponseController(r.ResponseWriter).Flush() }

// Unwrap supports http.ResponseController.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// logRequests logs API requests at info and everything else at debug. Query
// strings are omitted: they may carry the API key; so are preview and device
// tokens.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		path := redactKoboToken(redactPreviewToken(r.URL.Path))
		rec := &recorder{ResponseWriter: w}
		defer func() {
			level := slog.LevelDebug
			// A Kobo sync makes several requests per book, so only its failures are info.
			if strings.HasPrefix(path, s.Config.URLBase+"/api/") || rec.status >= 400 && strings.HasPrefix(path, s.Config.URLBase+koboPath) {
				level = slog.LevelInfo
			}
			s.Logger.Log(r.Context(), level, "request",
				"method", r.Method, "path", path, "status", rec.status, "duration", time.Since(start))
		}()
		next.ServeHTTP(rec, r)
	})
}

// recoverPanics turns a handler panic into a 500. It runs inside logRequests,
// so the writer is always a *recorder.
func (s *Server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			s.Logger.Error("handler panic", "method", r.Method, "path", redactKoboToken(r.URL.Path), "panic", v, "stack", string(debug.Stack()))
			if rec, ok := w.(*recorder); ok && rec.status != 0 {
				// The response is already under way: abort the connection.
				panic(http.ErrAbortHandler)
			}
			writeError(w, http.StatusInternalServerError, "internal server error")
		}()
		next.ServeHTTP(w, r)
	})
}
