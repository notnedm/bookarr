package acquisition

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/notnedm/bookarr/internal/indexer"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/parser"
	"github.com/notnedm/bookarr/internal/store"
)

// fewMissing is how many missing books are still searched for by title as well
// as by series name.
const fewMissing = 3

// seriesKey names one media type of a series in the search guard and cache.
type seriesKey struct {
	id int64
	mt model.MediaType
}

// seriesBook is one library book of a series, for one media type.
type seriesBook struct {
	target
	position string
	files    []store.MediaFile
	active   bool // already being downloaded
	excluded bool // left out of the series: no release covers it
}

func (b *seriesBook) missing() bool {
	return b.media.Status == store.MediaMissing && !b.active && !b.excluded
}

type seriesTarget struct {
	name    string
	authors []string
	books   []seriesBook // ordered by position
}

func (s *Service) seriesTarget(ctx context.Context, seriesID int64, mt model.MediaType) (seriesTarget, error) {
	var t seriesTarget
	series, err := s.st.GetSeries(ctx, seriesID)
	if err != nil {
		return t, err
	}
	t.name = series.Name
	if series.AuthorName != "" {
		t.authors = []string{series.AuthorName}
	}
	rows, err := s.st.SeriesMedia(ctx, seriesID, mt)
	if err != nil {
		return t, err
	}
	bookIDs := make([]int64, len(rows))
	mediaIDs := make([]int64, len(rows))
	for i, r := range rows {
		bookIDs[i], mediaIDs[i] = r.BookID, r.Media.ID
	}
	books, err := s.st.BooksByIDs(ctx, bookIDs)
	if err != nil {
		return t, err
	}
	files, err := s.st.FilesByMediaIDs(ctx, mediaIDs)
	if err != nil {
		return t, err
	}
	active, err := s.st.ActiveDownloadsByMediaIDs(ctx, mediaIDs)
	if err != nil {
		return t, err
	}
	for _, r := range rows {
		book := books[r.BookID]
		if book == nil {
			continue
		}
		media := r.Media
		profile, err := s.profile(ctx, &media)
		if err != nil {
			return t, err
		}
		_, downloading := active[media.ID]
		t.books = append(t.books, seriesBook{
			target:   target{media: &media, book: book, profile: profile},
			position: r.Position, files: files[media.ID], active: downloading, excluded: r.Excluded,
		})
		if len(book.Authors) > 0 && !slices.Contains(t.authors, book.Authors[0].Name) {
			t.authors = append(t.authors, book.Authors[0].Name)
		}
	}
	return t, nil
}

// matcher maps release titles to the books of a series.
type matcher struct {
	name      []string // significant words of the series name
	surnames  []string
	titles    [][]string
	positions []float64 // 0 when unnumbered
}

func newMatcher(t seriesTarget) matcher {
	m := matcher{surnames: parser.Surnames(t.authors)}
	for _, w := range parser.Words(t.name) {
		switch w {
		case "a", "an", "the", "of", "and", "series", "trilogy", "saga":
		default:
			m.name = append(m.name, w)
		}
	}
	for _, b := range t.books {
		m.titles = append(m.titles, parser.TitleWords(b.book.Title))
		p, _ := strconv.ParseFloat(b.position, 64)
		m.positions = append(m.positions, p)
	}
	return m
}

// cover returns the indexes of the books a release holds, in series order, and
// whether it is a multi-book release.
func (m matcher) cover(title string) ([]int, bool) {
	pack := parser.ParsePack(title)
	words := parser.Words(title)
	present := func(w string) bool { return slices.Contains(words, w) }
	named := len(m.name) > 0 && !slices.ContainsFunc(m.name, func(w string) bool { return !present(w) })
	if !named && !slices.ContainsFunc(m.surnames, present) {
		return nil, pack.IsPack
	}
	var listed []int
	for i, at := range parser.FindTitles(words, m.titles) {
		if at >= 0 {
			listed = append(listed, i)
		}
	}
	if !pack.IsPack {
		return listed, len(listed) > 1
	}

	inRange := func() []int {
		var out []int
		for i, p := range m.positions {
			if p == float64(int(p)) && p >= float64(pack.From) && p <= float64(pack.To) {
				out = append(out, i)
			}
		}
		return out
	}
	switch {
	case named && pack.To > 0 && !pack.Complete:
		return inRange(), true
	case len(listed) > 1:
		return listed, true
	case named && pack.To > 0:
		return inRange(), true
	case named && pack.Complete:
		all := make([]int, len(m.positions))
		for i := range all {
			all[i] = i
		}
		return all, true
	}
	return listed, true
}

