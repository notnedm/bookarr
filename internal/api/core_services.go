package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/acquisition"
	"github.com/notnedm/bookarr/internal/downloadclient"
	"github.com/notnedm/bookarr/internal/indexer"
	"github.com/notnedm/bookarr/internal/irc"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/parser"
	"github.com/notnedm/bookarr/internal/store"
)

const serviceTestTimeout = 30 * time.Second

// writeTest answers a connection test: 204, or 400 with the reason.
func writeTest(w http.ResponseWriter, err error) {
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- indexers --------------------------------------------------------------

type indexerDTO struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	BaseURL    string `json:"baseUrl"`
	APIKey     string `json:"apiKey"`
	Categories []int  `json:"categories"`
	Enabled    bool   `json:"enabled"`
	Priority   int    `json:"priority"`
	ManagedBy  string `json:"managedBy"`  // read-only, "" or "prowlarr"
	ProwlarrID int64  `json:"prowlarrId"` // read-only
	// DownloadClientID is the client the indexer's releases must use; 0 = any.
	DownloadClientID int64            `json:"downloadClientId"`
	IRC              *model.IRCSource `json:"irc,omitempty"` // kind irc only
}

func toIndexerDTO(i store.Indexer) indexerDTO {
	if i.Categories == nil {
		i.Categories = []int{}
	}
	var src *model.IRCSource
	if i.IRC != nil {
		masked := *i.IRC
		masked.Password, masked.ServerPassword = maskSecret(masked.Password), maskSecret(masked.ServerPassword)
		masked.ChannelKey = maskSecret(masked.ChannelKey)
		src = &masked
	}
	return indexerDTO{i.ID, i.Name, i.Kind, i.BaseURL, maskSecret(i.APIKey), i.Categories, i.Enabled, i.Priority,
		i.ManagedBy, i.ProwlarrID, i.DownloadClientID, src}
}

func (d indexerDTO) row(apiKey string) store.Indexer {
	return store.Indexer{
		ID: d.ID, Name: strings.TrimSpace(d.Name), Kind: d.Kind, BaseURL: strings.TrimSpace(d.BaseURL),
		APIKey: apiKey, Categories: d.Categories, Enabled: d.Enabled, Priority: d.Priority,
		DownloadClientID: d.DownloadClientID, IRC: d.IRC,
	}
}

func checkIndexer(i store.Indexer) string {
	switch {
	case i.Name == "":
		return "name is required"
	case i.Kind == kindIRC:
		return checkIRC(i.IRC)
	case i.Kind != "prowlarr" && i.Kind != "torznab" && i.Kind != "newznab":
		return "kind must be prowlarr, torznab, newznab or irc"
	case i.APIKey == secretMask:
		return "enter the API key"
	}
	if u, err := url.Parse(i.BaseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "baseUrl must be an http(s) URL"
	}
	return ""
}

func (s *Server) handleListIndexers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.ListIndexers(r.Context())
	out := make([]indexerDTO, len(rows))
	for i, row := range rows {
		out[i] = toIndexerDTO(row)
	}
	s.respond(w, r, out, err)
}

func (s *Server) handleCreateIndexer(w http.ResponseWriter, r *http.Request) {
	d := indexerDTO{Enabled: true}
	if !readBody(w, r, &d) {
		return
	}
	row := d.row(d.APIKey)
	row.ID = 0
	prepareIndexer(&row, nil)
	if msg := checkIndexer(row); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if !s.checkIndexerClient(w, r, row) {
		return
	}
	if err := s.Store.CreateIndexer(r.Context(), &row); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toIndexerDTO(row))
}

func (s *Server) handleUpdateIndexer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	old, err := s.Store.GetIndexer(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := toIndexerDTO(*old)
	d.Categories = slices.Clone(d.Categories) // decoding reuses the array
	if !readBody(w, r, &d) {
		return
	}
	row := d.row(unmaskSecret(d.APIKey, old.APIKey))
	row.ID, row.ManagedBy, row.ProwlarrID, row.CreatedAt = id, old.ManagedBy, old.ProwlarrID, old.CreatedAt
	if old.ManagedBy != "" {
		if d.Name != old.Name || d.Kind != old.Kind || d.BaseURL != old.BaseURL || row.APIKey != old.APIKey ||
			!slices.Equal(d.Categories, old.Categories) {
			writeError(w, http.StatusConflict, "Managed by Prowlarr")
			return
		}
		row = *old
		row.Enabled, row.Priority, row.DownloadClientID = d.Enabled, d.Priority, d.DownloadClientID
		// A sync may have changed the kind under a chosen client; only a new
		// choice is checked, so the indexer can still be switched off.
		if row.DownloadClientID != old.DownloadClientID && !s.checkIndexerClient(w, r, row) {
			return
		}
	} else {
		prepareIndexer(&row, old)
		if msg := checkIndexer(row); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
		if !s.checkIndexerClient(w, r, row) {
			return
		}
	}
	s.respond(w, r, toIndexerDTO(row), s.Store.UpdateIndexer(r.Context(), &row))
}

