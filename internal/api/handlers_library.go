package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/notnedm/bookarr/internal/acquisition"
	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const (
	backgroundSearchTimeout = 10 * time.Minute
	bookHistoryLimit        = 250
)

func (s *Server) registerLibraryRoutes(mux *http.ServeMux) {
	manage := func(h http.HandlerFunc) http.HandlerFunc { return auth.Require(model.PermManageLibrary, h) }

	mux.HandleFunc("GET /api/v1/library", auth.RequireUser(s.handleLibraryList))
	mux.HandleFunc("POST /api/v1/library", manage(s.handleLibraryAdd))
	mux.HandleFunc("GET /api/v1/library/{id}", auth.RequireUser(s.handleLibraryGet))
	mux.HandleFunc("DELETE /api/v1/library/{id}", manage(s.handleLibraryDelete))
	mux.HandleFunc("POST /api/v1/library/{id}/refresh", manage(s.handleLibraryRefresh))
	mux.HandleFunc("PUT /api/v1/library/{id}/media/{mediaType}", manage(s.handleMediaUpdate))
	mux.HandleFunc("GET /api/v1/library/{id}/media/{mediaType}/releases", manage(s.handleMediaReleases))
	mux.HandleFunc("POST /api/v1/library/{id}/media/{mediaType}/search", manage(s.handleMediaSearch))
	mux.HandleFunc("POST /api/v1/library/{id}/media/{mediaType}/grab", manage(s.handleMediaGrab))
	mux.HandleFunc("GET /api/v1/library/{id}/media/{mediaType}/download",
		auth.Require(model.PermDownload, s.handleMediaDownload))
	mux.HandleFunc("POST /api/v1/library/{id}/media/{mediaType}/convert",
		auth.Require(model.PermDownload, s.handleEnqueueConversion))
	mux.HandleFunc("GET /api/v1/library/{id}/history", manage(s.handleLibraryHistory))
	mux.HandleFunc("GET /api/v1/library/import/unmapped", manage(s.handleUnmapped))
	mux.HandleFunc("DELETE /api/v1/library/import/unmapped", manage(s.handleDeleteUnmapped))
	mux.HandleFunc("POST /api/v1/library/import", manage(s.handleLibraryImport))
}

// libraryPathID reads the {id} path value, answering 400 when it is invalid.
func libraryPathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid id")
		return 0, false
	}
	return id, true
}

// libraryMediaPath reads {id} and {mediaType}, answering 400 when invalid.
func libraryMediaPath(w http.ResponseWriter, r *http.Request) (int64, model.MediaType, bool) {
	id, ok := libraryPathID(w, r)
	if !ok {
		return 0, "", false
	}
	mt := model.MediaType(r.PathValue("mediaType"))
	if !mt.Valid() {
		writeError(w, http.StatusBadRequest, "invalid media type")
		return 0, "", false
	}
	return id, mt, true
}

// libraryMedia resolves the media row addressed by the path, answering 400 or
// 404 itself.
func (s *Server) libraryMedia(w http.ResponseWriter, r *http.Request) (*store.BookMedia, bool) {
	id, mt, ok := libraryMediaPath(w, r)
	if !ok {
		return nil, false
	}
	m, err := s.Store.GetBookMedia(r.Context(), id, mt)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	return m, true
}

