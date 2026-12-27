package metadata

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
)

func serveFile(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/"+name)
	}
}

func serveJSON(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) }
}

// testEndpoints points every provider of cfg at base.
func testEndpoints(cfg Config, base string) Config {
	cfg.OpenLibraryURL, cfg.GoogleBooksURL, cfg.HardcoverURL, cfg.AudibleURL = base+"/ol", base+"/gb", base+"/hc", base+"/au"
	cfg.GoodreadsURL = base + "/gr"
	return cfg
}

// newTestService points every provider at one mux.
func newTestService(t *testing.T, cfg Config, routes map[string]http.HandlerFunc) *Service {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, h := range routes {
		mux.HandleFunc(pattern, h)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s := New(cfg, srv.Client(), slog.New(slog.DiscardHandler))
	s.cfg = testEndpoints(cfg, srv.URL)
	return s
}

var allButHardcover = Config{EnableOpenLibrary: true, EnableGoogleBooks: true, EnableAudible: true}

func searchRoutes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /ol/search.json":          serveFile("ol_search.json"),
		"GET /gb/volumes":              serveFile("gb_search.json"),
		"GET /au/1.0/catalog/products": serveFile("audible_search.json"),
	}
}

func ids(works []model.Work) []string {
	out := make([]string, len(works))
	for i, w := range works {
		out[i] = w.ForeignID
	}
	return out
}

func TestSearchMergesProviders(t *testing.T) {
	s := newTestService(t, allButHardcover, searchRoutes())
	works, err := s.Search(context.Background(), Query{Text: "dune", Languages: []string{"en"}})
	if err != nil {
		t.Fatal(err)
	}
	// The German-only work is filtered; the audio drama has no text match.
	want := []string{"ol:OL893415W", "gb:gbOnly", "audible:B00AUDIOON"}
	if got := ids(works); !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	w := works[0]
	if w.OpenLibraryID != "OL893415W" || w.GoogleID != "B1hSG45JCX4C" {
		t.Errorf("combined IDs = %q, %q", w.OpenLibraryID, w.GoogleID)
	}
	if w.Title != "Dune" || w.Language != "en" || w.PublishedDate != "1965" || w.ISBN13 != "9780441172719" || w.ISBN10 != "0441172717" {
		t.Errorf("unexpected identity fields: %+v", w)
	}
	if w.Description != "Set on the desert planet Arrakis." {
		t.Errorf("description = %q", w.Description)
	}
	if want := "https://books.google.com/books/content?id=B1hSG45JCX4C&zoom=0"; w.CoverURL != want {
		t.Errorf("cover = %q", w.CoverURL)
	}
	if len(w.Authors) != 1 || w.Authors[0] != (model.AuthorRef{ForeignID: "ol:OL79034A", Name: "Frank Herbert"}) {
		t.Errorf("authors = %v", w.Authors)
	}
	a := w.Audiobook
	if a == nil {
		t.Fatal("audiobook not matched")
	}
	if a.ASIN != "B002V1OF70" || a.DurationSeconds != 1262*60 || a.Language != "en" || a.Abridged ||
		!slices.Equal(a.Narrators, []string{"Scott Brick", "Orlagh Cassidy"}) {
		t.Errorf("audiobook = %+v", a)
	}
}

func TestSearchLanguageFilter(t *testing.T) {
	s := newTestService(t, Config{EnableOpenLibrary: true}, searchRoutes())
	for _, tc := range []struct {
		langs []string
		want  int
	}{
		{nil, 2},
		{[]string{"all"}, 2},
		{[]string{"de"}, 2},
		{[]string{"en"}, 1},
		{[]string{"fr"}, 0},
	} {
		works, err := s.Search(context.Background(), Query{Text: "dune", Languages: tc.langs})
		if err != nil {
			t.Fatal(err)
		}
		if len(works) != tc.want {
			t.Errorf("languages %v: %v, want %d results", tc.langs, ids(works), tc.want)
		}
	}
}

