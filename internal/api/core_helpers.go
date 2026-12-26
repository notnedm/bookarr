package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// currentUser is the signed-in user; only call it behind auth.Require*.
func currentUser(r *http.Request) *store.User {
	u, _ := auth.UserFrom(r.Context())
	return u
}

// requireAccount answers 409 to the API key while no owner exists, for
// endpoints that need the caller to have a users row. Use it inside
// auth.Require*.
func requireAccount(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if auth.IsSystem(currentUser(r)) {
			writeError(w, http.StatusConflict, "No user account exists yet — sign in once before using this endpoint with the API key")
			return
		}
		h(w, r)
	}
}

// pathID parses the {id} path value, answering 404 when it is not a row id.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "not found")
		return 0, false
	}
	return id, true
}

// readBody decodes the request body into dst, answering 400 on failure.
func readBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := decodeJSON(r, dst); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

// failUpstream reports a failure of an external service.
func (s *Server) failUpstream(w http.ResponseWriter, r *http.Request, what string, err error) {
	if errors.Is(err, metadata.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.Logger.Warn(what, "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusBadGateway, what+": "+err.Error())
}

// ownerID is the id of the owner, or 0 before anyone signed in.
func (s *Server) ownerID(ctx context.Context) (int64, error) {
	owner, err := s.Store.Owner(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return owner.ID, nil
}

// userWithCount is userDTO including the request count.
func (s *Server) userWithCount(ctx context.Context, u store.User) (model.UserDTO, error) {
	ownerID, err := s.ownerID(ctx)
	if err != nil {
		return model.UserDTO{}, err
	}
	counts, err := s.Store.CountRequests(ctx, u.ID)
	if err != nil {
		return model.UserDTO{}, err
	}
	dto := userDTO(u, ownerID)
	dto.RequestCount = counts.Total
	return dto, nil
}

func (s *Server) writeUser(w http.ResponseWriter, r *http.Request, u store.User) {
	dto, err := s.userWithCount(r.Context(), u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}
