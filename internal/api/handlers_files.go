package api

import (
	"context"
	"net/http"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
)

func (s *Server) registerFileRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/files/{id}/download", auth.Require(model.PermDownload, s.handleFileDownload))
	mux.HandleFunc("DELETE /api/v1/files/{id}", auth.Require(model.PermManageLibrary, s.handleFileDelete))
}

func (s *Server) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryPathID(w, r)
	if !ok {
		return
	}
	s.serveDownload(w, r,
		func(w http.ResponseWriter) { s.Library.ServeFile(w, r, id) },
		func(ctx context.Context, userID int64) error { return s.Store.RecordFileDownload(ctx, userID, id) })
}

// serveDownload runs serve and, when it answered successfully, logs the
// download of a real user. Resumed and partial Range requests are not counted.
func (s *Server) serveDownload(w http.ResponseWriter, r *http.Request, serve func(http.ResponseWriter),
	record func(ctx context.Context, userID int64) error,
) {
	rec := &recorder{ResponseWriter: w}
	serve(rec)
	u := currentUser(r)
	rng := r.Header.Get("Range")
	if r.Method != http.MethodGet || auth.IsSystem(u) || (rng != "" && rng != "bytes=0-") ||
		(rec.status != http.StatusOK && rec.status != http.StatusPartialContent) {
		return
	}
	// The client may already have hung up after receiving the file.
	if err := record(context.WithoutCancel(r.Context()), u.ID); err != nil {
		s.Logger.Warn("recording download", "path", r.URL.Path, "error", err)
	}
}

func (s *Server) handleFileDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := libraryPathID(w, r)
	if !ok {
		return
	}
	if err := s.Library.DeleteFile(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
