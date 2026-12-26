package metadata

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

func positions(works []model.Work) []string {
	out := make([]string, len(works))
	for i, w := range works {
		out[i] = w.SeriesPosition + " " + w.Title
	}
	return out
}

func TestHardcoverSeriesOrderAndDedupe(t *testing.T) {
	book := func(id, title, position, lang, extra string) string {
		return `{"id":` + id + `,"title":"` + title + `",` + extra + `"contributions":[{"author":{"name":"Ann Writer"}}],
			"book_series":[{"position":` + position + `}],"editions":[{"language":{"code2":"` + lang + `"}}]}`
	}
	// Books arrive most popular first.
	books := strings.Join([]string{
		book("3", "Third", "3", "en", ""),
		book("9", "Zweite", "2", "de", ""),
		book("2", "Second", "2", "en", ""),
		book("20", "Second (Illustrated)", "2", "en", ""),
		book("5", "Side Story", "null", "en", ""),
		book("4", "Interlude", "2.5", "en", ""),
		book("1", "First", "1", "en", ""),
		book("8", "The Box", "1", "en", `"compilation":true,`),
	}, ",")
	s := newTestService(t, Config{EnableHardcover: true, HardcoverAPIKey: "k"}, map[string]http.HandlerFunc{
		"POST /hc": serveJSON(`{"data":{"series":[{"name":"Saga","author":{"name":"Ann Writer"}}],"books":[` + books + `]}}`),
	})
	d, err := s.Series(context.Background(), "hc:series:7", []string{"en"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1 First", "2 Second", "2.5 Interlude", "3 Third", " Side Story"}
	if got := positions(d.Works); !slices.Equal(got, want) {
		t.Fatalf("works = %q, want %q", got, want)
	}
	if d.Name != "Saga" || d.ForeignID != "hc:series:7" || d.Works[0].SeriesForeignID != "hc:series:7" || d.Works[0].ForeignID != "hc:1" {
		t.Errorf("detail = %+v", d)
	}
}

func TestAudibleSeries(t *testing.T) {
	s := newTestService(t, Config{EnableAudible: true}, map[string]http.HandlerFunc{
		"GET /au/1.0/catalog/products/B00SERIES0": serveJSON(`{"product":{"asin":"B00SERIES0","title":"Saga","relationships":[
			{"asin":"B000000002","relationship_to_product":"child","relationship_type":"series","sequence":"2"},
			{"asin":"B000000001","relationship_to_product":"child","relationship_type":"series","sequence":"1"},
			{"asin":"B000000003","relationship_to_product":"child","relationship_type":"series","sequence":"1-2"}]}}`),
		"GET /au/1.0/catalog/products": func(w http.ResponseWriter, r *http.Request) {
			if got := r.URL.Query().Get("asins"); got != "" && got != "B000000002,B000000001" {
				t.Errorf("asins = %q", got)
			}
			io.WriteString(w, `{"products":[
				{"asin":"B000000002","title":"Second","authors":[{"name":"Ann Writer"}],"language":"english"},
				{"asin":"B000000001","title":"First","authors":[{"name":"Ann Writer"}],"language":"english",
					"series":[{"asin":"B00SERIES0","title":"Saga","sequence":"1"}]}]}`)
		},
	})
	d, err := s.Series(context.Background(), "audible:series:B00SERIES0", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := positions(d.Works); !slices.Equal(got, []string{"1 First", "2 Second"}) {
		t.Fatalf("works = %q", got)
	}
	w, err := s.Search(context.Background(), Query{Text: "saga"})
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(w, func(w model.Work) bool { return w.Title == "First" }); i < 0 || w[i].SeriesForeignID != "audible:series:B00SERIES0" {
		t.Errorf("search series id: %+v", w)
	}
}

// gbLibrary answers Google Books searches from a fixed shelf, matching the
// quoted title when one is asked for.
func gbLibrary(titles ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, wanted, byTitle := strings.Cut(r.URL.Query().Get("q"), `intitle:"`)
		wanted, _, _ = strings.Cut(wanted, `"`)
		var items []string
		for i, title := range titles {
			main, _ := splitTitle(title, "")
			if !byTitle || strings.EqualFold(main, wanted) {
				items = append(items, `{"id":"v`+string(rune('a'+i))+`","volumeInfo":{"title":"`+title+`","authors":["Ann Writer"],"language":"en"}}`)
			}
		}
		io.WriteString(w, `{"items":[`+strings.Join(items, ",")+`]}`)
	}
}

var gbOnly = Config{EnableGoogleBooks: true}

func TestNameSeriesFallback(t *testing.T) {
	s := newTestService(t, gbOnly, map[string]http.HandlerFunc{
		"GET /gb/volumes": gbLibrary("Two (The Saga, #2)", "Unrelated (Other, #1)", "One (Saga, Book 1)", "Saga Companion"),
	})
	ctx := context.Background()
	d, err := s.Series(ctx, "name:saga|writer", []string{"en"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(d.Works); !slices.Equal(got, []string{"gb:vc", "gb:va"}) {
		t.Fatalf("works = %v", got)
	}
	if w := d.Works[0]; w.SeriesForeignID != "name:saga|writer" || w.SeriesPosition != "1" {
		t.Errorf("first = %+v", w)
	}
	found, err := s.Search(ctx, Query{Text: "one"})
	if err != nil || len(found) == 0 || found[0].SeriesForeignID != "name:the saga|writer" {
		t.Errorf("search series id = %+v, %v", found, err)
	}
	for _, id := range []string{"name:nothing|writer", "name:saga|stranger", "name:saga", "bogus:1", "hc:series:x"} {
		if _, err := s.Series(ctx, id, nil); !errors.Is(err, ErrNotFound) {
			t.Errorf("Series(%q) = %v, want ErrNotFound", id, err)
		}
	}
}

func TestBoxSetOnlySeries(t *testing.T) {
	box := `{"asin":"B000000009","title":"The Ember Trilogy","authors":[{"name":"Ann Writer"}],
		"series":[{"title":"Ember","sequence":"1-3"}]}`
	s := newTestService(t, Config{EnableAudible: true}, map[string]http.HandlerFunc{
		"GET /au/1.0/catalog/products":            serveJSON(`{"products":[` + box + `]}`),
		"GET /au/1.0/catalog/products/B000000009": serveJSON(`{"product":` + box + `}`),
	})
	ctx := context.Background()
	if _, err := s.Series(ctx, "name:ember|writer", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("Series = %v, want ErrNotFound", err)
	}
	w, err := s.Get(ctx, "audible:B000000009")
	if err != nil || w.Collection != nil {
		t.Errorf("Get = %+v, %v", w, err)
	}
}

func TestCollectionDetection(t *testing.T) {
	shelf := []string{
		"The Martian", "Artemis", "Project Hail Mary",
		"Dawn (Ember, #1)", "Noon (Ember, #2)", "Dusk (Ember, #3)", "Night (Ember, #4)",
	}
	volume := func(title string) http.HandlerFunc {
		return serveJSON(`{"id":"x","volumeInfo":{"title":"` + title + `","authors":["Ann Writer"],"language":"en"}}`)
	}
	s := newTestService(t, gbOnly, map[string]http.HandlerFunc{
		"GET /gb/volumes":         gbLibrary(shelf...),
		"GET /gb/volumes/slashes": volume("The Martian / Artemis / Project Hail Mary"),
		"GET /gb/volumes/trilogy": volume("The Ember Trilogy"),
		"GET /gb/volumes/missing": volume("The Martian / Nothing Such"),
		"GET /gb/volumes/plain":   volume("Crime & Punishment"),
		"GET /gb/volumes/member":  volume("Dawn: Book One of the Ember Trilogy"),
	})
	for id, want := range map[string][]string{
		"gb:slashes": {"gb:va", "gb:vb", "gb:vc"},
		"gb:trilogy": {"gb:vd", "gb:ve", "gb:vf"},
		"gb:missing": nil,
		"gb:plain":   nil,
		"gb:member":  nil,
	} {
		w, err := s.Get(context.Background(), id)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		var got []string
		for _, ref := range w.Collection {
			got = append(got, ref.ForeignID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: collection = %v, want %v", id, got, want)
		}
	}
}

type memStore struct {
	mu     sync.Mutex
	values map[string][]byte
	ttls   map[string]time.Duration
}

func newMemStore() *memStore {
	return &memStore{values: map[string][]byte{}, ttls: map[string]time.Duration{}}
}

func (m *memStore) Get(_ context.Context, key string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.values[key]
	return v, ok
}

func (m *memStore) Set(_ context.Context, key string, value []byte, ttl time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[key], m.ttls[key] = value, ttl
}

func TestPersistentCache(t *testing.T) {
	var calls atomic.Int32
	var fail atomic.Bool
	routes := map[string]http.HandlerFunc{
		"GET /ol/trending/daily.json": func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			if fail.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			io.WriteString(w, `{"works":[{"key":"/works/OL1W","title":"Hot"}]}`)
		},
	}
	st := newMemStore()
	cfg := Config{EnableOpenLibrary: true}
	start := time.Now()
	clock := start
	first := newTestService(t, cfg, routes)
	// A second service on the same endpoints stands for a restarted process.
	restarted := func() *Service {
		s := New(cfg, first.hc, first.logger)
		s.olBase, s.now = first.olBase, func() time.Time { return clock }
		s.SetStore(st)
		return s
	}
	trending := func(s *Service, wantCalls int32) {
		t.Helper()
		works, err := s.Trending(context.Background(), nil, 1, 10)
		if err != nil || len(works) != 1 {
			t.Fatalf("trending = %v, %v", works, err)
		}
		if got := calls.Load(); got != wantCalls {
			t.Fatalf("calls = %d, want %d", got, wantCalls)
		}
	}

	fail.Store(true)
	if _, err := restarted().Trending(context.Background(), nil, 1, 10); err == nil || len(st.values) != 0 {
		t.Fatalf("error cached: %v, %d entries", err, len(st.values))
	}
	fail.Store(false)
	trending(restarted(), 2)
	for key, ttl := range st.ttls {
		if !strings.HasPrefix(key, "v1:trending:") || ttl != time.Hour {
			t.Errorf("entry %q ttl %v", key, ttl)
		}
	}

	clock = start.Add(59 * time.Minute)
	s := restarted()
	trending(s, 2) // from the store
	clock = start.Add(61 * time.Minute)
	trending(s, 3) // promotion to memory must not extend the lifetime

	cfg.GoogleBooksAPIKey = "changed"
	s.SetConfig(cfg)
	trending(s, 4)
}
