package metadata

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

var goodreadsOn = Config{EnableGoodreads: true, GoodreadsAPIKey: "TESTKEY"}

// goodreadsService serves routes with Goodreads' request pacing switched off.
func goodreadsService(t *testing.T, cfg Config, routes map[string]http.HandlerFunc) *Service {
	t.Helper()
	s := newTestService(t, cfg, routes)
	s.grThrottle = newThrottle(0)
	return s
}

func goodreadsWant(title, author, isbn string) *candidate {
	return newCandidate(srcOpenLibrary, model.Work{Title: title, Language: "en",
		Authors: []model.AuthorRef{{Name: author}}}, []string{isbn}, nil)
}

func findGoodreads(t *testing.T, s *Service, want *candidate) *candidate {
	t.Helper()
	i := slices.IndexFunc(providers, func(p provider) bool { return p.src == srcGoodreads })
	c, err := s.findMatch(context.Background(), s.config(), providers[i], want)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGoodreadsMapping(t *testing.T) {
	s := goodreadsService(t, goodreadsOn, map[string]http.HandlerFunc{
		"GET /gr/book/title.xml": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("key") != "TESTKEY" || q.Get("title") != "The Battle of the Labyrinth" || q.Get("author") != "Rick Riordan" {
				t.Errorf("query = %v", q)
			}
			serveFile("goodreads_title_labyrinth.xml")(w, r)
		},
	})
	c := findGoodreads(t, s, goodreadsWant("The Battle of the Labyrinth", "Rick Riordan", ""))
	if c == nil {
		t.Fatal("no match")
	}
	w := c.w
	if w.Title != "The Battle of the Labyrinth" || len(w.Authors) != 1 || w.Authors[0].Name != "Rick Riordan" {
		t.Errorf("title %q, authors %v", w.Title, w.Authors)
	}
	if w.Series != "Percy Jackson and the Olympians" || w.SeriesPosition != "4" || w.SeriesForeignID != "" {
		t.Errorf("series %q #%q (%q)", w.Series, w.SeriesPosition, w.SeriesForeignID)
	}
	if w.Language != "en" || w.PublishedDate != "2008-03-06" || w.PageCount != 361 || w.Publisher != "Disney Hyperion" {
		t.Errorf("language %q, date %q, pages %d, publisher %q", w.Language, w.PublishedDate, w.PageCount, w.Publisher)
	}
	if w.RatingCount != 1278110 || w.Rating < 4.42 || w.Rating > 4.43 {
		t.Errorf("rating %v of %d", w.Rating, w.RatingCount)
	}
	if !strings.HasSuffix(w.CoverURL, "/8130423.jpg") {
		t.Errorf("cover %q", w.CoverURL)
	}
	if strings.Contains(w.Description, "<") || !strings.HasPrefix(w.Description, "Percy Jackson isn't") {
		t.Errorf("description %q", w.Description)
	}
	for _, g := range []string{"Fantasy", "Young Adult", "Mythology", "Middle Grade"} {
		if !slices.Contains(w.Genres, g) {
			t.Errorf("genres %v lack %s", w.Genres, g)
		}
	}
	for _, g := range w.Genres {
		if strings.Contains(g, "-") || strings.EqualFold(g, "owned") || strings.EqualFold(g, "favorites") {
			t.Errorf("shelf %q used as genre", g)
		}
	}
	if w.Sensitive {
		t.Error("marked sensitive")
	}
}

// Goodreads records a translated work's original title, which must not replace
// the title of an English edition.
func TestGoodreadsTranslatedWorkKeepsEditionTitle(t *testing.T) {
	s := goodreadsService(t, goodreadsOn, map[string]http.HandlerFunc{
		"GET /gr/book/title.xml": serveFile("goodreads_title_alchemist.xml"),
	})
	c := findGoodreads(t, s, goodreadsWant("The Alchemist", "Paulo Coelho", ""))
	if c == nil || c.w.Title != "The Alchemist" {
		t.Fatalf("match = %+v", c)
	}
}

func TestGoodreadsISBNLookup(t *testing.T) {
	s := goodreadsService(t, goodreadsOn, map[string]http.HandlerFunc{
		"GET /gr/book/isbn/9781546171461": serveFile("goodreads_isbn_sunrise.xml"),
	})
	c := findGoodreads(t, s, goodreadsWant("Sunrise on the Reaping", "Suzanne Collins", "9781546171461"))
	if c == nil || c.w.Title != "Sunrise on the Reaping" || c.w.Series != "The Hunger Games" || c.w.SeriesPosition != "0.5" {
		t.Fatalf("match = %+v", c)
	}
}

func TestGoodreadsRejectsWrongRecord(t *testing.T) {
	s := goodreadsService(t, goodreadsOn, map[string]http.HandlerFunc{
		"GET /gr/book/isbn/9780441013593": serveFile("goodreads_isbn_wrongbook.xml"),
		"GET /gr/book/title.xml":          http.NotFound,
	})
	if c := findGoodreads(t, s, goodreadsWant("Dune", "Frank Herbert", "9780441013593")); c != nil {
		t.Fatalf("matched %+v", c.w)
	}
}

