package metadata

import (
	"context"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/notnedm/bookarr/internal/model"
)

const (
	maxParts        = 10
	partConcurrency = 4
)

var (
	bookRange      = regexp.MustCompile(`(?i)(?:\bbooks?\s*#?|#)\s*(\d{1,3})\s*(?:-|–|—|\bto\b)\s*#?\s*(\d{1,3})\b`)
	collectionWord = regexp.MustCompile(`(?i)\b(trilogy|box(?:ed)?[ -]?set|omnibus|collection|complete series)\b`)
	// seriesMember is wording a single book of a series uses about itself.
	seriesMember = regexp.MustCompile(`(?i)\b(?:book|volume|part)\s+(?:\d+|one|two|three|four|five|six|seven|eight|nine|ten)\b|` +
		`\b(?:first|second|third|fourth|fifth|final|last)\s+(?:book|novel|volume|instal?lment)\b|` +
		`\b(?:book|novel|story|volume|part)\s+(?:\w+\s+)?(?:of|in)\s+the\b`)
	parenthetical = regexp.MustCompile(`\s*\([^()]*\)`)
)

// partSeparators are tried in order; only the first one present splits, so
// "Pride & Prejudice / Emma" keeps its ampersand.
var partSeparators = []string{" / ", "; ", " & "}

// collection returns the works w bundles, or nil when w is an ordinary book or
// its parts cannot all be identified.
func (s *Service) collection(ctx context.Context, cfg Config, w *model.Work) []model.WorkRef {
	if len(w.Authors) == 0 {
		return nil
	}
	for _, title := range []string{w.Title, w.Subtitle} {
		if refs := s.listedParts(ctx, cfg, w, splitParts(title)); refs != nil {
			return refs
		}
	}
	return s.seriesParts(ctx, cfg, w)
}

func splitParts(title string) []string {
	title = parenthetical.ReplaceAllString(title, "")
	for _, sep := range partSeparators {
		if !strings.Contains(title, sep) {
			continue
		}
		var parts []string
		for part := range strings.SplitSeq(title, sep) {
			if part = strings.TrimSpace(part); part != "" && len(parts) < maxParts {
				parts = append(parts, part)
			}
		}
		return parts
	}
	return nil
}

// listedParts resolves a title naming its parts; every part must be a different
// work by the same author.
func (s *Service) listedParts(ctx context.Context, cfg Config, w *model.Work, titles []string) []model.WorkRef {
	if len(titles) < 2 {
		return nil
	}
	found := s.resolveParts(ctx, cfg, w, titles)
	refs := make([]model.WorkRef, 0, len(found))
	for _, p := range found {
		if p == nil || slices.ContainsFunc(refs, func(r model.WorkRef) bool { return r.ForeignID == p.ForeignID }) {
			return nil
		}
		refs = append(refs, workRef(p, p.SeriesPosition))
	}
	return refs
}

func workRef(w *model.Work, position string) model.WorkRef {
	return model.WorkRef{ForeignID: w.ForeignID, Title: w.Title, Position: position, CoverURL: w.CoverURL}
}

// resolveParts looks up every title by w's author concurrently. Unresolved
// parts are nil.
func (s *Service) resolveParts(ctx context.Context, cfg Config, w *model.Work, titles []string) []*model.Work {
	out := make([]*model.Work, len(titles))
	slots := make(chan struct{}, partConcurrency)
	var wg sync.WaitGroup
	for i, title := range titles {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			out[i] = s.resolvePart(ctx, cfg, w, title)
		}()
	}
	wg.Wait()
	return out
}

func (s *Service) resolvePart(ctx context.Context, cfg Config, whole *model.Work, title string) *model.Work {
	author := whole.Authors[0].Name
	main, sub := splitTitle(title, "")
	q := searchQuery{title: main, author: author, limit: 10, class: classWork}
	if whole.Language != "" {
		q.langs = []string{whole.Language}
	}
	clusters, err := s.searchClusters(ctx, cfg, q)
	if err != nil {
		s.logger.Warn("metadata collection lookup failed", "id", whole.ForeignID, "part", title, "error", err)
		return nil
	}
	want := newCandidate(srcOpenLibrary, model.Work{Title: main, Subtitle: sub, Authors: whole.Authors[:1]}, nil, nil)
	var best *model.Work
	for _, cl := range clusters {
		if !slices.ContainsFunc(cl.members, func(m *candidate) bool { return sameTitle(want, m) }) {
			continue
		}
		p := cl.work()
		if p.ForeignID == whole.ForeignID {
			continue
		}
		// Open Library is the canonical identity.
		if p.OpenLibraryID != "" {
			return &p
		}
		if best == nil {
			best = &p
		}
	}
	return best
}

