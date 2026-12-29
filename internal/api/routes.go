package api

import (
	"cmp"
	"net/http"

	"github.com/notnedm/bookarr/internal/config"
)

func (s *Server) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/status", s.handleStatus)

	s.registerAuthRoutes(mux)
	s.registerDiscoverRoutes(mux)
	s.registerRequestRoutes(mux)
	s.registerUserRoutes(mux)
	s.registerSettingsRoutes(mux)
	s.registerLibraryRoutes(mux)
	s.registerActivityRoutes(mux)
	s.registerFileRoutes(mux)
	s.registerProwlarrRoutes(mux)
	s.registerOIDCRoutes(mux)
	s.registerLiveRoutes(mux)
	s.registerSeriesRoutes(mux)
	s.registerShelfRoutes(mux)
	s.registerShellRoutes(mux)
	s.registerNotifyRoutes(mux)
	s.registerManualDownloadRoutes(mux)
	s.registerPreviewRoutes(mux)
	s.registerRenameRoutes(mux)
	s.registerListenRoutes(mux)
	s.registerUploadRoutes(mux)
	s.registerHiddenRoutes(mux)
	s.registerHistoryActionRoutes(mux)
	s.registerKoboDeviceRoutes(mux)

	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
}

type statusResponse struct {
	Version        string   `json:"version"`
	Commit         string   `json:"commit"`
	Initialized    bool     `json:"initialized"`
	AppTitle       string   `json:"appTitle"`
	PlexConfigured bool     `json:"plexConfigured"`
	Languages      []string `json:"languages"` // default search languages
	Auth           authInfo `json:"auth"`
}

// authInfo tells the login page what to offer.
type authInfo struct {
	Method           string   `json:"method"`
	Methods          []string `json:"methods"`
	OIDCProviderName string   `json:"oidcProviderName"`
	OIDCAutoRedirect bool     `json:"oidcAutoRedirect"`
	SetupRequired    bool     `json:"setupRequired"`
}

func (s *Server) authInfo(users int) authInfo {
	a := authInfo{
		Method:           cmp.Or(s.Config.Auth.Method, config.MethodPlex),
		Methods:          s.Config.Auth.Methods,
		OIDCProviderName: s.Config.OIDC.ProviderName,
		OIDCAutoRedirect: s.Config.OIDC.AutoRedirect,
	}
	if len(a.Methods) == 0 {
		a.Methods = []string{a.Method}
	}
	a.SetupRequired = users == 0 && a.Method == config.MethodLocal
	return a
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	users, err := s.Store.CountUsers(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	general, err := s.Store.General(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	plex, err := s.Store.Plex(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, statusResponse{
		Version:        s.Version,
		Commit:         s.Commit,
		Initialized:    users > 0,
		AppTitle:       general.AppTitle,
		PlexConfigured: plex.MachineID != "",
		Languages:      append([]string{}, general.Languages...), // never null
		Auth:           s.authInfo(users),
	})
}