func TestSearchPaginatesMergedResults(t *testing.T) {
	s := newTestService(t, allButHardcover, searchRoutes())
	var got []string
	for page := 1; page <= 3; page++ {
		works, err := s.Search(context.Background(), Query{Text: "dune", Languages: []string{"en"}, Page: page, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, ids(works)...)
	}
	// Each page advances; nothing repeats as the providers are asked for more.
	if len(got) != 3 || len(slices.Compact(slices.Sorted(slices.Values(got)))) != 3 {
		t.Fatalf("pages = %v", got)
	}
}

func TestSearchProviderFailure(t *testing.T) {
	routes := searchRoutes()
	routes["GET /gb/volumes"] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }
	cfg := Config{EnableOpenLibrary: true, EnableGoogleBooks: true, GoogleBooksAPIKey: "s3cret"}
	s := newTestService(t, cfg, routes)
	works, err := s.Search(context.Background(), Query{Text: "dune"})
	if err != nil || len(works) != 2 {
		t.Fatalf("partial failure: %v, %v", ids(works), err)
	}

	s.SetConfig(Config{EnableGoogleBooks: true, GoogleBooksAPIKey: "s3cret", GoogleBooksURL: "http://127.0.0.1:0"})
	_, err = s.Search(context.Background(), Query{Text: "dune"})
	if err == nil {
		t.Fatal("want error when every provider fails")
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("error leaks the API key: %v", err)
	}
}

func TestGetRoutesByPrefix(t *testing.T) {
	routes := map[string]http.HandlerFunc{
		"GET /ol/works/OL2W.json": serveJSON(`{"type":{"key":"/type/redirect"},"location":"/works/OL893415W"}`),
		"GET /ol/works/OL893415W.json": serveJSON(`{"title":"Dune","description":{"value":"OL text"},
			"covers":[5],"authors":[{"author":{"key":"/authors/OL79034A"}}]}`),
		"GET /ol/works/OL893415W/editions.json": serveJSON(`{"entries":[
			{"isbn_13":["9783453317178"],"languages":[{"key":"/languages/ger"}],"publishers":["Heyne"]},
			{"isbn_10":["0441172717"],"languages":[{"key":"/languages/eng"}],"publishers":["Ace"],"number_of_pages":592,"publish_date":"June 1990"}]}`),
		"GET /ol/authors/OL79034A.json": serveJSON(`{"name":"Frank Herbert"}`),
		"GET /ol/search.json":           serveFile("ol_search.json"),
		"GET /gb/volumes":               serveFile("gb_search.json"),
		"GET /gb/volumes/B1hSG45JCX4C": serveJSON(`{"id":"B1hSG45JCX4C","volumeInfo":{"title":"Dune",
			"authors":["Frank Herbert"],"language":"en"}}`),
		"GET /au/1.0/catalog/products": serveFile("audible_search.json"),
		"GET /au/1.0/catalog/products/B002V1OF70": serveJSON(`{"product":{"asin":"B002V1OF70","title":"Dune",
			"authors":[{"name":"Frank Herbert"}],"language":"english","format_type":"abridged"}}`),
		"POST /hc": func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("Authorization"); got != "Bearer tok" {
				t.Errorf("authorization = %q", got)
			}
			io.WriteString(w, `{"data":{"books":[{"title":"Hard Book","release_year":2001,
				"contributions":[{"author":{"name":"Some One"}}],"editions":[]}]}}`)
		},
	}
	ctx := context.Background()

	s := newTestService(t, allButHardcover, routes)
	w, err := s.Get(ctx, "ol:OL2W")
	if err != nil {
		t.Fatal(err)
	}
	if w.ForeignID != "ol:OL893415W" || w.Publisher != "Ace" || w.PageCount != 592 || w.ISBN13 != "9780441172719" || w.Language != "en" {
		t.Errorf("ol work = %+v", w)
	}
	if w.GoogleID != "B1hSG45JCX4C" || w.Description != "Set on the desert planet Arrakis." {
		t.Errorf("google enrichment: %q %q", w.GoogleID, w.Description)
	}
	if w.Audiobook == nil || w.Audiobook.ASIN != "B002V1OF70" {
		t.Errorf("audible enrichment = %+v", w.Audiobook)
	}

	// A non-OL ID gains the Open Library identity when OL knows the book.
	for _, id := range []string{"gb:B1hSG45JCX4C", "audible:B002V1OF70"} {
		w, err := s.Get(ctx, id)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if w.ForeignID != "ol:OL893415W" || w.Audiobook == nil {
			t.Errorf("%s: %s %+v", id, w.ForeignID, w.Audiobook)
		}
	}

	s.SetConfig(Config{EnableHardcover: true, HardcoverAPIKey: "Bearer tok", HardcoverURL: s.cfg.HardcoverURL})
	w, err = s.Get(ctx, "hc:42")
	if err != nil {
		t.Fatal(err)
	}
	if w.ForeignID != "hc:42" || w.PublishedDate != "2001" || len(w.Authors) != 1 {
		t.Errorf("hardcover = %+v", w)
	}
}