// SearchSeries searches for the series' books of one media type and returns the
// releases with the books each covers, best first. GrabSeriesCached takes them
// by GUID.
// partial is as for Search.
func (s *Service) SearchSeries(ctx context.Context, seriesID int64, mt model.MediaType, partial func([]model.ReleaseDTO)) ([]model.ReleaseDTO, error) {
	t, err := s.seriesTarget(ctx, seriesID, mt)
	if err != nil {
		return nil, err
	}
	var progress func([]model.ReleaseDTO)
	if partial != nil {
		progress = func(out []model.ReleaseDTO) {
			s.remember(seriesKey{seriesID, mt}, out)
			partial(out)
		}
	}
	out, err := s.searchSeries(ctx, t, mt, progress)
	if err != nil {
		return nil, err
	}
	s.remember(seriesKey{seriesID, mt}, out)
	return out, nil
}

func (s *Service) searchSeries(ctx context.Context, t seriesTarget, mt model.MediaType, partial func([]model.ReleaseDTO)) ([]model.ReleaseDTO, error) {
	if len(t.books) == 0 {
		return []model.ReleaseDTO{}, nil
	}
	rules, err := s.releaseRules(ctx)
	if err != nil {
		return nil, err
	}

	author := ""
	if len(t.authors) > 0 {
		author = t.authors[0]
	}
	queries := []indexer.SearchQuery{{Title: t.name, Author: author, MediaType: mt}}
	var missing []string
	for i := range t.books {
		if t.books[i].missing() {
			missing = append(missing, t.books[i].book.Title)
		}
	}
	if len(missing) <= fewMissing {
		for _, title := range missing {
			queries = append(queries, indexer.SearchQuery{Title: title, Author: author, MediaType: mt})
		}
	}

	blocked := make([]blocklisted, len(t.books))
	for i := range t.books {
		if blocked[i], err = s.blocklisted(ctx, t.books[i].media.ID); err != nil {
			return nil, err
		}
	}
	m := newMatcher(t)
	// The series and all its titles: none of these words is a language tag.
	ref := parser.BookRef{Title: t.name, Authors: t.authors}
	for _, b := range t.books {
		ref.Title += " " + b.book.Title
	}

	evaluate := func(releases []model.Release) []model.ReleaseDTO {
		out := make([]model.ReleaseDTO, 0, len(releases))
		missingCovered := make(map[releaseKey]int, len(releases))
		for _, r := range releases {
			covered, isPack := m.cover(r.Title)
			var books []*seriesBook
			wantable := false // covers a book that is not excluded
			for _, i := range covered {
				if b := &t.books[i]; !b.excluded {
					wantable = true
					if !b.active {
						books = append(books, b)
					}
				}
			}
			first := &t.books[0]
			if len(books) > 0 {
				first = books[0]
			}
			profile := rules.profile(mt, first.profile)

			var d parser.Decision
			var reasons []string
			switch {
			case len(covered) == 0:
				d = parser.EvaluatePack(profile, ref, r, 1)
				reasons = append(reasons, "Does not match any book of the series")
			case !wantable:
				d = parser.EvaluatePack(profile, ref, r, len(covered))
				reasons = append(reasons, "Only holds books excluded from the series")
			case len(books) == 0:
				d = parser.EvaluatePack(profile, ref, r, len(covered))
				reasons = append(reasons, "Already being downloaded")
			case isPack:
				d = parser.EvaluatePack(profile, ref, r, len(covered))
				if len(books) < 2 {
					reasons = append(reasons, "Pack covers only one wanted book")
				}
				if !slices.ContainsFunc(books, (*seriesBook).missing) {
					reasons = append(reasons, "Every book in the pack is already in the library")
				}
			default:
				one := parser.BookRef{Title: first.book.Title, Authors: t.authors}
				d = parser.Evaluate(profile, one, r)
				if len(first.files) > 0 {
					best, upgrade := upgradeFrom(first.target, first.files)
					if !upgrade || !parser.Better(profile, d.Format, best) {
						reasons = append(reasons, "Book is already in the library")
					}
				}
			}
			if slices.ContainsFunc(covered, func(i int) bool { return blocked[i].has(r) }) {
				reasons = append(reasons, "Release is blocklisted")
			}
			dto := rules.dto(r, d, reasons)
			dto.IsPack = isPack
			if len(books) == 0 {
				for _, i := range covered {
					if !t.books[i].excluded {
						books = append(books, &t.books[i])
					}
				}
			}
			for _, b := range books {
				dto.Books = append(dto.Books, model.PackBook{
					BookID: b.book.ID, MediaID: b.media.ID, Title: b.book.Title, Position: b.position,
				})
				if b.missing() {
					missingCovered[releaseKey{r.IndexerID, r.GUID}]++
				}
			}
			out = append(out, dto)
		}
		slices.SortStableFunc(out, func(a, b model.ReleaseDTO) int {
			return cmp.Or(
				compareAccepted(a, b),
				cmp.Compare(missingCovered[releaseKey{b.IndexerID, b.GUID}], missingCovered[releaseKey{a.IndexerID, a.GUID}]),
				cmp.Compare(b.Score, a.Score),
				cmp.Compare(rules.priority(a.IndexerID), rules.priority(b.IndexerID)),
				cmp.Compare(b.Seeders, a.Seeders),
			)
		})
		return out
	}
	var progress func([]model.Release)
	if partial != nil {
		progress = func(releases []model.Release) { partial(evaluate(releases)) }
	}
	releases, err := s.queryIndexers(ctx, progress, rules.indexers, queries...)
	if err != nil {
		return nil, err
	}
	return evaluate(releases), nil
}

