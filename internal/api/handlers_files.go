package api

import (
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
	s.Library.ServeFile(w, r, id)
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
