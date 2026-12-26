package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/jobs"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/prowlarrsync"
	"github.com/notnedm/bookarr/internal/store"
)

const prowlarrSyncTimeout = 2 * time.Minute

func (s *Server) registerProwlarrRoutes(mux *http.ServeMux) {
	handle := func(method, path string, h http.HandlerFunc) {
		mux.HandleFunc(method+" /api/v1/settings/prowlarr"+path, auth.Require(model.PermManageSettings, h))
	}
	handle("GET", "", s.handleGetProwlarr)
	handle("PUT", "", s.handlePutProwlarr)
	handle("POST", "/test", s.handleTestProwlarr)
	handle("GET", "/indexers", s.handleProwlarrIndexers)
	handle("POST", "/sync", s.handleProwlarrSync)
}

type prowlarrDTO struct {
	store.Prowlarr
	EnvManaged []string `json:"envManaged"`
}

func (s *Server) writeProwlarr(w http.ResponseWriter, v store.Prowlarr) {
	v.APIKey = maskSecret(v.APIKey)
	if v.Tags == nil {
		v.Tags = []string{}
	}
	writeJSON(w, http.StatusOK, prowlarrDTO{v, s.Store.EnvManaged("prowlarr")})
}

func (s *Server) handleGetProwlarr(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Prowlarr(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeProwlarr(w, v)
}

func (s *Server) handlePutProwlarr(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	old, err := s.Store.Prowlarr(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v := old
	v.Tags = slices.Clone(old.Tags) // decoding reuses the backing array
	if !readBody(w, r, &v) {
		return
	}
	v.APIKey = strings.TrimSpace(unmaskSecret(v.APIKey, old.APIKey))
	v.URL = strings.TrimRight(strings.TrimSpace(v.URL), "/")
	tags := []string{}
	for _, t := range v.Tags {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	v.Tags = tags
	// Environment values are not the client's to fix, so they are not checked.
	env := s.Store.EnvManaged("prowlarr")
	if v.URL != "" && !slices.Contains(env, "url") {
		if u, err := url.Parse(v.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			writeError(w, http.StatusBadRequest, "url must be an http(s) URL")
			return
		}
	}
	if (v.SyncIntervalMinutes < 5 || v.SyncIntervalMinutes > 1440) && !slices.Contains(env, "syncIntervalMinutes") {
		writeError(w, http.StatusBadRequest, "syncIntervalMinutes must be 5-1440")
		return
	}
	if err := s.Store.SetProwlarr(ctx, v); err != nil {
		s.fail(w, r, err)
		return
	}
	// Read back: the environment wins over what was sent.
	v, err = s.Store.Prowlarr(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if v.SyncIntervalMinutes > 0 {
		err := s.Jobs.SetInterval("prowlarr", time.Duration(v.SyncIntervalMinutes)*time.Minute)
		if err != nil && !errors.Is(err, jobs.ErrUnknownJob) {
			s.fail(w, r, err)
			return
		}
	}
	if v.SyncEnabled {
		s.runBackground(prowlarrSyncTimeout, func(ctx context.Context) {
			if _, err := s.Prowlarr.Sync(ctx); err != nil {
				s.Logger.Warn("Prowlarr sync failed", "error", err)
			}
		})
	}
	s.writeProwlarr(w, v)
}

func (s *Server) handleTestProwlarr(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL    string `json:"url"`
		APIKey string `json:"apiKey"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if body.APIKey == secretMask {
		stored, err := s.Store.Prowlarr(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		body.APIKey = stored.APIKey
	}
	ctx, cancel := context.WithTimeout(r.Context(), serviceTestTimeout)
	defer cancel()
	version, err := s.Prowlarr.Test(ctx, store.Prowlarr{URL: body.URL, APIKey: strings.TrimSpace(body.APIKey)})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"version": version})
}

// failProwlarr answers 400 when unconfigured, 502 when Prowlarr failed.
func (s *Server) failProwlarr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, prowlarrsync.ErrNotConfigured):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, prowlarrsync.ErrUpstream):
		s.Logger.Warn("Prowlarr request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
	default:
		s.fail(w, r, err)
	}
}

func (s *Server) handleProwlarrIndexers(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), serviceTestTimeout)
	defer cancel()
	out, err := s.Prowlarr.Indexers(ctx)
	if err != nil {
		s.failProwlarr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleProwlarrSync(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), prowlarrSyncTimeout)
	defer cancel()
	res, err := s.Prowlarr.Sync(ctx)
	if err != nil {
		s.failProwlarr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
