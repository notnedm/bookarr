package metadata

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/notnedm/bookarr/internal/model"
)

// Comics are found through /search.json: the subjects API carries no languages
// and ranks by edition count, which puts Shakespeare and Defoe first because
// Open Library files their comic adaptations under the original work. The
// edition cap and the publication year keep such classics out.
const comicsNarrow = ` first_publish_year:[1975 TO *] edition_count:[1 TO 80]`

const (
	marvelPublishers = `publisher:("Marvel Comics" OR "Marvel Worldwide" OR "Marvel Enterprises" OR "Marvel Publishing")`
	heroSubjects     = `subject:(superheroes OR superhero OR "spider-man" OR "x-men" OR avengers)`
)

var comicsQueries = map[string]string{
	"graphic-novels": `subject_key:"graphic_novels" publisher:(Graphix OR "Image Comics" OR "Dark Horse" OR "DC Comics" OR Vertigo OR ` +
		`Fantagraphics OR "First Second" OR "Drawn & Quarterly" OR "IDW Publishing" OR "Oni Press" OR Pantheon)`,
	"manga":       `subject:manga publisher:("VIZ Media" OR "Kodansha Comics" OR "Yen Press" OR Tokyopop OR "Seven Seas")`,
	"superheroes": `subject:(superheroes OR superhero) subject:("comic books, strips" OR "graphic novels") -subject:manga`,
	"dc":          `publisher:"DC Comics" subject:(comics OR "graphic novels" OR "comic books")`,
	"marvel":      marvelPublishers + ` subject:(comics OR "graphic novels" OR "comic books") ` + heroSubjects,
}

// Comics returns one page of a comics shelf, most-read first. tab is
// "graphic-novels", "manga", "superheroes", "dc" or "marvel"; any other is
// ErrNotFound. Covers, and titles not written in Latin script, come from an
// edition in a requested language (English when unfiltered).
func (s *Service) Comics(ctx context.Context, tab string, languages []string, page, limit int) ([]model.Work, error) {
	query, ok := comicsQueries[tab]
	if !ok {
		return nil, ErrNotFound
	}
	page, limit = paging(page, limit)
	want := languageFilter(languages)
	display := "en"
	if len(want) > 0 {
		display = want[0]
	}
	v := url.Values{
		"q":      {query + comicsNarrow},
		"sort":   {"readinglog"},
		"fields": {olFields + ",editions,editions.key,editions.title,editions.cover_i,editions.language"},
		"lang":   {display},
		"limit":  {strconv.Itoa(limit)},
		"offset": {strconv.Itoa((page - 1) * limit)},
	}
	// The parameter takes one language; several are filtered locally.
	if len(want) == 1 {
		if code := marcCode(want[0]); code != "" {
			v.Set("language", code)
		}
	}
	var res struct {
		Docs []struct {
			olDoc
			Editions struct {
				Docs []olDoc `json:"docs"`
			} `json:"editions"`
		} `json:"docs"`
	}
	cfg := s.config()
	if err := s.fetch(ctx, request{url: cfg.olBase() + "/search.json?" + v.Encode(), class: classSubject}, &res); err != nil {
		return nil, fmt.Errorf("metadata: comics %s: %w", tab, err)
	}
	works := make([]model.Work, 0, len(res.Docs))
	for i := range res.Docs {
		d := &res.Docs[i]
		c := d.candidate(cfg.olCovers(), want)
		if c == nil || !languageAllowed(c.langs, want) {
			continue
		}
		w := c.w
		if e := first(d.Editions.Docs); slices.Contains(normLangs(e.Language), display) {
			if cover := olCover(cfg.olCovers(), "b", e.CoverI); cover != "" {
				w.CoverURL = cover
			}
			if e.Title != "" && !latinTitle(w.Title) && latinTitle(e.Title) {
				w.Title, w.Subtitle = e.Title, ""
			}
		}
		works = append(works, w)
	}
	return works, nil
}

// latinTitle reports whether every letter of s is Latin.
func latinTitle(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) })
}

// Curated is a series or author collection worth browsing.
type Curated struct {
	Kind      string            `json:"kind"` // "series" | "author"
	ForeignID string            `json:"foreignId"`
	Name      string            `json:"name"`
	Authors   []model.AuthorRef `json:"authors"`
	CoverURL  string            `json:"coverUrl,omitempty"`
	BookCount int               `json:"bookCount"`
}

const (
	kindSeries = "series"
	kindAuthor = "author"
)

// curatedEntry names one curated collection. asin, when set, is the Audible
// series used in preference to id while Audible is enabled: for those series a
// search by name finds nothing or only a few of the books.
type curatedEntry struct{ kind, id, name, author, asin string }

func curatedSeries(name, key, author, asin string) curatedEntry {
	return curatedEntry{kindSeries, nameSeriesPrefix + key + "|" + surname(author), name, author, asin}
}