// seriesParts resolves "trilogy", "box set", "books 1-3" and similar wording to
// positions of a series.
func (s *Service) seriesParts(ctx context.Context, cfg Config, w *model.Work) []model.WorkRef {
	text := w.Title + " : " + w.Subtitle
	from, to := 1, 0 // to 0: every numbered book
	if m := bookRange.FindStringSubmatch(text); m != nil {
		from, _ = strconv.Atoi(m[1])
		to, _ = strconv.Atoi(m[2])
		if to <= from {
			return nil
		}
		to = min(to, from+maxParts-1)
	} else {
		word := collectionWord.FindString(text)
		_, numbered := positionNumber(w.SeriesPosition)
		if word == "" || numbered || seriesMember.MatchString(text) {
			return nil
		}
		if strings.EqualFold(word, "trilogy") {
			to = 3
		}
	}

	series := s.findSeries(ctx, cfg, w)
	if series == nil {
		return nil
	}
	var books []model.Work
	for _, b := range series.Works {
		pos, ok := positionNumber(b.SeriesPosition)
		if !ok || pos != math.Trunc(pos) || pos < float64(from) || to > 0 && pos > float64(to) ||
			b.ForeignID == w.ForeignID || collectionWord.MatchString(b.Title) || len(books) == maxParts {
			continue
		}
		books = append(books, b)
	}
	// A stated count must be complete.
	if len(books) < 2 || to > 0 && len(books) != to-from+1 {
		return nil
	}

	titles := make([]string, len(books))
	for i := range books {
		titles[i] = books[i].Title
	}
	refs := make([]model.WorkRef, len(books))
	for i, p := range s.resolveParts(ctx, cfg, w, titles) {
		if p == nil {
			p = &books[i]
		}
		refs[i] = workRef(p, books[i].SeriesPosition)
	}
	return refs
}

// findSeries locates the series a collection covers: the one its providers
// name, else the one its title names.
func (s *Service) findSeries(ctx context.Context, cfg Config, w *model.Work) *model.SeriesDetail {
	var want []string
	if w.Language != "" {
		want = []string{w.Language}
	}
	id := w.SeriesForeignID
	if id == "" || strings.HasPrefix(id, nameSeriesPrefix) {
		main, sub := splitTitle(w.Title, w.Subtitle)
		name := seriesKey(w.Series)
		if name == "" {
			name = seriesKey(bookRange.ReplaceAllString(main, " "))
		}
		if name == "" {
			name = seriesKey(bookRange.ReplaceAllString(sub, " "))
		}
		author := surname(w.Authors[0].Name)
		if name == "" || author == "" {
			return nil
		}
		id = nameSeriesPrefix + name + "|" + author
		// A member found by name may carry a provider ID, whose listing is
		// complete.
		found, err := s.Series(ctx, id, want)
		if err != nil {
			s.logger.Debug("metadata collection series not found", "id", w.ForeignID, "series", id, "error", err)
			return nil
		}
		if better := s.providerSeriesID(ctx, cfg, found); better != "" {
			if full, err := s.Series(ctx, better, want); err == nil {
				return full
			}
		}
		return found
	}
	found, err := s.Series(ctx, id, want)
	if err != nil {
		s.logger.Warn("metadata collection series failed", "id", w.ForeignID, "series", id, "error", err)
		return nil
	}
	return found
}

// providerSeriesID asks Hardcover, else Audible, for the ID of a series that
// was found by name, using its first book.
func (s *Service) providerSeriesID(ctx context.Context, cfg Config, d *model.SeriesDetail) string {
	if len(d.Works) == 0 {
		return ""
	}
	first := d.Works[0]
	if len(first.Authors) == 0 {
		return ""
	}
	key := seriesKey(d.Name)
	for _, p := range providers {
		if p.src != srcHardcover && p.src != srcAudible || !cfg.enabled(p.src) {
			continue
		}
		main, _ := splitTitle(first.Title, first.Subtitle)
		found, err := p.search(s, ctx, cfg, searchQuery{title: main, author: first.Authors[0].Name, limit: 10, class: classSeries})
		if err != nil {
			s.logger.Warn("metadata series lookup failed", "provider", p.name, "error", err)
			continue
		}
		for _, c := range found {
			if c.w.SeriesForeignID != "" && seriesKey(c.w.Series) == key {
				return c.w.SeriesForeignID
			}
		}
	}
	return ""
}