func TestGetNotFound(t *testing.T) {
	s := newTestService(t, allButHardcover, map[string]http.HandlerFunc{
		"/": http.NotFound,
		// Audible answers unknown ASINs with an empty product.
		"GET /au/1.0/catalog/products/B000000000": serveJSON(`{"product":{"asin":"B000000000"}}`),
	})
	for _, id := range []string{"ol:OL9W", "gb:missing", "audible:B000000000", "ol:../x", "zz:1", "nope"} {
		if _, err := s.Get(context.Background(), id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q) = %v, want ErrNotFound", id, err)
		}
	}
	if _, err := s.Author(context.Background(), "ol:OL9A", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("Author = %v", err)
	}
}

func TestSubjectAndAuthorLanguageFilter(t *testing.T) {
	s := newTestService(t, Config{EnableOpenLibrary: true}, map[string]http.HandlerFunc{
		"GET /ol/search.json": serveFile("ol_search.json"),
		"GET /ol/subjects/science_fiction.json": serveJSON(`{"works":[{"key":"/works/OL3W","title":"Any",
			"cover_id":7,"authors":[{"key":"/authors/OL1A","name":"A B"}]}]}`),
		"GET /ol/authors/OL79034A.json":       serveJSON(`{"name":"Frank Herbert","bio":"Writer","photos":[9]}`),
		"GET /ol/authors/OL79034A/works.json": serveJSON(`{"entries":[{"key":"/works/OL4W","title":"Soul Catcher"}]}`),
	})
	ctx := context.Background()

	works, err := s.Subject(ctx, "Science Fiction", nil, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(works) != 1 || works[0].Authors[0].ForeignID != "ol:OL1A" || works[0].CoverURL == "" {
		t.Errorf("subject = %+v", works)
	}
	works, err = s.Subject(ctx, "science_fiction", []string{"en"}, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(works); !slices.Equal(got, []string{"ol:OL893415W"}) {
		t.Errorf("filtered subject = %v", got)
	}

	a, err := s.Author(ctx, "ol:OL79034A", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Bio != "Writer" || len(a.Works) != 1 || a.Works[0].Authors[0].Name != "Frank Herbert" {
		t.Errorf("author = %+v", a)
	}
}

func TestSameTitle(t *testing.T) {
	book := func(title, subtitle, author string) *candidate {
		return newCandidate(srcGoogle, model.Work{Title: title, Subtitle: subtitle,
			Authors: []model.AuthorRef{{Name: author}}}, nil, nil)
	}
	for _, tc := range []struct {
		a, b *candidate
		want bool
	}{
		{book("Sapiens: A Brief History", "", "Yuval Noah Harari"), book("Sapiens", "", "Harari, Yuval Noah"), true},
		{book("Les Misérables (Classics)", "", "Victor Hugo"), book("Les Miserables", "", "V. Hugo"), true},
		{book("Mistborn: Secret History", "", "Brandon Sanderson"), book("Mistborn", "The Final Empire", "Brandon Sanderson"), false},
		{book("Dune", "", "Frank Herbert"), book("Dune", "", "Brian Herbert Jr."), true},
		{book("Dune", "", "Frank Herbert"), book("Dune", "", "Someone Else"), false},
	} {
		if got := sameTitle(tc.a, tc.b); got != tc.want {
			t.Errorf("sameTitle(%q, %q) = %v", tc.a.w.Title, tc.b.w.Title, got)
		}
	}
}