// GrabSeriesCached grabs a release listed by the latest SearchSeries for every
// book it covers.
func (s *Service) GrabSeriesCached(ctx context.Context, seriesID int64, mt model.MediaType, indexerID int64, guid string) (int64, error) {
	c, err := s.cached(seriesKey{seriesID, mt}, indexerID, guid)
	if err != nil {
		return 0, err
	}
	if len(c.media) == 0 {
		return 0, ErrNoBooks
	}
	return s.grab(ctx, c.media, c.pack, c.release)
}

// ErrNoBooks means the release covers no book of the series.
var ErrNoBooks = errors.New("release covers no book of the series")

// AutoSearchSeries fills the missing monitored books of a series: a pack first
// when two or more are missing, then book by book.
func (s *Service) AutoSearchSeries(ctx context.Context, seriesID int64, mt model.MediaType) error {
	if _, busy := s.searching.LoadOrStore(seriesKey{seriesID, mt}, struct{}{}); busy {
		return nil
	}
	defer s.searching.Delete(seriesKey{seriesID, mt})

	t, err := s.seriesTarget(ctx, seriesID, mt)
	if err != nil {
		return err
	}
	var wanted []int64
	for i := range t.books {
		if b := &t.books[i]; b.media.Monitored && b.missing() {
			wanted = append(wanted, b.media.ID)
		}
	}
	var errs []error
	if len(wanted) >= 2 {
		errs = append(errs, s.grabPack(ctx, t, mt))
	}
	for _, id := range wanted {
		if ctx.Err() != nil {
			break
		}
		// Does nothing for a book the pack now covers.
		_, err := s.AutoSearch(ctx, id)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// grabPack grabs the best accepted pack that has a missing monitored book.
func (s *Service) grabPack(ctx context.Context, t seriesTarget, mt model.MediaType) error {
	releases, err := s.searchSeries(ctx, t, mt, nil)
	if err != nil {
		return err
	}
	wanted := make(map[int64]bool, len(t.books))
	for i := range t.books {
		b := &t.books[i]
		wanted[b.media.ID] = b.media.Monitored && b.missing()
	}
	var noClient error
	for _, r := range releases {
		if !r.Accepted {
			break // accepted releases sort first
		}
		if !r.IsPack || !slices.ContainsFunc(r.Books, func(b model.PackBook) bool { return wanted[b.MediaID] }) {
			continue
		}
		_, err := s.grab(ctx, packMedia(r.Books), true, r.Release)
		if errors.Is(err, ErrNoClient) {
			noClient = err
			continue
		}
		return err
	}
	return noClient
}

func packMedia(books []model.PackBook) []int64 {
	ids := make([]int64, len(books))
	for i, b := range books {
		ids[i] = b.MediaID
	}
	return ids
}

// missingSeries returns the series with two or more of the given media missing;
// series holds the memberships of their books.
func missingSeries(media []store.BookMedia, series map[int64][]store.BookSeries) []seriesKey {
	count := map[seriesKey]int{}
	var out []seriesKey
	for _, m := range media {
		if m.Status != store.MediaMissing {
			continue
		}
		for _, bs := range series[m.BookID] {
			if bs.Excluded {
				continue
			}
			k := seriesKey{bs.SeriesID, m.MediaType}
			if count[k]++; count[k] == 2 {
				out = append(out, k)
			}
		}
	}
	return out
}
