// Package metadata looks books up in Open Library, Google Books, Hardcover and
// Audible (with Goodreads as an optional fallback), merges the answers into one
// model.Work per book and applies the language filter.
package metadata

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// ErrNotFound reports that a provider has no record for the requested ID.
var ErrNotFound = errors.New("metadata: not found")

// Config selects and configures the metadata providers.
type Config struct {
	EnableOpenLibrary bool   `json:"enableOpenLibrary"`
	EnableGoogleBooks bool   `json:"enableGoogleBooks"`
	EnableHardcover   bool   `json:"enableHardcover"`
	EnableAudible     bool   `json:"enableAudible"`
	EnableGoodreads   bool   `json:"enableGoodreads"`
	GoogleBooksAPIKey string `json:"googleBooksApiKey"` // optional
	HardcoverAPIKey   string `json:"hardcoverApiKey"`   // required for Hardcover
	GoodreadsAPIKey   string `json:"goodreadsApiKey"`   // required for Goodreads
	AudibleRegion     string `json:"audibleRegion"`     // "us","uk","ca","au","de","fr","it","es","in","jp"; default "us"

	// Endpoint overrides (mirrors, tests, demos); empty means the public one.
	OpenLibraryURL       string `json:"openLibraryUrl"`
	OpenLibraryCoversURL string `json:"openLibraryCoversUrl"`
	GoogleBooksURL       string `json:"googleBooksUrl"`
	HardcoverURL         string `json:"hardcoverUrl"`
	AudibleURL           string `json:"audibleUrl"` // replaces the regional API host
	GoodreadsURL         string `json:"goodreadsUrl"`
}

// Query is a metadata search.
type Query struct {
	Text, Author string
	Languages    []string // ISO 639-1; empty or ["all"] disables filtering
	Page, Limit  int
}

const (
	defaultLimit = 20
	maxLimit     = 100
)

// Service queries the metadata providers. It is safe for concurrent use.
type Service struct {
	hc     *http.Client
	logger *slog.Logger
	cache  *cache

	curated curatedCache

	mu    sync.RWMutex
	cfg   Config
	gen   string // fingerprint of cfg, part of every cache key
	store Store

	// Hosts that answered 429/503, with the time they may be asked again.
	coolMu   sync.Mutex
	cooldown map[string]time.Time

	grThrottle throttle

	now func() time.Time // overridden by tests
}

// New returns a Service. A nil client or logger selects the default one.
func New(cfg Config, hc *http.Client, logger *slog.Logger) *Service {
	if hc == nil {
		hc = http.DefaultClient
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		hc:         hc,
		logger:     logger,
		cache:      newCache(cacheEntries, cacheBytes),
		cfg:        cfg,
		gen:        generation(cfg),
		grThrottle: newThrottle(goodreadsInterval),
		now:        time.Now,
	}
}

// SetConfig replaces the configuration. Responses cached under other settings
// are no longer used.
func (s *Service) SetConfig(cfg Config) {
	s.mu.Lock()
	s.cfg, s.gen = cfg, generation(cfg)
	s.mu.Unlock()
	s.cache.clear()
}

func (s *Service) config() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// searchQuery is one provider lookup. text is free text; title/author/isbn are
// the structured form used to find a known book.
type searchQuery struct {
	text, title, author, isbn string
	langs                     []string // normalised; nil means any
	limit                     int
	class                     cacheClass // zero means classSearch
	noCache                   bool
}

// request applies the query's cache policy to a provider call.
func (q searchQuery) request(url string) request {
	if q.class.name == "" {
		q.class = classSearch
	}
	return request{url: url, class: q.class, noCache: q.noCache}
}

type provider struct {
	name   string
	prefix string // of its foreign IDs
	src    source
	search func(*Service, context.Context, Config, searchQuery) ([]*candidate, error)
	get    func(*Service, context.Context, Config, string) (*candidate, error)
	pinned func(model.ProviderIDs) string
}

// providers is in merge-precedence order.
var providers = []provider{
	{"openlibrary", "ol", srcOpenLibrary, (*Service).olSearch,
		func(s *Service, ctx context.Context, _ Config, id string) (*candidate, error) {
			return s.olWork(ctx, id)
		},
		func(p model.ProviderIDs) string { return p.OpenLibraryID }},
	{"googlebooks", "gb", srcGoogle, (*Service).gbSearch, (*Service).gbVolume,
		func(p model.ProviderIDs) string { return p.GoogleID }},
	{"hardcover", "hc", srcHardcover, (*Service).hcSearch, (*Service).hcBook,
		func(p model.ProviderIDs) string { return p.HardcoverID }},
	{"audible", "audible", srcAudible, (*Service).audibleSearch, (*Service).audibleProduct,
		func(p model.ProviderIDs) string { return p.ASIN }},
	{"goodreads", "gr", srcGoodreads, (*Service).goodreadsSearch, goodreadsBook,
		func(model.ProviderIDs) string { return "" }},
}

