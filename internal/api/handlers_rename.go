package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
)

func (s *Server) registerRenameRoutes(mux *http.ServeMux) {
	manage := func(h http.HandlerFunc) http.HandlerFunc { return auth.Require(model.PermManageLibrary, h) }

	mux.HandleFunc("GET /api/v1/library/{id}/rename", manage(func(w http.ResponseWriter, r *http.Request) {
		s.serveRename(w, r, s.Library.RenamePlan)
	}))
	mux.HandleFunc("POST /api/v1/library/{id}/rename", manage(func(w http.ResponseWriter, r *http.Request) {
		s.serveRename(w, r, s.Library.Rename)
	}))
}

func (s *Server) serveRename(w http.ResponseWriter, r *http.Request,
	rename func(context.Context, int64) ([]library.RenameItem, error)) {
	id, ok := libraryPathID(w, r)
	if !ok {
		return
	}
	files, err := rename(r.Context(), id)
	switch {
	case errors.Is(err, library.ErrRenameBusy), errors.Is(err, library.ErrRenameConflict):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		s.fail(w, r, err)
	default:
		writeJSON(w, http.StatusOK, map[string][]library.RenameItem{"files": files})
	}
}
