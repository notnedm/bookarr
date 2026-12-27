package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/jobs"
	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/plex"
	"github.com/notnedm/bookarr/internal/store"
)

// secretMask stands in for stored secrets; sending it back keeps the value.
const secretMask = "********"

func maskSecret(v string) string {
	if v == "" {
		return ""
	}
	return secretMask
}

func unmaskSecret(v, stored string) string {
	if v == secretMask {
		return stored
	}
	return v
}

func (s *Server) registerSettingsRoutes(mux *http.ServeMux) {
	handle := func(pattern string, h http.HandlerFunc) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" /api/v1/settings/"+path, auth.Require(model.PermManageSettings, h))
	}
	handle("GET general", s.handleGetGeneral)
	handle("PUT general", s.handlePutGeneral)
	handle("POST general/regenerate-api-key", s.handleRegenerateAPIKey)
	mux.HandleFunc("GET /api/v1/settings/general/api-key", auth.Require(model.PermAdmin, s.handleGetAPIKey))
	handle("GET media-management", s.handleGetMediaManagement)
	handle("PUT media-management", s.handlePutMediaManagement)
	handle("GET metadata", s.handleGetMetadata)
	handle("PUT metadata", s.handlePutMetadata)
	handle("POST metadata/test", s.handleTestMetadata)
	handle("GET acquisition", s.handleGetAcquisition)
	handle("PUT acquisition", s.handlePutAcquisition)
	handle("GET conversion", s.handleGetConversion)
	handle("PUT conversion", s.handlePutConversion)
	handle("POST conversion/test", s.handleTestConversion)
	handle("GET plex", s.handleGetPlex)
	handle("PUT plex", s.handlePutPlex)
	handle("GET plex/servers", s.handlePlexServers)
	handle("GET indexers", s.handleListIndexers)
	handle("POST indexers", s.handleCreateIndexer)
	handle("PUT indexers/{id}", s.handleUpdateIndexer)
	handle("DELETE indexers/{id}", s.handleDeleteIndexer)
	handle("POST indexers/test", s.handleTestIndexer)
	handle("GET download-clients", s.handleListClients)
	handle("POST download-clients", s.handleCreateClient)
	handle("PUT download-clients/{id}", s.handleUpdateClient)
	handle("DELETE download-clients/{id}", s.handleDeleteClient)
	handle("POST download-clients/test", s.handleTestClient)
	handle("GET quality-profiles", s.handleListProfiles)
	handle("POST quality-profiles", s.handleCreateProfile)
	handle("PUT quality-profiles/{id}", s.handleUpdateProfile)
	handle("DELETE quality-profiles/{id}", s.handleDeleteProfile)
	handle("GET root-folders", s.handleListRootFolders)
	handle("POST root-folders", s.handleCreateRootFolder)
	handle("DELETE root-folders/{id}", s.handleDeleteRootFolder)
	handle("GET filesystem", s.handleFilesystem)
	handle("GET jobs", s.handleListJobs)
	handle("POST jobs/{name}/run", s.handleRunJob)
}

