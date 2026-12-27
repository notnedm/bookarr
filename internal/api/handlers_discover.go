package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const discoverPageSize = 20

const (
	// libraryMetadataTTL is how long a library book's stored metadata is served
	// without refreshing it.
	libraryMetadataTTL = 7 * 24 * time.Hour
	bookRefreshTimeout = 2 * time.Minute
)

// refreshing holds the bookRefresh keys under way, so that repeated views of a
// stale book start one refresh.
var refreshing sync.Map

type bookRefresh struct {
	server *Server
	bookID int64
}

func (s *Server) registerDiscoverRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/discover/trending", auth.RequireUser(s.handleTrending))
	mux.HandleFunc("GET /api/v1/discover/subject/{subject}", auth.RequireUser(s.handleSubject))
	mux.HandleFunc("GET /api/v1/discover/comics", auth.RequireUser(s.handleComics))
	mux.HandleFunc("GET /api/v1/discover/series", auth.RequireUser(s.handleCuratedSeries))
	mux.HandleFunc("GET /api/v1/discover/recently-added", auth.RequireUser(s.handleRecentlyAdded))
	mux.HandleFunc("GET /api/v1/search", auth.RequireUser(s.handleSearch))
	mux.HandleFunc("GET /api/v1/book/{foreignId}", auth.RequireUser(s.handleBook))
	mux.HandleFunc("GET /api/v1/author/{foreignId}", auth.RequireUser(s.handleAuthor))
	s.registerImageRoutes(mux)
}

func pageNumber(r *http.Request) int {
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || page < 1 {
		return 1
	}
	// Bounded so that page*discoverPageSize cannot overflow.
	return min(page, 1000)
}