func (c Config) enabled(src source) bool {
	switch src {
	case srcOpenLibrary:
		return c.EnableOpenLibrary
	case srcGoogle:
		return c.EnableGoogleBooks
	case srcHardcover:
		return c.EnableHardcover && c.HardcoverAPIKey != ""
	case srcAudible:
		return c.EnableAudible
	case srcGoodreads:
		return c.EnableGoodreads && c.GoodreadsAPIKey != ""
	}
	return false
}

// Search queries every enabled provider concurrently and returns the merged,
// language-filtered page. A failing provider is skipped unless all of them fail.
func (s *Service) Search(ctx context.Context, q Query) ([]model.Work, error) {
	q.Text, q.Author = strings.TrimSpace(q.Text), strings.TrimSpace(q.Author)
	if q.Text == "" && q.Author == "" {
		return []model.Work{}, nil
	}
	page, limit := paging(q.Page, q.Limit)
	sq := searchQuery{
		text:   q.Text,
		author: q.Author,
		langs:  languageFilter(q.Languages),
		// Each provider returns its first page*limit hits so that slicing the
		// merged list yields stable pages.
		limit: page * limit,
	}
	clusters, err := s.searchClusters(ctx, s.config(), sq)
	if err != nil {
		return nil, err
	}
	start := min((page-1)*limit, len(clusters))
	end := min(start+limit, len(clusters))
	works := make([]model.Work, 0, end-start)
	for _, cl := range clusters[start:end] {
		works = append(works, cl.work())
	}
	return works, nil
}

// searchClusters asks every enabled provider but the fallback ones and groups
// the language-allowed answers by book, best first.
func (s *Service) searchClusters(ctx context.Context, cfg Config, sq searchQuery) ([]*cluster, error) {
	lists := make([][]*candidate, len(providers))
	errs := make([]error, len(providers))
	var wg sync.WaitGroup
	enabled := 0
	for i, p := range providers {
		if p.src.fallback() || !cfg.enabled(p.src) {
			continue
		}
		enabled++
		wg.Add(1)
		go func() {
			defer wg.Done()
			lists[i], errs[i] = p.search(s, ctx, cfg, sq)
			if errs[i] != nil {
				errs[i] = fmt.Errorf("%s: %w", p.name, errs[i])
			}
		}()
	}
	if enabled == 0 {
		return nil, errors.New("metadata: no provider is enabled")
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	failed := 0
	for _, err := range errs {
		if err != nil {
			failed++
			s.logger.Warn("metadata search failed", "error", err)
		}
	}
	if failed == enabled {
		return nil, fmt.Errorf("metadata: search: %w", errors.Join(errs...))
	}

	// Interleave by provider rank, Open Library first at every rank.
	var m merger
	for rank, more := 0, true; more; rank++ {
		more = false
		for _, list := range lists {
			if rank >= len(list) {
				continue
			}
			more = true
			if c := list[rank]; languageAllowed(c.langs, sq.langs) {
				m.add(c)
			}
		}
	}
	return m.clusters, nil
}

// Get returns the full record for foreignID, merged with matches from the other
// enabled providers and enriched with Audible audiobook details and, for
// omnibus editions, the works they collect.
func (s *Service) Get(ctx context.Context, foreignID string) (*model.Work, error) {
	return s.GetPinned(ctx, foreignID, model.ProviderIDs{})
}

// GetPinned is Get for a record the caller has already seen: a provider named
// in pins contributes exactly that record instead of a search match. A pin of
// foreignID's own provider is ignored, as is (in favour of a search) a pinned
// record of another format than foreignID's.
func (s *Service) GetPinned(ctx context.Context, foreignID string, pins model.ProviderIDs) (*model.Work, error) {
	prefix, id, ok := strings.Cut(foreignID, ":")
	i := slices.IndexFunc(providers, func(p provider) bool { return p.prefix == prefix })
	if !ok || i < 0 || providers[i].src.fallback() {
		return nil, ErrNotFound
	}
	cfg := s.config()
	primary, err := providers[i].get(s, ctx, cfg, id)
	if err != nil {
		return nil, fmt.Errorf("metadata: get %s: %w", foreignID, err)
	}

	// keys() caches on first use; compute it before the goroutines share primary.
	primary.keys()
	matches := make([]*candidate, len(providers))
	var wg sync.WaitGroup
	for i, p := range providers {
		if p.src == primary.src || !cfg.enabled(p.src) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			match, err := s.enrichment(ctx, cfg, p, primary, p.pinned(pins))
			if err != nil {
				s.logger.Warn("metadata enrichment failed", "provider", p.name, "id", foreignID, "error", err)
			}
			matches[i] = match
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cl := &cluster{members: []*candidate{primary}}
	for _, match := range matches {
		if match != nil {
			cl.members = append(cl.members, match)
		}
	}
	w := cl.work()
	w.Collection = s.collection(ctx, cfg, &w)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &w, nil
}

// enrichment is the provider's record of want: the pinned one if any, else a
// search match.
func (s *Service) enrichment(ctx context.Context, cfg Config, p provider, want *candidate, pin string) (*candidate, error) {
	if pin != "" {
		c, err := p.get(s, ctx, cfg, pin)
		if err != nil || sameFormat(want, c) {
			return c, err
		}
		// Books stored before formats were told apart carry such ids.
		s.logger.Warn("ignoring pinned record of another format", "provider", p.name, "id", pin, "for", want.w.ForeignID)
	}
	return s.findMatch(ctx, cfg, p, want)
}

// findMatch looks for the provider's record of the book described by want,
// first by ISBN and then by title and author.
func (s *Service) findMatch(ctx context.Context, cfg Config, p provider, want *candidate) (*candidate, error) {
	lang := want.w.Language
	var queries []searchQuery
	// Audible has no ISBN lookup.
	if want.w.ISBN13 != "" && p.src != srcAudible {
		queries = append(queries, searchQuery{isbn: want.w.ISBN13, limit: 5})
	}
	if want.w.Title != "" && len(want.w.Authors) > 0 {
		main, _ := splitTitle(want.w.Title, want.w.Subtitle)
		queries = append(queries, searchQuery{title: main, author: want.w.Authors[0].Name, limit: 10})
	}
	for _, q := range queries {
		q.class = classWork
		if lang != "" {
			q.langs = []string{lang}
		}
		found, err := p.search(s, ctx, cfg, q)
		if err != nil {
			return nil, err
		}
		var best *candidate
		for _, c := range found {
			// A translation must not supply the description or narrators.
			if !sameBook(want, c) || (lang != "" && !languageAllowed(c.langs, q.langs)) {
				continue
			}
			if c.w.Audiobook == nil || !c.w.Audiobook.Abridged {
				return c, nil
			}
			if best == nil {
				best = c
			}
		}
		if best != nil {
			return best, nil
		}
	}
	return nil, nil
}

// Trending returns today's trending works on Open Library.
func (s *Service) Trending(ctx context.Context, languages []string, page, limit int) ([]model.Work, error) {
	page, limit = paging(page, limit)
	works, err := s.olTrending(ctx, languageFilter(languages), page, limit)
	if err != nil {
		return nil, fmt.Errorf("metadata: trending: %w", err)
	}
	return works, nil
}

// Subject returns works filed under an Open Library subject.
func (s *Service) Subject(ctx context.Context, subject string, languages []string, page, limit int) ([]model.Work, error) {
	slug := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(subject)), " ", "_")
	if slug == "" || strings.ContainsAny(slug, `/\"`) || slug == "." || slug == ".." {
		return nil, ErrNotFound
	}
	page, limit = paging(page, limit)
	works, err := s.olSubject(ctx, slug, languageFilter(languages), page, limit)
	if err != nil {
		return nil, fmt.Errorf("metadata: subject %s: %w", subject, err)
	}
	return works, nil
}

