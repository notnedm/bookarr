package api

import (
	"net/http"
	"strings"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// dropHidden removes hidden and sensitive books (§20.5), filtering books in
// place. Search shows everything.
func (s *Server) dropHidden(r *http.Request, books []model.BookDTO, sf surface) ([]model.BookDTO, error) {
	if sf == surfaceSearch || len(books) == 0 {
		return books, nil
	}
	ctx := r.Context()
	hideSensitive := false
	if sf == surfaceHome {
		general, err := s.Store.General(ctx)
		if err != nil {
			return nil, err
		}
		hideSensitive = general.HideSensitive
	}
	marks, err := s.Store.HiddenMarks(ctx, currentUser(r).ID, books)
	if err != nil {
		return nil, err
	}
	kept := books[:0]
	for i := range books {
		m := marks[i]
		if m.Mine || m.Everyone || (hideSensitive && !m.Allowed && (books[i].Sensitive || m.Sensitive)) {
			continue
		}
		kept = append(kept, books[i])
	}
	return kept, nil
}

// registerHiddenRoutes adds the §20.5 routes.
func (s *Server) registerHiddenRoutes(mux *http.ServeMux) {
	own := func(h http.HandlerFunc) http.HandlerFunc { return auth.RequireUser(requireAccount(h)) }
	admin := func(h http.HandlerFunc) http.HandlerFunc { return auth.Require(model.PermManageSettings, h) }
	mux.HandleFunc("GET /api/v1/hidden", own(s.handleHiddenList))
	mux.HandleFunc("POST /api/v1/hidden", own(s.handleHiddenAdd))
	mux.HandleFunc("DELETE /api/v1/hidden/{id}", auth.RequireUser(s.handleHiddenDelete))
	mux.HandleFunc("GET /api/v1/hidden/everyone", admin(s.handleHiddenEveryoneList))
	mux.HandleFunc("POST /api/v1/hidden/everyone", admin(s.handleHiddenEveryoneAdd))
}

func (s *Server) handleHiddenList(w http.ResponseWriter, r *http.Request) {
	s.writeHidden(w, r, currentUser(r).ID)
}

func (s *Server) handleHiddenEveryoneList(w http.ResponseWriter, r *http.Request) {
	s.writeHidden(w, r, 0)
}

// writeHidden lists the entries of owner (0 = everyone). ?foreignId=&title=
// &author= narrows the list to the entries covering that book.
func (s *Server) writeHidden(w http.ResponseWriter, r *http.Request, owner int64) {
	q := r.URL.Query()
	var authors []model.AuthorRef
	if name := q.Get("author"); name != "" {
		authors = []model.AuthorRef{{Name: name}}
	}
	list, err := s.Store.ListHidden(r.Context(), owner, q.Get("foreignId"), q.Get("title"), authors)
	s.respond(w, r, list, err)
}

type hiddenRequest struct {
	ForeignID string            `json:"foreignId"`
	Title     string            `json:"title"`
	Authors   []model.AuthorRef `json:"authors"`
	CoverURL  string            `json:"coverUrl"`
	Scope     string            `json:"scope"` // everyone entries only
}

func (s *Server) handleHiddenAdd(w http.ResponseWriter, r *http.Request) {
	var req hiddenRequest
	if !readBody(w, r, &req) {
		return
	}
	req.Scope = store.ScopeHidden // users only hide
	s.addHidden(w, r, currentUser(r).ID, req)
}

func (s *Server) handleHiddenEveryoneAdd(w http.ResponseWriter, r *http.Request) {
	var req hiddenRequest
	if !readBody(w, r, &req) {
		return
	}
	switch req.Scope {
	case store.ScopeHidden, store.ScopeSensitive, store.ScopeAllowed:
	default:
		writeError(w, http.StatusBadRequest, "scope must be hidden, sensitive or allowed")
		return
	}
	s.addHidden(w, r, 0, req)
}

func (s *Server) addHidden(w http.ResponseWriter, r *http.Request, owner int64, req hiddenRequest) {
	if strings.TrimSpace(req.ForeignID) == "" || strings.TrimSpace(req.Title) == "" {
		writeError(w, http.StatusBadRequest, "foreignId and title are required")
		return
	}
	h := store.HiddenBook{
		UserID: owner, Scope: req.Scope, ForeignID: req.ForeignID,
		Title: req.Title, Authors: req.Authors, CoverURL: req.CoverURL,
	}
	err := s.Store.AddHidden(r.Context(), &h)
	s.respond(w, r, h, err)
}

// handleHiddenDelete removes the caller's own entry, or any entry for those who
// manage settings.
func (s *Server) handleHiddenDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	h, err := s.Store.GetHidden(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	u := currentUser(r)
	if !u.Permissions.Has(model.PermManageSettings) && (h.UserID == 0 || h.UserID != u.ID) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err := s.Store.DeleteHidden(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