// writeWorks responds with one page of provider results. Providers report no
// total, so while more may follow the total is set just past this page.
func (s *Server) writeWorks(w http.ResponseWriter, r *http.Request, works []model.Work, page int, more, hideAvailable bool, sf surface, query string) {
	books, err := s.bookDTOs(r.Context(), works, currentUser(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if books, err = s.curate(r, books, sf, query, true); err != nil {
		s.fail(w, r, err)
		return
	}
	total := (page-1)*discoverPageSize + len(works)
	if more {
		total = page*discoverPageSize + 1
	}
	if hideAvailable {
		books = slices.DeleteFunc(books, func(b model.BookDTO) bool {
			for _, m := range b.Media {
				if m.Status == model.StatusAvailable {
					return true
				}
			}
			return false
		})
	}
	writeJSON(w, http.StatusOK, model.Page[model.BookDTO]{Results: books, Total: total})
}

func (s *Server) handleTrending(w http.ResponseWriter, r *http.Request) {
	s.discover(w, r, s.Metadata.Trending)
}

func (s *Server) handleSubject(w http.ResponseWriter, r *http.Request) {
	s.discover(w, r, func(ctx context.Context, languages []string, page, limit int) ([]model.Work, error) {
		return s.Metadata.Subject(ctx, r.PathValue("subject"), languages, page, limit)
	})
}

func (s *Server) handleComics(w http.ResponseWriter, r *http.Request) {
	tab := cmp.Or(r.URL.Query().Get("tab"), "graphic-novels")
	s.discover(w, r, func(ctx context.Context, languages []string, page, limit int) ([]model.Work, error) {
		return s.Metadata.Comics(ctx, tab, languages, page, limit)
	})
}

func (s *Server) handleCuratedSeries(w http.ResponseWriter, r *http.Request) {
	general, err := s.Store.General(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list, err := s.Metadata.CuratedSeries(r.Context(), general.Languages)
	if err != nil {
		s.failUpstream(w, r, "Metadata lookup failed", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Results []metadata.Curated `json:"results"`
	}{list})
}

func (s *Server) discover(w http.ResponseWriter, r *http.Request,
	list func(ctx context.Context, languages []string, page, limit int) ([]model.Work, error)) {
	general, err := s.Store.General(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page := pageNumber(r)
	works, err := list(r.Context(), general.Languages, page, discoverPageSize)
	if err != nil {
		s.failUpstream(w, r, "Metadata lookup failed", err)
		return
	}
	// Language filtering can shorten a page that is not the last one.
	s.writeWorks(w, r, works, page, len(works) > 0, general.HideAvailable, browseSurface(r), "")
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	text := strings.TrimSpace(q.Get("q"))
	if text == "" {
		writeError(w, http.StatusBadRequest, "q is required")
		return
	}
	var languages []string
	if lang := q.Get("lang"); lang != "" {
		languages = strings.Split(lang, ",") // "all" is understood by metadata
	} else {
		general, err := s.Store.General(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		languages = general.Languages
	}
	page := pageNumber(r)
	works, err := s.Metadata.Search(r.Context(), metadata.Query{
		Text: text, Languages: languages, Page: page, Limit: discoverPageSize,
	})
	if err != nil {
		s.failUpstream(w, r, "Metadata search failed", err)
		return
	}
	s.writeWorks(w, r, works, page, len(works) >= discoverPageSize, false, surfaceSearch, text)
}

func (s *Server) handleRecentlyAdded(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	books, _, err := s.Store.ListLibrary(ctx, store.LibraryFilter{Sort: "added", AvailableOnly: true, Limit: discoverPageSize})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	dtos, err := s.libraryDTOs(ctx, books, currentUser(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if dtos, err = s.curate(r, dtos, browseSurface(r), "", false); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, model.Page[model.BookDTO]{Results: dtos, Total: len(dtos)})
}

// handleBook answers library books from the database, refreshing stale ones in
// the background, and everything else from the metadata providers.
func (s *Server) handleBook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	foreignID := r.PathValue("foreignId")
	local, err := s.Store.GetBookByForeignID(ctx, foreignID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	if local != nil {
		media, err := s.Store.MediaByBookIDs(ctx, []int64{local.ID})
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if len(media[local.ID]) > 0 {
			if local.RefreshedAt == nil || time.Since(*local.RefreshedAt) > libraryMetadataTTL {
				s.refreshInBackground(local.ID)
			}
			s.writeLocalBook(w, r, local)
			return
		}
	}
	work, err := s.Metadata.Get(ctx, foreignID)
	if err != nil {
		// Stored books stay viewable without the providers.
		if local == nil {
			s.failUpstream(w, r, "Metadata lookup failed", err)
			return
		}
		s.writeLocalBook(w, r, local)
		return
	}
	books, err := s.bookDTOs(ctx, []model.Work{*work}, currentUser(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeBookPage(w, r, books)
}

func (s *Server) writeLocalBook(w http.ResponseWriter, r *http.Request, b *store.Book) {
	books, err := s.libraryDTOs(r.Context(), []store.Book{*b}, currentUser(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeBookPage(w, r, books)
}

// writeBookPage writes the single book of a book page, with its hidden state
// and admin marks (§20.5).
func (s *Server) writeBookPage(w http.ResponseWriter, r *http.Request, books []model.BookDTO) {
	marks, err := s.Store.HiddenMarks(r.Context(), currentUser(r).ID, books)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	book, mark := &books[0], marks[0]
	switch {
	case mark.Everyone:
		book.Hidden = "everyone"
	case mark.Mine:
		book.Hidden = "me"
	}
	book.Sensitive = !mark.Allowed && (book.Sensitive || mark.Sensitive)
	writeJSON(w, http.StatusOK, book)
}

func (s *Server) refreshInBackground(bookID int64) {
	key := bookRefresh{s, bookID}
	if _, busy := refreshing.LoadOrStore(key, struct{}{}); busy {
		return
	}
	s.runBackground(bookRefreshTimeout, func(ctx context.Context) {
		defer refreshing.Delete(key)
		if err := s.Library.RefreshBook(ctx, bookID); err != nil {
			s.Logger.Warn("background metadata refresh failed", "bookId", bookID, "error", err)
		}
	})
}

func (s *Server) handleAuthor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	general, err := s.Store.General(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	author, err := s.Metadata.Author(ctx, r.PathValue("foreignId"), general.Languages)
	if err != nil {
		s.failUpstream(w, r, "Metadata lookup failed", err)
		return
	}
	books, err := s.bookDTOs(ctx, author.Works, currentUser(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// An author page is dug into explicitly: only omnibus records go.
	if books, err = s.curate(r, books, surfaceSearch, "", true); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		model.AuthorDetail
		Works []model.BookDTO `json:"works"` // shadows AuthorDetail.Works
	}{*author, books})
}