// respond writes v, or the failure err.
func (s *Server) respond(w http.ResponseWriter, r *http.Request, v any, err error) {
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// --- general ---------------------------------------------------------------

// generalDTO is the general section as the API returns it.
type generalDTO struct {
	store.General
	APIKey           string   `json:"apiKey,omitempty"`
	APIKeyEnvManaged bool     `json:"apiKeyEnvManaged,omitempty"`
	EnvManaged       []string `json:"envManaged"`
}

func (s *Server) generalDTO(v store.General) generalDTO {
	return generalDTO{General: v, APIKeyEnvManaged: s.Store.APIKeyEnvManaged(), EnvManaged: s.Store.EnvManaged("general")}
}

func (s *Server) handleGetGeneral(w http.ResponseWriter, r *http.Request) {
	general, err := s.Store.General(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := s.generalDTO(general)
	// The API key acts as the owner, so only admins may see it.
	if currentUser(r).Permissions.Has(model.PermAdmin) {
		var key string
		key, err = s.Store.APIKey(r.Context())
		d.APIKey = maskSecret(key)
	}
	s.respond(w, r, d, err)
}

func (s *Server) handleGetAPIKey(w http.ResponseWriter, r *http.Request) {
	key, err := s.Store.APIKey(r.Context())
	s.respond(w, r, map[string]string{"apiKey": key}, err)
}

func (s *Server) handlePutGeneral(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.General(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	oldDefaults := v.DefaultPermissions
	if !readBody(w, r, &v) {
		return
	}
	s.Store.ApplyEnv("general", &v)
	languages, ok := store.NormalizeLanguages(v.Languages)
	if !ok || len(languages) == 0 {
		writeError(w, http.StatusBadRequest, "languages must be a non-empty list of 2-letter codes")
		return
	}
	v.Languages = languages
	if v.DefaultPermissions&^allPermissions != 0 {
		writeError(w, http.StatusBadRequest, "invalid default permissions")
		return
	}
	// Non-admins may not add defaults they do not hold (admin included).
	// Flags that were already set can be sent back unchanged.
	actor := currentUser(r).Permissions
	if !actor.Has(model.PermAdmin) && v.DefaultPermissions&^oldDefaults&^actor != 0 {
		writeError(w, http.StatusForbidden, "you cannot grant permissions you do not have")
		return
	}
	s.respond(w, r, s.generalDTO(v), s.Store.SetGeneral(r.Context(), v))
}

func (s *Server) handleRegenerateAPIKey(w http.ResponseWriter, r *http.Request) {
	if !currentUser(r).Permissions.Has(model.PermAdmin) {
		writeError(w, http.StatusForbidden, "only admins can regenerate the API key")
		return
	}
	if s.Store.APIKeyEnvManaged() {
		writeError(w, http.StatusConflict, "API key is set by BOOKARR__AUTH__APIKEY")
		return
	}
	var b [16]byte
	rand.Read(b[:]) // never fails
	key := hex.EncodeToString(b[:])
	s.respond(w, r, map[string]string{"apiKey": key}, s.Store.SetAPIKey(r.Context(), key))
}

// --- media management, metadata, acquisition -------------------------------

type mediaManagementDTO struct {
	store.MediaManagement
	EnvManaged []string `json:"envManaged"`
}

func (s *Server) mediaManagementDTO(v store.MediaManagement) mediaManagementDTO {
	return mediaManagementDTO{v, s.Store.EnvManaged("mediaManagement")}
}

func (s *Server) handleGetMediaManagement(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.MediaManagement(r.Context())
	s.respond(w, r, s.mediaManagementDTO(v), err)
}

func (s *Server) handlePutMediaManagement(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.MediaManagement(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !readBody(w, r, &v) {
		return
	}
	s.Store.ApplyEnv("mediaManagement", &v)
	if !slices.Contains([]string{"hardlink", "copy", "move"}, v.ImportMode) {
		writeError(w, http.StatusBadRequest, "importMode must be hardlink, copy or move")
		return
	}
	for _, t := range []string{v.EbookFolder, v.EbookFile, v.AudiobookFolder, v.AudiobookFile} {
		if strings.TrimSpace(t) == "" {
			writeError(w, http.StatusBadRequest, "naming templates must not be empty")
			return
		}
	}
	s.respond(w, r, s.mediaManagementDTO(v), s.Store.SetMediaManagement(r.Context(), v))
}

type metadataDTO struct {
	store.MetadataSettings
	EnvManaged []string `json:"envManaged"`
}

// metadataDTO masks the secrets of v.
func (s *Server) metadataDTO(v store.MetadataSettings) metadataDTO {
	v.GoogleBooksAPIKey = maskSecret(v.GoogleBooksAPIKey)
	v.HardcoverAPIKey = maskSecret(v.HardcoverAPIKey)
	v.GoodreadsAPIKey = maskSecret(v.GoodreadsAPIKey)
	return metadataDTO{v, s.Store.EnvManaged("metadata")}
}

func (s *Server) handleGetMetadata(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Metadata(r.Context())
	s.respond(w, r, s.metadataDTO(v), err)
}

func (s *Server) handlePutMetadata(w http.ResponseWriter, r *http.Request) {
	old, err := s.Store.Metadata(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v := old
	if !readBody(w, r, &v) {
		return
	}
	v.GoogleBooksAPIKey = unmaskSecret(v.GoogleBooksAPIKey, old.GoogleBooksAPIKey)
	v.HardcoverAPIKey = unmaskSecret(v.HardcoverAPIKey, old.HardcoverAPIKey)
	v.GoodreadsAPIKey = unmaskSecret(v.GoodreadsAPIKey, old.GoodreadsAPIKey)
	s.Store.ApplyEnv("metadata", &v)
	if !slices.Contains([]string{"us", "uk", "ca", "au", "de", "fr", "it", "es", "in", "jp"}, v.AudibleRegion) {
		writeError(w, http.StatusBadRequest, "unknown Audible region")
		return
	}
	if err := s.Store.SetMetadata(r.Context(), v); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Metadata.SetConfig(metadata.Config(v))
	writeJSON(w, http.StatusOK, s.metadataDTO(v))
}

func (s *Server) handleTestMetadata(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider string `json:"provider"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if err := s.Metadata.Test(r.Context(), body.Provider); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type acquisitionDTO struct {
	store.Acquisition
	EnvManaged []string `json:"envManaged"`
}

func (s *Server) acquisitionDTO(v store.Acquisition) acquisitionDTO {
	return acquisitionDTO{v, s.Store.EnvManaged("acquisition")}
}

func (s *Server) handleGetAcquisition(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Acquisition(r.Context())
	s.respond(w, r, s.acquisitionDTO(v), err)
}

func (s *Server) handlePutAcquisition(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Acquisition(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !readBody(w, r, &v) {
		return
	}
	s.Store.ApplyEnv("acquisition", &v)
	// Upper bounds keep the durations below from overflowing.
	if v.QueuePollSeconds < 1 || v.QueuePollSeconds > 86400 || v.MissingSearchHours < 1 || v.MissingSearchHours > 8760 || v.MinSeeders < 0 {
		writeError(w, http.StatusBadRequest, "queuePollSeconds must be 1-86400, missingSearchHours 1-8760 and minSeeders not negative")
		return
	}
	if err := s.Store.SetAcquisition(r.Context(), v); err != nil {
		s.fail(w, r, err)
		return
	}
	for name, interval := range map[string]time.Duration{
		"queue":   time.Duration(v.QueuePollSeconds) * time.Second,
		"missing": time.Duration(v.MissingSearchHours) * time.Hour,
	} {
		if err := s.Jobs.SetInterval(name, interval); err != nil && !errors.Is(err, jobs.ErrUnknownJob) {
			s.fail(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, s.acquisitionDTO(v))
}

// --- plex ------------------------------------------------------------------

type plexSettingsDTO struct {
	MachineID  string   `json:"machineId"`
	ServerName string   `json:"serverName"`
	EnvManaged []string `json:"envManaged"`
}

func (s *Server) plexSettingsDTO(v store.Plex) plexSettingsDTO {
	return plexSettingsDTO{v.MachineID, v.ServerName, s.Store.EnvManaged("plex")}
}

type plexServerDTO struct {
	Name      string `json:"name"`
	MachineID string `json:"machineId"`
	Owned     bool   `json:"owned"`
}

func (s *Server) handleGetPlex(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Plex(r.Context())
	s.respond(w, r, s.plexSettingsDTO(v), err)
}

func (s *Server) plexServers(w http.ResponseWriter, r *http.Request) ([]plex.Server, bool) {
	token, ok := s.ownerToken(w, r)
	if !ok {
		return nil, false
	}
	servers, err := s.Plex.Servers(r.Context(), token)
	if err != nil {
		s.failUpstream(w, r, "Listing Plex servers failed", err)
		return nil, false
	}
	return servers, true
}

func (s *Server) handlePlexServers(w http.ResponseWriter, r *http.Request) {
	servers, ok := s.plexServers(w, r)
	if !ok {
		return
	}
	out := make([]plexServerDTO, len(servers))
	for i, v := range servers {
		out[i] = plexServerDTO{v.Name, v.MachineID, v.Owned}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutPlex(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MachineID string `json:"machineId"`
	}
	if !readBody(w, r, &body) {
		return
	}
	v, err := s.Store.Plex(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if slices.Contains(s.Store.EnvManaged("plex"), "machineId") {
		body.MachineID = v.MachineID
	}
	name := ""
	if body.MachineID != "" {
		servers, ok := s.plexServers(w, r)
		if !ok {
			return
		}
		i := slices.IndexFunc(servers, func(v plex.Server) bool { return v.MachineID == body.MachineID })
		if i < 0 {
			writeError(w, http.StatusBadRequest, "unknown Plex server")
			return
		}
		name = servers[i].Name
	}
	v.MachineID, v.ServerName = body.MachineID, name
	s.Store.ApplyEnv("plex", &v)
	s.respond(w, r, s.plexSettingsDTO(v), s.Store.SetPlex(r.Context(), v))
}

// --- jobs ------------------------------------------------------------------

func (s *Server) handleListJobs(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Jobs.List())
}

func (s *Server) handleRunJob(w http.ResponseWriter, r *http.Request) {
	err := s.Jobs.Trigger(r.PathValue("name"))
	switch {
	case errors.Is(err, jobs.ErrUnknownJob):
		writeError(w, http.StatusNotFound, "unknown job")
	case err != nil:
		s.fail(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