// Author returns an author page. Only Open Library authors ("ol:OL…A") exist.
func (s *Service) Author(ctx context.Context, foreignID string, languages []string) (*model.AuthorDetail, error) {
	id, ok := strings.CutPrefix(foreignID, "ol:")
	if !ok {
		return nil, ErrNotFound
	}
	a, err := s.olAuthorDetail(ctx, id, languageFilter(languages))
	if err != nil {
		return nil, fmt.Errorf("metadata: author %s: %w", foreignID, err)
	}
	return a, nil
}

// Test performs one uncached search against provider with the current
// credentials, whether or not the provider is enabled.
func (s *Service) Test(ctx context.Context, name string) error {
	i := slices.IndexFunc(providers, func(p provider) bool { return p.name == name })
	if i < 0 {
		return fmt.Errorf("metadata: unknown provider %q", name)
	}
	cfg := s.config()
	if src := providers[i].src; src == srcHardcover && cfg.HardcoverAPIKey == "" ||
		src == srcGoodreads && cfg.GoodreadsAPIKey == "" {
		return fmt.Errorf("metadata: %s: API key is required", name)
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if _, err := providers[i].search(s, ctx, cfg, searchQuery{text: "dune", limit: 1, noCache: true}); err != nil {
		return fmt.Errorf("metadata: %s: %w", name, err)
	}
	return nil
}

func paging(page, limit int) (int, int) {
	if limit <= 0 {
		limit = defaultLimit
	}
	// The page cap keeps page*limit from overflowing.
	return min(max(page, 1), 1000), min(limit, maxLimit)
}

const (
	requestTimeout = 10 * time.Second
	cacheEntries   = 1000
	cacheBytes     = 16 << 20
)