func TestGoodreadsMissIsRememberedForADay(t *testing.T) {
	var calls atomic.Int32
	s := goodreadsService(t, goodreadsOn, map[string]http.HandlerFunc{
		"GET /gr/": func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			http.NotFound(w, r)
		},
	})
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	want := goodreadsWant("Dune", "Frank Herbert", "9780441013593")
	for range 2 {
		if c := findGoodreads(t, s, want); c != nil {
			t.Fatalf("matched %+v", c.w)
		}
	}
	if got := calls.Load(); got != 2 { // ISBN, then title
		t.Fatalf("%d requests, want 2", got)
	}
	now = now.Add(25 * time.Hour)
	findGoodreads(t, s, want)
	if got := calls.Load(); got != 4 {
		t.Fatalf("%d requests after a day, want 4", got)
	}
}

func TestGoodreadsIsOnlyAFallback(t *testing.T) {
	routes := searchRoutes()
	routes["GET /gr/"] = func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("Goodreads asked: %s", r.URL.Path)
	}
	cfg := allButHardcover
	cfg.EnableGoodreads, cfg.GoodreadsAPIKey = true, "TESTKEY"
	s := goodreadsService(t, cfg, routes)
	if _, err := s.Search(context.Background(), Query{Text: "dune"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetPinned(context.Background(), "gr:8130423", model.ProviderIDs{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("gr page: %v", err)
	}
}

func TestGoodreadsEnrichesOnlyGaps(t *testing.T) {
	for name, tc := range map[string]struct {
		subjects, genre string
	}{
		"Open Library junk only":          {`["Translations into Indonesian","nyt:series_books=2008-01-05"]`, "Fantasy"},
		"Goodreads outranks Open Library": {`["Camps"]`, "Fantasy"},
	} {
		s := goodreadsService(t, Config{EnableOpenLibrary: true, EnableGoodreads: true, GoodreadsAPIKey: "TESTKEY"},
			map[string]http.HandlerFunc{
				"GET /ol/works/OL1W.json": serveJSON(`{"title":"The Battle of the Labyrinth","description":"Mine",
					"subjects":` + tc.subjects + `,"authors":[{"author":{"key":"/authors/OL1A"}}]}`),
				"GET /ol/works/OL1W/editions.json": serveJSON(`{"entries":[]}`),
				"GET /ol/works/OL1W/ratings.json":  serveJSON(`{}`),
				"GET /ol/authors/OL1A.json":        serveJSON(`{"name":"Rick Riordan"}`),
				"GET /gr/book/title.xml":           serveFile("goodreads_title_labyrinth.xml"),
			})
		w, err := s.GetPinned(context.Background(), "ol:OL1W", model.ProviderIDs{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if w.ForeignID != "ol:OL1W" || w.Description != "Mine" || w.Series != "Percy Jackson and the Olympians" ||
			w.SeriesPosition != "4" || !strings.HasPrefix(w.SeriesForeignID, nameSeriesPrefix) ||
			len(w.Genres) == 0 || w.Genres[0] != tc.genre {
			t.Errorf("%s: %+v", name, w)
		}
	}
}

// Library books are refreshed by pinned Hardcover ID, so the by-ID record has to
// carry genres for them to outrank the other providers'.
func TestHardcoverBookGenres(t *testing.T) {
	s := goodreadsService(t, Config{EnableHardcover: true, HardcoverAPIKey: "k"}, map[string]http.HandlerFunc{
		"POST /hc": serveJSON(`{"data":{"books":[{"id":1,"title":"Night","cached_tags":{
			"Genre":[{"tag":"Memoir"},{"tag":"General"},{"tag":"History"}],
			"Tag":[{"tag":"Holocaust"}]}}]}}`),
	})
	w, err := s.GetPinned(context.Background(), "hc:1", model.ProviderIDs{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(w.Genres, []string{"Memoir", "History"}) || !w.Sensitive {
		t.Errorf("genres = %q, sensitive = %v", w.Genres, w.Sensitive)
	}
}

func TestGoodreadsTestNeedsKey(t *testing.T) {
	s := goodreadsService(t, Config{}, nil)
	if err := s.Test(context.Background(), "goodreads"); err == nil || !strings.Contains(err.Error(), "API key is required") {
		t.Fatalf("err = %v", err)
	}
}

func TestGoodreadsCoverAndDescription(t *testing.T) {
	if got := grCover("https://i.gr-assets.com/books/1l/5._SX98_.jpg"); got != "https://i.gr-assets.com/books/1l/5.jpg" {
		t.Errorf("cover = %q", got)
	}
	if got := grCover("https://s.gr-assets.com/assets/nophoto/book/111x148.png"); got != "" {
		t.Errorf("placeholder cover = %q", got)
	}
	if got := grDescription("<i>This is an alternate cover edition.</i><br /><br /><i>Dune</i> is a planet."); got != "Dune is a planet." {
		t.Errorf("description = %q", got)
	}
}
