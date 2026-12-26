package api

import (
	"cmp"
	"errors"
	"net/http"
	"slices"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/config"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const allPermissions = model.PermAdmin | model.PermManageSettings | model.PermManageUsers | model.PermManageRequests |
	model.PermRequest | model.PermAutoApprove | model.PermDownload | model.PermManageLibrary

func (s *Server) registerUserRoutes(mux *http.ServeMux) {
	manage := func(h http.HandlerFunc) http.HandlerFunc { return auth.Require(model.PermManageUsers, h) }
	mux.HandleFunc("GET /api/v1/users", manage(s.handleListUsers))
	mux.HandleFunc("POST /api/v1/users", s.requireMethod(config.MethodLocal, manage(s.handleCreateUser)))
	mux.HandleFunc("PUT /api/v1/users/{id}/password", s.requireMethod(config.MethodLocal, manage(s.handleResetPassword)))
	mux.HandleFunc("GET /api/v1/users/{id}", manage(s.handleGetUser))
	mux.HandleFunc("PUT /api/v1/users/{id}", manage(s.handleUpdateUser))
	mux.HandleFunc("DELETE /api/v1/users/{id}", manage(s.handleDeleteUser))
	mux.HandleFunc("POST /api/v1/users/import-from-plex", s.requireMethod(config.MethodPlex, manage(s.handleImportUsers)))
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.ListUsers(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ownerID, err := s.ownerID(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]model.UserDTO, len(users))
	for i, u := range users {
		out[i] = userDTO(u.User, ownerID)
		out[i].RequestCount = u.RequestCount
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username    string            `json:"username"`
		Email       string            `json:"email"`
		Password    string            `json:"password"`
		Permissions *model.Permission `json:"permissions"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if body.Permissions == nil || *body.Permissions&^allPermissions != 0 {
		writeError(w, http.StatusBadRequest, "valid permissions are required")
		return
	}
	if actor := currentUser(r); !actor.Permissions.Has(model.PermAdmin) && *body.Permissions&^actor.Permissions != 0 {
		writeError(w, http.StatusForbidden, "you cannot grant or revoke permissions you do not have")
		return
	}
	u, ok := s.newLocalUser(w, r, body.Username, body.Email, body.Password)
	if !ok {
		return
	}
	u.Permissions = *body.Permissions
	switch err := s.Store.CreateLocalUser(r.Context(), u); {
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "that username is already taken")
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	ownerID, err := s.ownerID(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, userDTO(*u, ownerID))
}

func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !readBody(w, r, &body) {
		return
	}
	u, ok := s.pathUser(w, r)
	if !ok {
		return
	}
	ownerID, err := s.ownerID(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Setting a password takes over the account, so it must not gain the actor
	// anything.
	actor := currentUser(r)
	switch {
	case u.ID == ownerID && actor.ID != ownerID:
		writeError(w, http.StatusForbidden, "only the owner can change the owner's password")
		return
	case u.ID != actor.ID && !actor.Permissions.Has(model.PermAdmin) && u.Permissions&^actor.Permissions != 0:
		writeError(w, http.StatusForbidden, "you cannot reset the password of a user with permissions you do not have")
		return
	case u.AuthProvider != store.ProviderLocal:
		writeError(w, http.StatusBadRequest, "only local accounts have a password")
		return
	}
	hash, ok := s.hashPassword(w, r, body.Password)
	if !ok {
		return
	}
	s.setPassword(w, r, u.ID, hash)
}

// pathUser loads the {id} user, answering the request when it cannot.
func (s *Server) pathUser(w http.ResponseWriter, r *http.Request) (*store.User, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	u, err := s.Store.GetUser(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	return u, true
}

func (s *Server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	if u, ok := s.pathUser(w, r); ok {
		s.writeUser(w, r, *u)
	}
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Permissions *model.Permission `json:"permissions"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if body.Permissions == nil || *body.Permissions&^allPermissions != 0 {
		writeError(w, http.StatusBadRequest, "valid permissions are required")
		return
	}
	u, ok := s.pathUser(w, r)
	if !ok {
		return
	}
	ownerID, err := s.ownerID(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if u.ID == ownerID {
		writeError(w, http.StatusForbidden, "the owner's permissions cannot be changed")
		return
	}
	// Non-admins may only change flags they hold themselves, and never admins.
	actor := currentUser(r)
	if !actor.Permissions.Has(model.PermAdmin) &&
		(u.Permissions&model.PermAdmin != 0 || (u.Permissions^*body.Permissions)&^actor.Permissions != 0) {
		writeError(w, http.StatusForbidden, "you cannot grant or revoke permissions you do not have")
		return
	}
	u.Permissions = *body.Permissions
	if err := s.Store.UpdateUser(r.Context(), u); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeUser(w, r, *u)
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	u, ok := s.pathUser(w, r)
	if !ok {
		return
	}
	ownerID, err := s.ownerID(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	actor := currentUser(r)
	switch {
	case u.ID == ownerID:
		writeError(w, http.StatusForbidden, "the owner cannot be deleted")
	case u.ID == actor.ID:
		writeError(w, http.StatusForbidden, "you cannot delete yourself")
	case u.Permissions&model.PermAdmin != 0 && !actor.Permissions.Has(model.PermAdmin):
		writeError(w, http.StatusForbidden, "only admins can delete admins")
	default:
		if err := s.Store.DeleteUser(r.Context(), u.ID); err != nil {
			s.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// ownerToken is the owner's Plex token, answering 400 when there is none.
func (s *Server) ownerToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, err := s.Store.Owner(r.Context())
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return "", false
	}
	if owner == nil || owner.PlexToken == "" {
		writeError(w, http.StatusBadRequest, "the owner has to sign in with Plex first")
		return "", false
	}
	return owner.PlexToken, true
}

func (s *Server) handleImportUsers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	settings, err := s.Store.Plex(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if settings.MachineID == "" {
		writeError(w, http.StatusBadRequest, "Select a Plex server first")
		return
	}
	token, ok := s.ownerToken(w, r)
	if !ok {
		return
	}
	shared, err := s.Plex.SharedUsers(ctx, token)
	if err != nil {
		s.failUpstream(w, r, "Listing Plex users failed", err)
		return
	}
	general, err := s.Store.General(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	loginMu.Lock()
	defer loginMu.Unlock()
	imported := 0
	for _, su := range shared {
		if su.ID == 0 || !slices.Contains(su.ServerMachineIDs, settings.MachineID) {
			continue
		}
		_, err := s.Store.GetUserByPlexID(ctx, su.ID)
		if err == nil {
			continue
		}
		if errors.Is(err, store.ErrNotFound) {
			err = s.Store.CreateUser(ctx, &store.User{
				PlexID: su.ID, Username: cmp.Or(su.Username, su.Title, su.Email), Email: su.Email,
				Avatar: su.Thumb, Permissions: general.DefaultPermissions,
			})
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		imported++
	}
	writeJSON(w, http.StatusOK, map[string]int{"imported": imported})
}
