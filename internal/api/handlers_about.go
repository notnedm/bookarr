package api

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
)

// registerShellRoutes registers the routes of slice Shell (§18.1).
func (s *Server) registerShellRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/badges", auth.RequireUser(s.handleBadges))
	mux.HandleFunc("GET /api/v1/settings/about", auth.Require(model.PermManageSettings, s.handleAbout))
	mux.HandleFunc("GET /api/v1/status/update", auth.Require(model.PermManageSettings, s.handleUpdateInfo))
}

type aboutDTO struct {
	Version           string     `json:"version"`
	Commit            string     `json:"commit"`
	GoVersion         string     `json:"goVersion"`
	OS                string     `json:"os"`
	Arch              string     `json:"arch"`
	StartedAt         time.Time  `json:"startedAt"`
	UptimeSeconds     int64      `json:"uptimeSeconds"`
	ConfigDir         string     `json:"configDir"`
	DatabaseSizeBytes int64      `json:"databaseSizeBytes"`
	TimeZone          string     `json:"timeZone"`
	CalibreVersion    string     `json:"calibreVersion"` // "" = calibre not found
	AuthMethods       []string   `json:"authMethods"`
	Update            updateInfo `json:"update"`
}

func (s *Server) handleAbout(w http.ResponseWriter, r *http.Request) {
	conversion, err := s.Store.Conversion(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// A missing converter is reported as no version, not as a failure.
	_, calibre, _ := s.Library.ConverterStatus(r.Context(), conversion)

	configDir, err := filepath.Abs(s.Config.DataDir)
	if err != nil {
		configDir = s.Config.DataDir
	}
	var size int64
	for _, name := range []string{"bookarr.db", "bookarr.db-wal"} {
		if info, err := os.Stat(filepath.Join(s.Config.DataDir, name)); err == nil {
			size += info.Size()
		}
	}
	writeJSON(w, http.StatusOK, aboutDTO{
		Version: s.Version, Commit: s.Commit,
		GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH,
		StartedAt: s.StartedAt, UptimeSeconds: int64(time.Since(s.StartedAt).Seconds()),
		ConfigDir: configDir, DatabaseSizeBytes: size, TimeZone: timeZone(),
		CalibreVersion: calibre, AuthMethods: s.authInfo(0).Methods,
		Update: s.updates.check(r.Context()),
	})
}

// timeZone names the process time zone: TZ, else the current abbreviation.
func timeZone() string {
	if tz := os.Getenv("TZ"); tz != "" {
		return tz
	}
	name, _ := time.Now().Zone()
	return name
}

func (s *Server) handleUpdateInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.updates.check(r.Context()))
}