func (s *Server) writeBook(w http.ResponseWriter, r *http.Request, bookID int64) {
	u, _ := auth.UserFrom(r.Context())
	dto, err := s.bookDTOByID(r.Context(), bookID, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// lookupWork fetches metadata for foreignID, answering 404 or 502 itself.
func (s *Server) lookupWork(w http.ResponseWriter, r *http.Request, foreignID string, pins model.ProviderIDs) (*model.Work, bool) {
	work, err := s.Metadata.GetPinned(r.Context(), foreignID, pins)
	if errors.Is(err, metadata.ErrNotFound) {
		writeError(w, http.StatusNotFound, "book not found")
		return nil, false
	}
	if err != nil {
		s.Logger.Error("metadata lookup failed", "foreignId", foreignID, "error", err)
		writeError(w, http.StatusBadGateway, "metadata lookup failed")
		return nil, false
	}
	return work, true
}

// startSearch runs an automatic search that outlives the request.
func (s *Server) startSearch(mediaID int64) {
	s.runBackground(backgroundSearchTimeout, func(ctx context.Context) {
		if _, err := s.Acquisition.AutoSearch(ctx, mediaID); err != nil {
			s.Logger.Warn("automatic search failed", "mediaId", mediaID, "error", err)
		}
	})
}

func (s *Server) handleLibraryList(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	q := r.URL.Query()
	f := store.LibraryFilter{
		MediaType:     model.MediaType(q.Get("mediaType")),
		Status:        q.Get("status"),
		Query:         q.Get("q"),
		Sort:          q.Get("sort"),
		AvailableOnly: !u.Permissions.Has(model.PermManageLibrary),
	}
	f.Limit, f.Offset = pageParams(r)
	if f.MediaType != "" && !f.MediaType.Valid() {
		writeError(w, http.StatusBadRequest, "invalid media type")
		return
	}
	switch f.Status {
	case "", "all", string(store.MediaAvailable), string(store.MediaMissing), string(store.MediaDownloading):
	default:
		writeError(w, http.StatusBadRequest, "invalid status")
		return
	}
	switch f.Sort {
	case "", "title", "added", "author":
	default:
		writeError(w, http.StatusBadRequest, "invalid sort")
		return
	}
	if v := q.Get("monitored"); v != "" {
		monitored, err := strconv.ParseBool(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid monitored value")
			return
		}
		f.Monitored = &monitored
	}
	books, total, err := s.Store.ListLibrary(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	results, err := s.libraryDTOs(r.Context(), books, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, model.Page[model.BookDTO]{Results: results, Total: total})
}

func (s *Server) handleLibraryAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ForeignID   string            `json:"foreignId"`
		ProviderIDs model.ProviderIDs `json:"providerIds"`
		MediaTypes  []model.MediaType `json:"mediaTypes"`
		Monitored   bool              `json:"monitored"`
		Search      bool              `json:"search"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.ForeignID == "" || len(req.MediaTypes) == 0 {
		writeError(w, http.StatusBadRequest, "foreignId and mediaTypes are required")
		return
	}
	for _, mt := range req.MediaTypes {
		if !mt.Valid() {
			writeError(w, http.StatusBadRequest, "invalid media type")
			return
		}
	}
	ctx := r.Context()
	settings, err := s.Store.Acquisition(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	work, ok := s.lookupWork(w, r, req.ForeignID, req.ProviderIDs)
	if !ok {
		return
	}
	bookID, err := s.Library.AddBook(ctx, work, req.MediaTypes, req.Monitored)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if req.Search && settings.SearchOnAdd {
		media, err := s.Store.MediaByBookIDs(ctx, []int64{bookID})
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, m := range media[bookID] {
			// Anything already on disk or on its way needs no search.
			for _, mt := range req.MediaTypes {
				if m.MediaType == mt && m.Status == store.MediaMissing {
					s.startSearch(m.ID)
					break
				}
			}
		}
	}
	s.writeBook(w, r, bookID)
}

func (s *Server) handleLibraryGet(w http.ResponseWriter, r *http.Request) {
	if id, ok := libraryPathID(w, r); ok {
		s.writeBook(w, r, id)
	}
}

func (s *Server) handleLibraryDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryPathID(w, r)
	if !ok {
		return
	}
	deleteFiles, _ := strconv.ParseBool(r.URL.Query().Get("deleteFiles"))
	if err := s.Library.DeleteBook(r.Context(), id, deleteFiles); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLibraryRefresh(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryPathID(w, r)
	if !ok {
		return
	}
	err := s.Library.RefreshBook(r.Context(), id)
	switch {
	case errors.Is(err, metadata.ErrNotFound):
		writeError(w, http.StatusNotFound, "book no longer known to the metadata providers")
	case err != nil:
		s.fail(w, r, err)
	default:
		s.writeBook(w, r, id)
	}
}

// handleMediaUpdate changes the given fields of a media, creating it first
// when the book does not have this media type yet.
func (s *Server) handleMediaUpdate(w http.ResponseWriter, r *http.Request) {
	id, mt, ok := libraryMediaPath(w, r)
	if !ok {
		return
	}
	var req struct {
		Monitored        *bool  `json:"monitored"`
		QualityProfileID *int64 `json:"qualityProfileId"`
		RootFolderID     *int64 `json:"rootFolderId"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	if req.QualityProfileID != nil && *req.QualityProfileID != 0 {
		p, err := s.Store.GetQualityProfile(ctx, *req.QualityProfileID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
		if err != nil || p.MediaType != mt {
			writeError(w, http.StatusBadRequest, "invalid quality profile")
			return
		}
	}
	if req.RootFolderID != nil && *req.RootFolderID != 0 {
		f, err := s.Store.GetRootFolder(ctx, *req.RootFolderID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
		if err != nil || f.MediaType != mt {
			writeError(w, http.StatusBadRequest, "invalid root folder")
			return
		}
	}

	m, err := s.Store.GetBookMedia(ctx, id, mt)
	if errors.Is(err, store.ErrNotFound) {
		var book *store.Book
		if book, err = s.Store.GetBook(ctx, id); err == nil {
			work := workFromBook(*book)
			if _, err = s.Library.AddBook(ctx, &work, []model.MediaType{mt}, false); err == nil {
				m, err = s.Store.GetBookMedia(ctx, id, mt)
			}
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if req.Monitored != nil {
		m.Monitored = *req.Monitored
	}
	if req.QualityProfileID != nil {
		m.QualityProfileID = *req.QualityProfileID
	}
	if req.RootFolderID != nil {
		m.RootFolderID = *req.RootFolderID
	}
	if err := s.Store.UpdateMediaSettings(ctx, m.ID, m.Monitored, m.QualityProfileID, m.RootFolderID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeBook(w, r, id)
}

func (s *Server) handleMediaReleases(w http.ResponseWriter, r *http.Request) {
	m, ok := s.libraryMedia(w, r)
	if !ok {
		return
	}
	s.writeReleases(w, r, func(partial func([]model.ReleaseDTO)) ([]model.ReleaseDTO, error) {
		return s.Acquisition.Search(r.Context(), m.ID, partial)
	}, "mediaId", m.ID)
}

// writeReleases answers an interactive release search: with ?stream=1 as NDJSON
// model.ReleaseProgress lines while indexers answer, else as one array.
func (s *Server) writeReleases(w http.ResponseWriter, r *http.Request,
	search func(partial func([]model.ReleaseDTO)) ([]model.ReleaseDTO, error), logArgs ...any,
) {
	var partial func([]model.ReleaseDTO)
	streaming := false
	rc := http.NewResponseController(w)
	send := func(line model.ReleaseProgress) {
		if !streaming {
			streaming = true
			h := w.Header()
			h.Set("Content-Type", "application/x-ndjson")
			h.Set("Cache-Control", "no-store")
			h.Set("X-Accel-Buffering", "no") // nginx would hold lines back
			// The write deadline must not outlive the response on a reused connection.
			h.Set("Connection", "close")
		}
		if line.Releases == nil {
			line.Releases = []model.ReleaseDTO{}
		}
		// A failed write means the client left, which cancels the search.
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
		_ = json.NewEncoder(w).Encode(line)
		_ = rc.Flush()
	}
	stream := r.URL.Query().Get("stream") == "1"
	if stream {
		partial = func(releases []model.ReleaseDTO) { send(model.ReleaseProgress{Releases: releases}) }
	}
	releases, err := search(partial)
	switch {
	case err != nil:
		s.Logger.Warn("release search failed", append(logArgs, "error", err)...)
		if streaming {
			send(model.ReleaseProgress{Error: err.Error()})
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
	case stream:
		send(model.ReleaseProgress{Releases: releases, Done: true})
	case releases == nil:
		writeJSON(w, http.StatusOK, []model.ReleaseDTO{})
	default:
		writeJSON(w, http.StatusOK, releases)
	}
}

func (s *Server) handleMediaSearch(w http.ResponseWriter, r *http.Request) {
	m, ok := s.libraryMedia(w, r)
	if !ok {
		return
	}
	s.startSearch(m.ID)
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
}

func (s *Server) handleMediaGrab(w http.ResponseWriter, r *http.Request) {
	m, ok := s.libraryMedia(w, r)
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
	downloadID, err := s.Acquisition.GrabCached(ctx, m.ID, req.IndexerID, req.GUID)
	switch {
	case errors.Is(err, acquisition.ErrReleaseExpired):
		writeError(w, http.StatusGone, "Release expired — search again")
		return
	case errors.Is(err, acquisition.ErrNoClient):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case errors.Is(err, acquisition.ErrClient):
		s.Logger.Warn("grab failed", "mediaId", m.ID, "error", err)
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

func (s *Server) handleMediaDownload(w http.ResponseWriter, r *http.Request) {
	if m, ok := s.libraryMedia(w, r); ok {
		s.serveDownload(w, r,
			func(w http.ResponseWriter) { s.Library.ServeMedia(w, r, m.ID) },
			func(ctx context.Context, userID int64) error { return s.Store.RecordMediaDownload(ctx, userID, m.ID) })
	}
}

// handleLibraryHistory also serves deleted books: history outlives them.
func (s *Server) handleLibraryHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryPathID(w, r)
	if !ok {
		return
	}
	events, _, err := s.Store.ListHistory(r.Context(), store.HistoryFilter{BookID: id, Limit: bookHistoryLimit})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	dtos, err := s.historyDTOs(r.Context(), events)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dtos)
}

func (s *Server) handleUnmapped(w http.ResponseWriter, r *http.Request) {
	folders, err := s.Library.Unmapped(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, folders)
}

func (s *Server) handleDeleteUnmapped(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	files, size, err := s.Library.DeleteUnmapped(r.Context(), req.Path)
	switch {
	case errors.Is(err, library.ErrNotDeletable):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		s.fail(w, r, err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"deletedFiles": files, "deletedBytes": size})
	}
}

func (s *Server) handleLibraryImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path      string          `json:"path"`
		ForeignID string          `json:"foreignId"`
		MediaType model.MediaType `json:"mediaType"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Path == "" || req.ForeignID == "" || !req.MediaType.Valid() {
		writeError(w, http.StatusBadRequest, "path, foreignId and mediaType are required")
		return
	}
	work, ok := s.lookupWork(w, r, req.ForeignID, model.ProviderIDs{})
	if !ok {
		return
	}
	ctx := r.Context()
	media := []model.MediaType{req.MediaType}
	// Unmonitored until the import works, so a failed one triggers no search.
	bookID, err := s.Library.AddBook(ctx, work, media, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.Store.GetBookMedia(ctx, bookID, req.MediaType)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.Library.ManualImport(ctx, req.Path, m.ID); err != nil {
		s.Logger.Warn("manual import failed", "path", req.Path, "error", err)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.Library.AddBook(ctx, work, media, true); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeBook(w, r, bookID)
}
