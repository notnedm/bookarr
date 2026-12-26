package api

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// minPercentileReaders is how many users must have finished a book in a year
// before one of them is ranked against the others.
const minPercentileReaders = 3

// unboundYear reads {year} and returns its bounds in the server's time zone.
func unboundYear(w http.ResponseWriter, r *http.Request) (year int, from, to time.Time, ok bool) {
	year, err := strconv.Atoi(r.PathValue("year"))
	if err != nil || year < 1 || year > 9998 {
		writeError(w, http.StatusBadRequest, "invalid year")
		return 0, from, to, false
	}
	from = time.Date(year, 1, 1, 0, 0, 0, 0, time.Local)
	return year, from, from.AddDate(1, 0, 0), true
}

func (s *Server) handleUnboundYears(w http.ResponseWriter, r *http.Request) {
	years, err := s.Store.UnboundYears(r.Context(), currentUser(r).ID, time.Local)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]int{"years": years})
}

func (s *Server) handleUnbound(w http.ResponseWriter, r *http.Request) {
	year, from, to, ok := unboundYear(w, r)
	if !ok {
		return
	}
	out, err := s.unbound(r.Context(), currentUser(r), from, to)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out.Year = year
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) unbound(ctx context.Context, u *store.User, from, to time.Time) (*model.UnboundDTO, error) {
	rows, err := s.Store.FinishedShelf(ctx, u.ID, from, to)
	if err != nil {
		return nil, err
	}
	activity, err := s.Store.CountActivity(ctx, u.ID, from, to)
	if err != nil {
		return nil, err
	}
	perUser, err := s.Store.FinishedPerUser(ctx, from, to)
	if err != nil {
		return nil, err
	}
	user, err := s.userWithCount(ctx, *u)
	if err != nil {
		return nil, err
	}
	out := &model.UnboundDTO{
		User: user, BooksFinished: len(rows), BooksAdded: activity.ShelfAdds,
		Requests: activity.Requests, Downloads: activity.Downloads,
		FavouriteBooks: []model.ShelfItemDTO{},
	}

	authors, genres, series := map[string]int{}, map[string]int{}, map[string]int{}
	var seconds, ratings, rated int
	// Indexes into rows, -1 = none.
	longest, longestAudio, oldest := -1, -1, -1
	var favourites []int
	for i := range rows {
		b := &rows[i]
		if b.MediaType == model.MediaAudiobook {
			out.AudioFinished++
			seconds += b.DurationSeconds
		} else {
			if b.MediaType == model.MediaEbook {
				out.EbooksFinished++
			}
			out.PagesRead += b.PageCount
		}
		if b.Rating > 0 {
			ratings += b.Rating
			rated++
		}
		if b.Rating == 5 && len(favourites) < 5 {
			favourites = append(favourites, i)
		}
		count(authors, b.Author)
		count(series, b.Series)
		for _, g := range b.Genres {
			count(genres, g)
		}
		out.Monthly[b.FinishedAt.In(time.Local).Month()-1]++
		if b.PageCount > 0 && (longest < 0 || b.PageCount > rows[longest].PageCount) {
			longest = i
		}
		if b.DurationSeconds > 0 && (longestAudio < 0 || b.DurationSeconds > rows[longestAudio].DurationSeconds) {
			longestAudio = i
		}
		if b.PublishedDate != "" && (oldest < 0 || b.PublishedDate < rows[oldest].PublishedDate) {
			oldest = i
		}
	}
	out.MinutesListened = seconds / 60
	if rated > 0 {
		out.AverageRating = float64(ratings) / float64(rated)
	}
	out.TopAuthors, out.TopGenres, out.TopSeries = top(authors, 5), top(genres, 5), top(series, 3)
	if busiest := slices.Max(out.Monthly[:]); busiest > 0 {
		out.BusiestMonth = slices.Index(out.Monthly[:], busiest) + 1
	}
	if mine := len(rows); mine > 0 && len(perUser) >= minPercentileReaders {
		fewer := 0
		for _, n := range perUser {
			if n < mine {
				fewer++
			}
		}
		out.ReaderPercentile = fewer * 100 / len(perUser)
	}
	if len(rows) == 0 {
		return out, nil
	}

	if longest < 0 {
		longest = longestAudio
	}
	// One DTO batch for every highlighted book.
	picks := append([]int{0, len(rows) - 1, longest, oldest}, favourites...)
	selected := make([]store.ShelfBook, 0, len(picks))
	for _, i := range picks {
		if i >= 0 {
			selected = append(selected, rows[i])
		}
	}
	items, err := s.shelfItems(ctx, selected, u)
	if err != nil {
		return nil, err
	}
	next := func(i int) *model.ShelfItemDTO {
		if i < 0 {
			return nil
		}
		item := &items[0]
		items = items[1:]
		return item
	}
	out.FirstBook, out.LastBook = next(0), next(len(rows)-1)
	out.LongestBook, out.OldestBook = next(longest), next(oldest)
	out.FavouriteBooks = items
	return out, nil
}

func count(m map[string]int, name string) {
	if name != "" {
		m[name]++
	}
}

// top ranks the n most counted names, ties by name.
func top(m map[string]int, n int) []model.UnboundCount {
	names := slices.SortedFunc(maps.Keys(m), func(a, b string) int {
		return cmp.Or(cmp.Compare(m[b], m[a]), cmp.Compare(a, b))
	})
	out := make([]model.UnboundCount, min(n, len(names)))
	for i := range out {
		out[i] = model.UnboundCount{Name: names[i], Count: m[names[i]]}
	}
	return out
}

func (s *Server) handleServerUnbound(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	year, from, to, ok := unboundYear(w, r)
	if !ok {
		return
	}
	rows, err := s.Store.FinishedShelf(ctx, 0, from, to)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	activity, err := s.Store.CountActivity(ctx, 0, from, to)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	requested, err := s.Store.MostRequested(ctx, from, to, 5)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	downloaded, err := s.Store.MostDownloaded(ctx, from, to, 5)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := model.ServerUnboundDTO{
		Year: year, BooksFinished: len(rows), BooksAdded: activity.LibraryBooks,
		Requests: activity.Requests, Downloads: activity.Downloads,
		MostRequested: requested, MostDownloaded: downloaded,
	}
	readers, genres := map[int64]bool{}, map[string]int{}
	for i := range rows {
		readers[rows[i].UserID] = true
		out.Monthly[rows[i].FinishedAt.In(time.Local).Month()-1]++
		for _, g := range rows[i].Genres {
			count(genres, g)
		}
	}
	out.ActiveReaders, out.TopGenres = len(readers), top(genres, 5)
	writeJSON(w, http.StatusOK, out)
}
