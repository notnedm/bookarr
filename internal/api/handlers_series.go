package api

import (
	"cmp"
	"context"
	"errors"
	"math"
	"net/http"
	"slices"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func (s *Server) registerSeriesRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/series/{foreignId}", auth.RequireUser(s.handleSeries))
	mux.HandleFunc("GET /api/v1/library/series", auth.RequireUser(s.handleLibrarySeries))
	mux.HandleFunc("PUT /api/v1/series/{foreignId}/exclusions", auth.Require(model.PermManageLibrary, s.handleSeriesExclusions))
}

func (s *Server) handleSeries(w http.ResponseWriter, r *http.Request) {
	s.writeSeries(w, r, r.PathValue("foreignId"))
}

// writeSeries answers with the providers' view of a series merged with the
// library. Like book pages, series in the library stay viewable without the
// providers.
func (s *Server) writeSeries(w http.ResponseWriter, r *http.Request, foreignID string) {
	ctx := r.Context()
	general, err := s.Store.General(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	local, err := s.Store.GetSeriesByForeignID(ctx, foreignID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	// A library series is one series whichever of its ids was asked for.
	if local != nil {
		foreignID = local.ForeignID
	}
	detail, metaErr := s.Metadata.Series(ctx, foreignID, general.Languages)
	var dto model.SeriesDTO
	switch {
	case metaErr == nil:
		dto, err = s.seriesDTO(ctx, detail, local, currentUser(r))
	case local != nil:
		s.Logger.Warn("series lookup failed, answering from the library", "foreignId", foreignID, "error", metaErr)
		var list []model.SeriesDTO
		if list, err = s.localSeriesDTOs(ctx, []store.Series{*local}, false, currentUser(r)); err == nil {
			dto = list[0]
		}
	default:
		s.failUpstream(w, r, "Metadata lookup failed", metaErr)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// maxExclusions bounds one exclusion change.
const maxExclusions = 500

// handleSeriesExclusions leaves books out of a series, or takes them back in,
// and answers with the updated series.
func (s *Server) handleSeriesExclusions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	foreignID := r.PathValue("foreignId")
	var body struct {
		ForeignIDs []string `json:"foreignIds"`
		Excluded   *bool    `json:"excluded"`
	}
	if !readBody(w, r, &body) {
		return
	}
	ids := slices.DeleteFunc(body.ForeignIDs, func(id string) bool { return id == "" })
	if len(ids) == 0 || len(ids) > maxExclusions || body.Excluded == nil {
		writeError(w, http.StatusBadRequest, "foreignIds and excluded are required")
		return
	}
	excluded := *body.Excluded
	local, err := s.Store.GetSeriesByForeignID(ctx, foreignID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	// A series without library books gets its row with the first exclusion.
	if local == nil && excluded {
		general, err := s.Store.General(ctx)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		detail, err := s.Metadata.Series(ctx, foreignID, general.Languages)
		if err != nil {
			s.failUpstream(w, r, "Metadata lookup failed", err)
			return
		}
		local = &store.Series{ForeignID: foreignID, Name: detail.Name, Description: detail.Description}
		authors := detail.Authors
		if len(authors) == 0 && len(detail.Works) > 0 {
			authors = detail.Works[0].Authors
		}
		if len(authors) > 0 {
			local.AuthorName = authors[0].Name
		}
		if err := s.Store.EnsureSeries(ctx, local); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if local != nil {
		if !excluded {
			if ids, err = s.withListedIDs(ctx, local.ForeignID, ids); err != nil {
				s.fail(w, r, err)
				return
			}
		}
		if err := s.Store.SetSeriesExclusions(ctx, local.ID, ids, excluded); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.writeSeries(w, r, foreignID)
}

// withListedIDs adds to ids the provider ids under which the series lists those
// library books: a book may have been excluded before it joined the library
// under another id.
func (s *Server) withListedIDs(ctx context.Context, seriesID string, ids []string) ([]string, error) {
	stored, err := s.Store.BooksByForeignIDs(ctx, ids)
	if err != nil || len(stored) == 0 {
		return ids, err
	}
	general, err := s.Store.General(ctx)
	if err != nil {
		return nil, err
	}
	detail, err := s.Metadata.Series(ctx, seriesID, general.Languages)
	if err != nil {
		s.Logger.Warn("series lookup failed", "foreignId", seriesID, "error", err)
		return ids, nil
	}
	books := make([]*store.Book, 0, len(stored))
	for _, b := range stored {
		books = append(books, b)
	}
	for i := range detail.Works {
		if store.MatchWork(&detail.Works[i], books) != nil {
			ids = append(ids, detail.Works[i].ForeignID)
		}
	}
	return ids, nil
}

// seriesDTO adds library and request state to a provider series; local is the
// stored series or nil.
func (s *Server) seriesDTO(ctx context.Context, detail *model.SeriesDetail, local *store.Series, u *store.User) (model.SeriesDTO, error) {
	books, err := s.seriesBooks(ctx, detail, local, u)
	if err != nil {
		return model.SeriesDTO{}, err
	}
	dto := newSeriesDTO(detail.ForeignID, detail.Name, books)
	dto.Description = detail.Description
	if len(detail.Authors) > 0 {
		dto.Authors = detail.Authors
	}
	if local != nil {
		dto.ForeignID = local.ForeignID
		// The id is what series searches take; they need a library book.
		if slices.ContainsFunc(books, func(b model.BookDTO) bool { return b.ID != 0 }) {
			dto.ID = local.ID
		}
	}
	return dto, nil
}

// seriesBooks resolves the provider works to stored books, whichever provider
// id they were added under, and adds the stored books of the series that the
// providers did not return. Omnibus records are not books of the series.
func (s *Server) seriesBooks(ctx context.Context, detail *model.SeriesDetail, local *store.Series, u *store.User) ([]model.BookDTO, error) {
	var linked []*store.Book // not yet claimed by a work
	position := map[int64]string{}
	var exclusions map[string]bool
	if local != nil {
		all, err := s.Store.SeriesExclusions(ctx, []int64{local.ID})
		if err != nil {
			return nil, err
		}
		exclusions = all[local.ID]
		members, err := s.Store.SeriesBookIDs(ctx, []int64{local.ID}, false)
		if err != nil {
			return nil, err
		}
		ids := members[local.ID]
		stored, err := s.Store.BooksByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		links, err := s.Store.SeriesForBooks(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if b := stored[id]; b != nil {
				linked = append(linked, b)
				if len(links[id]) > 0 {
					position[id] = links[id][0].Position
				}
			}
		}
	}

	works := slices.Clone(detail.Works)
	books := make([]*store.Book, len(works))
	claim := func(i int, b *store.Book) {
		books[i] = b
		linked = slices.DeleteFunc(linked, func(o *store.Book) bool { return o.ID == b.ID })
	}
	foreignIDs := make([]string, len(works))
	for i := range works {
		foreignIDs[i] = works[i].ForeignID
	}
	exact, err := s.Store.BooksByForeignIDs(ctx, foreignIDs)
	if err != nil {
		return nil, err
	}
	// Exact ids first, so a looser match cannot take another work's book.
	for i := range works {
		if b := exact[works[i].ForeignID]; b != nil {
			claim(i, b)
		}
	}
	for i := range works {
		if books[i] == nil {
			if b := store.MatchWork(&works[i], linked); b != nil {
				claim(i, b)
			}
		}
	}

	seriesID := detail.ForeignID
	if local != nil {
		seriesID = local.ForeignID
	}
	excluded := make([]bool, len(works))
	for i, b := range books {
		excluded[i] = exclusions[works[i].ForeignID]
		if b == nil {
			continue
		}
		excluded[i] = excluded[i] || exclusions[b.ForeignID]
		pos := cmp.Or(works[i].SeriesPosition, position[b.ID])
		works[i] = workFromBook(*b)
		works[i].Series, works[i].SeriesForeignID, works[i].SeriesPosition = detail.Name, seriesID, pos
	}
	for _, b := range linked {
		w := workFromBook(*b)
		w.Series, w.SeriesForeignID, w.SeriesPosition = detail.Name, seriesID, position[b.ID]
		works, books = append(works, w), append(books, b)
		excluded = append(excluded, exclusions[b.ForeignID])
	}
	out, err := s.assembleBooks(ctx, works, books, u)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Excluded = excluded[i]
	}
	out = slices.DeleteFunc(out, isOmnibus)
	if len(linked) == 0 {
		return out, nil
	}
	// The added books go where their position says; unnumbered ones last.
	number := func(b model.BookDTO) float64 {
		if n := store.PositionNum(b.SeriesPosition); n != nil {
			return *n
		}
		return math.Inf(1)
	}
	slices.SortStableFunc(out, func(a, b model.BookDTO) int { return cmp.Compare(number(a), number(b)) })
	return out, nil
}

// localSeriesDTOs builds stored series from their books, with a number of
// queries independent of len(series).
func (s *Server) localSeriesDTOs(ctx context.Context, series []store.Series, libraryOnly bool, u *store.User) ([]model.SeriesDTO, error) {
	ids := make([]int64, len(series))
	for i := range series {
		ids[i] = series[i].ID
	}
	members, err := s.Store.SeriesBookIDs(ctx, ids, libraryOnly)
	if err != nil {
		return nil, err
	}
	var bookIDs []int64
	for _, id := range ids {
		bookIDs = append(bookIDs, members[id]...)
	}
	stored, err := s.Store.BooksByIDs(ctx, bookIDs)
	if err != nil {
		return nil, err
	}
	// A book has one series, so the flat list splits back by series.
	books := make([]store.Book, 0, len(bookIDs))
	counts := make([]int, len(series))
	for i, id := range ids {
		for _, bookID := range members[id] {
			if b := stored[bookID]; b != nil {
				books = append(books, *b)
				counts[i]++
			}
		}
	}
	dtos, err := s.libraryDTOs(ctx, books, u)
	if err != nil {
		return nil, err
	}
	exclusions, err := s.Store.SeriesExclusions(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]model.SeriesDTO, len(series))
	for i, v := range series {
		for j := range dtos[:counts[i]] {
			dtos[j].Excluded = exclusions[v.ID][dtos[j].ForeignID]
		}
		out[i] = newSeriesDTO(v.ForeignID, v.Name, dtos[:counts[i]:counts[i]])
		dtos = dtos[counts[i]:]
		out[i].ID, out[i].Description = v.ID, v.Description
		if v.AuthorName != "" {
			out[i].Authors = []model.AuthorRef{{Name: v.AuthorName}}
		}
	}
	return out, nil
}

// newSeriesDTO fills the fields derived from the books.
func newSeriesDTO(foreignID, name string, books []model.BookDTO) model.SeriesDTO {
	dto := model.SeriesDTO{
		ForeignID: foreignID, Name: name, Authors: []model.AuthorRef{}, Books: books,
		Stats: make(map[model.MediaType]model.SeriesStats, len(model.MediaTypes)),
	}
	if len(books) > 0 {
		dto.CoverURL = books[0].CoverURL
	}
	for _, mt := range model.MediaTypes {
		var stats model.SeriesStats
		for _, b := range books {
			if b.Excluded {
				continue
			}
			stats.Total++
			switch m := b.Media[mt]; {
			case m.Status == model.StatusAvailable:
				stats.Available++
			case m.MediaID != 0 && m.Monitored:
				stats.Missing++
			}
		}
		dto.Stats[mt] = stats
	}
	return dto
}

func (s *Server) handleLibrarySeries(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := currentUser(r)
	take, skip := pageParams(r)
	series, total, err := s.Store.ListLibrarySeries(ctx, !u.Permissions.Has(model.PermManageLibrary), take, skip)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	results, err := s.localSeriesDTOs(ctx, series, true, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, model.Page[model.SeriesDTO]{Results: results, Total: total})
}
