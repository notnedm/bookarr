package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/notnedm/bookarr/internal/acquisition"
	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func (s *Server) registerSeriesAcqRoutes(mux *http.ServeMux) {
	manage := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, auth.Require(model.PermManageLibrary, h))
	}
	manage("GET /api/v1/library/series/{id}/media/{mediaType}/releases", s.handleSeriesReleases)
	manage("POST /api/v1/library/series/{id}/media/{mediaType}/search", s.handleSeriesSearch)
	manage("POST /api/v1/library/series/{id}/media/{mediaType}/grab", s.handleSeriesGrab)
	manage("GET /api/v1/queue/{id}/files", s.handleQueueFiles)
	manage("POST /api/v1/queue/{id}/import/preview", s.handleQueueImportPreview)
	manage("POST /api/v1/queue/{id}/import", s.handleQueueImport)
}

// seriesMediaPath reads {id} and {mediaType} of an existing series, answering
// 400 or 404 itself.
func (s *Server) seriesMediaPath(w http.ResponseWriter, r *http.Request) (int64, model.MediaType, bool) {
	id, mt, ok := libraryMediaPath(w, r)
	if !ok {
		return 0, "", false
	}
	if _, err := s.Store.GetSeries(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return 0, "", false
	}
	return id, mt, true
}

func (s *Server) handleSeriesReleases(w http.ResponseWriter, r *http.Request) {
	id, mt, ok := s.seriesMediaPath(w, r)
	if !ok {
		return
	}
	releases, err := s.Acquisition.SearchSeries(r.Context(), id, mt)
	if err != nil {
		s.Logger.Warn("series search failed", "seriesId", id, "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, releases)
}

func (s *Server) handleSeriesSearch(w http.ResponseWriter, r *http.Request) {
	id, mt, ok := s.seriesMediaPath(w, r)
	if !ok {
		return
	}
	s.runBackground(backgroundSearchTimeout, func(ctx context.Context) {
		if err := s.Acquisition.AutoSearchSeries(ctx, id, mt); err != nil {
			s.Logger.Warn("automatic series search failed", "seriesId", id, "error", err)
		}
	})
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
}

func (s *Server) handleSeriesGrab(w http.ResponseWriter, r *http.Request) {
	id, mt, ok := s.seriesMediaPath(w, r)
	if !ok {
		return
	}
	var req struct {
		GUID      string `json:"guid"`
		IndexerID int64  `json:"indexerId"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.GUID == "" {
		writeError(w, http.StatusBadRequest, "guid is required")
		return
	}
	ctx := r.Context()
	downloadID, err := s.Acquisition.GrabSeriesCached(ctx, id, mt, req.IndexerID, req.GUID)
	switch {
	case errors.Is(err, acquisition.ErrReleaseExpired):
		writeError(w, http.StatusGone, "Release expired — search again")
		return
	case errors.Is(err, acquisition.ErrNoClient), errors.Is(err, acquisition.ErrNoBooks):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case errors.Is(err, acquisition.ErrClient):
		s.Logger.Warn("grab failed", "seriesId", id, "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	d, err := s.Store.GetDownload(ctx, downloadID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	dtos, err := s.downloadDTOs(ctx, []store.Download{*d})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dtos[0])
}

// manualImportError answers the errors of listing and importing a download.
func (s *Server) manualImportError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.fail(w, r, err)
	case errors.Is(err, acquisition.ErrNotImportable):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, library.ErrAssignment):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, acquisition.ErrClient):
		writeError(w, http.StatusBadGateway, err.Error())
	default:
		// Disk and library problems the manager has to act on.
		s.Logger.Warn("manual import failed", "path", r.URL.Path, "error", err)
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	}
}

func (s *Server) handleQueueFiles(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryPathID(w, r)
	if !ok {
		return
	}
	review, err := s.Acquisition.ReviewDownload(r.Context(), id)
	if err != nil {
		s.manualImportError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, review)
}

type importRequest struct {
	Assignments []library.Assignment `json:"assignments"`
	Skip        []string             `json:"skip"`
}

func readImportRequest(w http.ResponseWriter, r *http.Request) (int64, importRequest, bool) {
	var req importRequest
	id, ok := libraryPathID(w, r)
	if !ok {
		return 0, req, false
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return 0, req, false
	}
	return id, req, true
}

func (s *Server) handleQueueImportPreview(w http.ResponseWriter, r *http.Request) {
	id, req, ok := readImportRequest(w, r)
	if !ok {
		return
	}
	preview, err := s.Acquisition.PreviewImport(r.Context(), id, req.Assignments, req.Skip)
	if err != nil {
		s.manualImportError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleQueueImport(w http.ResponseWriter, r *http.Request) {
	id, req, ok := readImportRequest(w, r)
	if !ok {
		return
	}
	if len(req.Assignments) == 0 && len(req.Skip) == 0 {
		writeError(w, http.StatusBadRequest, "assignments are required")
		return
	}
	if err := s.Acquisition.ImportAssignments(context.WithoutCancel(r.Context()), id, req.Assignments, req.Skip); err != nil {
		s.manualImportError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
