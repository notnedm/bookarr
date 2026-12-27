package api

import (
	"net/http"

	"github.com/notnedm/bookarr/internal/model"
)

// surface is where a list of books is shown; it decides what curate removes.
type surface int

const (
	surfaceSearch surface = iota // explicit search: only omnibus records (§20.2)
	surfaceBrowse                // section/genre/comics pages, author works
	surfaceHome                  // the Discover home page rows (?home=1)
)

// browseSurface is surfaceHome when the request carries home=1.
func browseSurface(r *http.Request) surface {
	if r.URL.Query().Get("home") == "1" {
		return surfaceHome
	}
	return surfaceBrowse
}

// curate removes what a surface should not show: omnibus records from provider
// results (fromProviders) and hidden or sensitive books (§20.5). query is the
// search text, "" elsewhere.
func (s *Server) curate(r *http.Request, books []model.BookDTO, sf surface, query string, fromProviders bool) ([]model.BookDTO, error) {
	if fromProviders {
		books = dropOmnibus(books, query)
	}
	return s.dropHidden(r, books, sf)
}