func (s *Server) handleDeleteIndexer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	old, err := s.Store.GetIndexer(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if old.ManagedBy != "" {
		writeError(w, http.StatusConflict, "Managed by Prowlarr")
		return
	}
	if err := s.Store.DeleteIndexer(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestIndexer(w http.ResponseWriter, r *http.Request) {
	var d indexerDTO
	if !readBody(w, r, &d) {
		return
	}
	if d.Kind == kindIRC {
		s.testIRCIndexer(w, r, d)
		return
	}
	if d.APIKey == secretMask && d.ID != 0 {
		old, err := s.Store.GetIndexer(r.Context(), d.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		d.APIKey = old.APIKey
	}
	if d.APIKey == secretMask {
		d.APIKey = ""
	}
	ctx, cancel := context.WithTimeout(r.Context(), serviceTestTimeout)
	defer cancel()
	writeTest(w, indexer.Test(ctx, s.HTTPClient, indexer.Config{
		ID: d.ID, Name: d.Name, Kind: d.Kind, BaseURL: strings.TrimSpace(d.BaseURL), APIKey: d.APIKey, Categories: d.Categories,
	}))
}

// --- download clients ------------------------------------------------------

type clientDTO struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	Host           string `json:"host"`
	Port           int    `json:"port"`
	UseTLS         bool   `json:"useTls"`
	URLBase        string `json:"urlBase"`
	Username       string `json:"username"`
	Password       string `json:"password"`
	APIKey         string `json:"apiKey"`
	Label          string `json:"label"`
	DownloadDir    string `json:"downloadDir"`
	RemotePath     string `json:"remotePath"`
	LocalPath      string `json:"localPath"`
	Enabled        bool   `json:"enabled"`
	Priority       int    `json:"priority"`
	RemoveOnImport bool   `json:"removeOnImport"`
	ManagedBy      string `json:"managedBy"` // read-only, "" or "env"
	EnvKey         string `json:"envKey"`    // read-only, <ID> of an env-managed client
}

func toClientDTO(c store.DownloadClient) clientDTO {
	return clientDTO{c.ID, c.Name, c.Kind, c.Host, c.Port, c.UseTLS, c.URLBase, c.Username, maskSecret(c.Password),
		maskSecret(c.APIKey), c.Label, c.DownloadDir, c.RemotePath, c.LocalPath, c.Enabled, c.Priority, c.RemoveOnImport,
		c.ManagedBy, c.EnvKey}
}

// row converts d, with the secrets resolved by the caller.
func (d clientDTO) row(password, apiKey string) store.DownloadClient {
	label := strings.TrimSpace(d.Label)
	if label == "" {
		label = "bookarr"
	}
	if d.Kind == downloadclient.KindIRC {
		// Built in: there is no server to reach.
		dir := strings.TrimSpace(d.DownloadDir)
		if dir != "" {
			dir = filepath.Clean(dir)
		}
		return store.DownloadClient{
			ID: d.ID, Name: strings.TrimSpace(d.Name), Kind: d.Kind, Label: downloadclient.DefaultLabel, DownloadDir: dir,
			Enabled: d.Enabled, Priority: d.Priority, RemoveOnImport: d.RemoveOnImport,
		}
	}
	return store.DownloadClient{
		ID: d.ID, Name: strings.TrimSpace(d.Name), Kind: d.Kind, Host: strings.TrimSpace(d.Host), Port: d.Port,
		UseTLS: d.UseTLS, URLBase: d.URLBase, Username: d.Username, Password: password, APIKey: apiKey, Label: label,
		DownloadDir: d.DownloadDir, RemotePath: d.RemotePath, LocalPath: d.LocalPath, Enabled: d.Enabled,
		Priority: d.Priority, RemoveOnImport: d.RemoveOnImport,
	}
}

func (s *Server) newDownloadClient(c store.DownloadClient) (downloadclient.Client, error) {
	if c.Kind == downloadclient.KindIRC {
		switch {
		case !filepath.IsAbs(c.DownloadDir):
			return nil, errors.New("downloadDir must be an absolute path")
		case s.IRC == nil:
			return nil, errNoIRC
		}
		return s.IRC.Client(irc.ClientConfig{
			ID: c.ID, Name: c.Name, DownloadDir: c.DownloadDir, Source: acquisition.IRCSources(s.Store),
		}), nil
	}
	return downloadclient.New(downloadclient.Config{
		ID: c.ID, Name: c.Name, Kind: c.Kind, Host: c.Host, Port: c.Port, UseTLS: c.UseTLS, URLBase: c.URLBase,
		Username: c.Username, Password: c.Password, APIKey: c.APIKey, Label: c.Label, DownloadDir: c.DownloadDir,
	}, s.HTTPClient)
}

// checkClient validates a client before it is stored.
func (s *Server) checkClient(c store.DownloadClient) string {
	switch {
	case c.Name == "":
		return "name is required"
	case c.Kind == downloadclient.KindIRC: // no port or credentials
	case c.Port < 1 || c.Port > 65535:
		return "port must be 1-65535"
	case c.Password == secretMask:
		return "enter the password"
	case c.APIKey == secretMask:
		return "enter the API key"
	case c.Kind == "sabnzbd" && c.APIKey == "":
		return "apiKey is required"
	}
	if _, err := s.newDownloadClient(c); err != nil {
		return err.Error()
	}
	return ""
}

func (s *Server) handleListClients(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.ListDownloadClients(r.Context())
	out := make([]clientDTO, len(rows))
	for i, row := range rows {
		out[i] = toClientDTO(row)
	}
	s.respond(w, r, out, err)
}

func (s *Server) handleCreateClient(w http.ResponseWriter, r *http.Request) {
	d := clientDTO{Enabled: true}
	if !readBody(w, r, &d) {
		return
	}
	row := d.row(d.Password, d.APIKey)
	row.ID = 0
	if msg := s.checkClient(row); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.Store.CreateDownloadClient(r.Context(), &row); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toClientDTO(row))
}

func (s *Server) handleUpdateClient(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	old, err := s.Store.GetDownloadClient(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := toClientDTO(*old)
	if !readBody(w, r, &d) {
		return
	}
	row := d.row(unmaskSecret(d.Password, old.Password), unmaskSecret(d.APIKey, old.APIKey))
	row.ID, row.ManagedBy, row.EnvKey, row.CreatedAt = id, old.ManagedBy, old.EnvKey, old.CreatedAt
	if old.ManagedBy != "" {
		// Everything but enabled must come back unchanged.
		want := toClientDTO(*old)
		want.Enabled = d.Enabled
		if row.Password == old.Password {
			d.Password = want.Password
		}
		if row.APIKey == old.APIKey {
			d.APIKey = want.APIKey
		}
		d.ID, d.ManagedBy, d.EnvKey = want.ID, want.ManagedBy, want.EnvKey
		if d != want {
			writeError(w, http.StatusConflict, "Managed by environment variables")
			return
		}
		row = *old
		row.Enabled = d.Enabled
	} else if msg := s.checkClient(row); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	s.respond(w, r, toClientDTO(row), s.Store.UpdateDownloadClient(r.Context(), &row))
}

func (s *Server) handleDeleteClient(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	old, err := s.Store.GetDownloadClient(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if old.ManagedBy != "" {
		writeError(w, http.StatusConflict, "Managed by environment variables")
		return
	}
	if err := s.Store.DeleteDownloadClient(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestClient(w http.ResponseWriter, r *http.Request) {
	var d clientDTO
	if !readBody(w, r, &d) {
		return
	}
	if (d.Password == secretMask || d.APIKey == secretMask) && d.ID != 0 {
		old, err := s.Store.GetDownloadClient(r.Context(), d.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		d.Password, d.APIKey = unmaskSecret(d.Password, old.Password), unmaskSecret(d.APIKey, old.APIKey)
	}
	if d.Password == secretMask {
		d.Password = ""
	}
	if d.APIKey == secretMask {
		d.APIKey = ""
	}
	client, err := s.newDownloadClient(d.row(d.Password, d.APIKey))
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), serviceTestTimeout)
		defer cancel()
		err = client.Test(ctx)
	}
	writeTest(w, err)
}

// --- quality profiles ------------------------------------------------------

type profileDTO struct {
	ID             int64           `json:"id"`
	Name           string          `json:"name"`
	MediaType      model.MediaType `json:"mediaType"`
	Formats        []string        `json:"formats"`
	CutoffFormat   string          `json:"cutoffFormat"`
	MinBitrateKbps int             `json:"minBitrateKbps"`
	Languages      []string        `json:"languages"`
	MinSizeMB      int64           `json:"minSizeMb"`
	MaxSizeMB      int64           `json:"maxSizeMb"`
	RejectAbridged bool            `json:"rejectAbridged"`
	UpgradeAllowed bool            `json:"upgradeAllowed"`
	IsDefault      bool            `json:"isDefault"`
}

func toProfileDTO(p store.QualityProfile) profileDTO {
	if p.Formats == nil {
		p.Formats = []string{}
	}
	if p.Languages == nil {
		p.Languages = []string{}
	}
	return profileDTO{p.ID, p.Name, p.MediaType, p.Formats, p.CutoffFormat, p.MinBitrateKbps, p.Languages,
		p.MinSizeMB, p.MaxSizeMB, p.RejectAbridged, p.UpgradeAllowed, p.IsDefault}
}

// profile validates d and converts it to a row.
func (d profileDTO) profile() (store.QualityProfile, string) {
	p := store.QualityProfile{
		ID: d.ID, Name: strings.TrimSpace(d.Name), MediaType: d.MediaType, CutoffFormat: strings.ToLower(d.CutoffFormat),
		MinBitrateKbps: d.MinBitrateKbps, MinSizeMB: d.MinSizeMB, MaxSizeMB: d.MaxSizeMB,
		RejectAbridged: d.RejectAbridged, UpgradeAllowed: d.UpgradeAllowed, IsDefault: d.IsDefault,
	}
	switch {
	case p.Name == "":
		return p, "name is required"
	case !p.MediaType.Valid():
		return p, "mediaType must be ebook or audiobook"
	case len(d.Formats) == 0:
		return p, "at least one format is required"
	case p.MinBitrateKbps < 0 || p.MinSizeMB < 0 || p.MaxSizeMB < 0 || (p.MaxSizeMB > 0 && p.MaxSizeMB < p.MinSizeMB):
		return p, "invalid bitrate or size limits"
	}
	for _, f := range d.Formats {
		f = strings.ToLower(f)
		if format, mt, ok := parser.FormatFromPath("x." + f); !ok || format != f || mt != p.MediaType {
			return p, "unsupported " + string(p.MediaType) + " format " + f
		}
		if !slices.Contains(p.Formats, f) {
			p.Formats = append(p.Formats, f)
		}
	}
	if p.CutoffFormat == "" {
		p.CutoffFormat = p.Formats[0]
	}
	if !slices.Contains(p.Formats, p.CutoffFormat) {
		return p, "cutoffFormat must be one of the formats"
	}
	languages, ok := store.NormalizeLanguages(d.Languages)
	if !ok {
		return p, "languages must be 2-letter codes"
	}
	p.Languages = languages
	return p, ""
}

func (s *Server) handleListProfiles(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.ListQualityProfiles(r.Context())
	out := make([]profileDTO, len(rows))
	for i, row := range rows {
		out[i] = toProfileDTO(row)
	}
	s.respond(w, r, out, err)
}

// defaultProfileID is the id of the flagged default of mt, or 0.
func (s *Server) defaultProfileID(ctx context.Context, mt model.MediaType) (int64, error) {
	rows, err := s.Store.ListQualityProfiles(ctx)
	for _, p := range rows {
		if p.MediaType == mt && p.IsDefault {
			return p.ID, nil
		}
	}
	return 0, err
}

func (s *Server) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	var d profileDTO
	if !readBody(w, r, &d) {
		return
	}
	p, msg := d.profile()
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	p.ID = 0
	current, err := s.defaultProfileID(r.Context(), p.MediaType)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.IsDefault = p.IsDefault || current == 0
	if err := s.Store.CreateQualityProfile(r.Context(), &p); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toProfileDTO(p))
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	old, err := s.Store.GetQualityProfile(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := toProfileDTO(*old)
	if !readBody(w, r, &d) {
		return
	}
	p, msg := d.profile()
	if msg == "" && p.MediaType != old.MediaType {
		msg = "the media type of a profile cannot be changed"
	}
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	p.ID = id
	// The default moves only by choosing another one.
	p.IsDefault = p.IsDefault || old.IsDefault
	s.respond(w, r, toProfileDTO(p), s.Store.UpdateQualityProfile(r.Context(), &p))
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	p, err := s.Store.GetQualityProfile(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	used, err := s.Store.QualityProfileInUse(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if used {
		writeError(w, http.StatusConflict, "the profile is in use")
		return
	}
	rows, err := s.Store.ListQualityProfiles(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	i := slices.IndexFunc(rows, func(o store.QualityProfile) bool { return o.ID != id && o.MediaType == p.MediaType })
	if i < 0 {
		writeError(w, http.StatusConflict, "the last "+string(p.MediaType)+" profile cannot be deleted")
		return
	}
	if err := s.Store.DeleteQualityProfile(ctx, id); err != nil {
		s.fail(w, r, err)
		return
	}
	if p.IsDefault {
		rows[i].IsDefault = true
		if err := s.Store.UpdateQualityProfile(ctx, &rows[i]); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