var curatedList = []curatedEntry{
	curatedSeries("Percy Jackson & the Olympians", "percy jackson and the olympians", "Rick Riordan", ""),
	curatedSeries("The Hunger Games", "the hunger games", "Suzanne Collins", ""),
	curatedSeries("Harry Potter", "harry potter", "J.K. Rowling", "B0182NWM9I"),
	{kind: kindAuthor, id: "ol:OL21594A", name: "Jane Austen", author: "Jane Austen"},
	curatedSeries("His Dark Materials", "his dark materials", "Philip Pullman", ""),
	curatedSeries("The Chronicles of Narnia", "the chronicles of narnia", "C.S. Lewis", "B0070Z9DM4"),
	curatedSeries("The Lord of the Rings", "the lord of the rings", "J.R.R. Tolkien", ""),
	curatedSeries("Discworld", "discworld", "Terry Pratchett", "B006K1LRQO"),
	curatedSeries("Hercule Poirot", "hercule poirot", "Agatha Christie", "B005NAN9TG"),
	curatedSeries("The Wheel of Time", "the wheel of time", "Robert Jordan", "B005NB81EI"),
	curatedSeries("The Stormlight Archive", "the stormlight archive", "Brandon Sanderson", ""),
	curatedSeries("Mistborn", "mistborn", "Brandon Sanderson", ""),
	curatedSeries("Dune", "dune", "Frank Herbert", "B005NALAG0"),
	{kind: kindAuthor, id: "ol:OL27695A", name: "Agatha Christie", author: "Agatha Christie"},
	curatedSeries("Throne of Glass", "throne of glass", "Sarah J. Maas", ""),
	curatedSeries("A Song of Ice and Fire", "a song of ice and fire", "George R.R. Martin", ""),
	curatedSeries("Earthsea", "the earthsea quartet", "Ursula K. Le Guin", ""),
}

const (
	curatedTTL         = 24 * time.Hour
	curatedEmptyTTL    = time.Minute // nothing resolved: the providers are down
	curatedTimeout     = 2 * time.Minute
	curatedConcurrency = 4
)

// curatedCache holds the resolved curated list per configuration and language
// filter. The zero value is ready to use.
type curatedCache struct {
	mu      sync.Mutex
	entries map[curatedKey]*curatedResult
}

type curatedKey struct{ gen, langs string }

// curatedResult is being resolved until done is closed.
type curatedResult struct {
	done    chan struct{}
	list    []Curated
	expires time.Time
}

// CuratedSeries resolves the curated series and author collections, skipping
// those no provider knows. Results are cached for a day and concurrent callers
// share one resolution. The returned slice must not be modified.
func (s *Service) CuratedSeries(ctx context.Context, languages []string) ([]Curated, error) {
	want := languageFilter(languages)
	s.mu.RLock()
	key := curatedKey{s.gen, strings.Join(want, ",")}
	s.mu.RUnlock()

	c := &s.curated
	c.mu.Lock()
	res := c.entries[key]
	if res != nil {
		select {
		case <-res.done:
			if !s.now().Before(res.expires) {
				res = nil
			}
		default:
		}
	}
	if res == nil {
		if c.entries == nil {
			c.entries = map[curatedKey]*curatedResult{}
		}
		for k := range c.entries {
			if k.gen != key.gen {
				delete(c.entries, k)
			}
		}
		res = &curatedResult{done: make(chan struct{})}
		c.entries[key] = res
		// A caller going away must not spoil the answer for the others.
		go s.resolveCurated(context.WithoutCancel(ctx), want, res)
	}
	c.mu.Unlock()

	select {
	case <-res.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if len(res.list) == 0 {
		return nil, errors.New("metadata: curated series: nothing could be resolved")
	}
	return res.list, nil
}

func (s *Service) resolveCurated(ctx context.Context, want []string, res *curatedResult) {
	ctx, cancel := context.WithTimeout(ctx, curatedTimeout)
	defer cancel()
	defer close(res.done)

	found := make([]*Curated, len(curatedList))
	slots := make(chan struct{}, curatedConcurrency)
	var wg sync.WaitGroup
	for i, e := range curatedList {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			item, err := s.resolveEntry(ctx, e, want)
			if err != nil {
				s.logger.Warn("curated series lookup failed", "id", e.id, "error", err)
				return
			}
			found[i] = item
		}()
	}
	wg.Wait()

	list := make([]Curated, 0, len(found))
	for _, item := range found {
		if item != nil {
			list = append(list, *item)
		}
	}
	ttl := curatedTTL
	if len(list) == 0 {
		ttl = curatedEmptyTTL
	}
	res.list, res.expires = list, s.now().Add(ttl)
}

func (s *Service) resolveEntry(ctx context.Context, e curatedEntry, want []string) (*Curated, error) {
	item := &Curated{Kind: e.kind, ForeignID: e.id, Name: e.name, Authors: []model.AuthorRef{{Name: e.author}}}
	if e.kind == kindAuthor {
		a, err := s.Author(ctx, e.id, want)
		if err != nil {
			return nil, err
		}
		item.Authors[0].ForeignID = a.ForeignID
		return item.fill(a.Works)
	}
	ids := []string{e.id}
	if e.asin != "" && s.config().EnableAudible {
		ids = []string{audibleSeriesPrefix + e.asin, e.id}
	}
	var err error
	for _, id := range ids {
		var d *model.SeriesDetail
		if d, err = s.Series(ctx, id, want); err == nil {
			item.ForeignID = id
			return item.fill(d.Works)
		}
	}
	return nil, err
}

// fill sets the book count and the cover, the first book's when it has one.
func (item *Curated) fill(works []model.Work) (*Curated, error) {
	// One book is a search hit, not a collection worth a card.
	if len(works) < 2 {
		return nil, ErrNotFound
	}
	item.BookCount = len(works)
	for _, w := range works {
		if w.CoverURL != "" && (item.CoverURL == "" || w.SeriesPosition == "1") {
			item.CoverURL = w.CoverURL
			if w.SeriesPosition == "1" {
				break
			}
		}
	}
	return item, nil
}
