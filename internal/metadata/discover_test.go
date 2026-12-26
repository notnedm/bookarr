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

func TestDiscoverComics(t *testing.T) {
	s := newTestService(t, Config{EnableOpenLibrary: true}, map[string]http.HandlerFunc{
		"GET /ol/search.json": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if !strings.Contains(q.Get("q"), "subject:manga") || q.Get("language") != "eng" || q.Get("offset") != "10" {
				t.Errorf("query = %v", q)
			}
			io.WriteString(w, `{"docs":[
				{"key":"/works/OL1W","title":"鬼滅の刃 1","cover_i":1,"language":["jpn","eng"],
					"editions":{"docs":[{"title":"Demon Slayer 1","cover_i":2,"language":["eng"]}]}},
				{"key":"/works/OL2W","title":"Uzumaki","cover_i":3,"language":["eng"],
					"editions":{"docs":[{"title":"Uzumaki (Deluxe)","cover_i":4,"language":["eng"]}]}},
				{"key":"/works/OL3W","title":"Nur Deutsch","language":["ger"]}]}`)
		},
	})
	works, err := s.Comics(context.Background(), "manga", []string{"en"}, 2, 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range works {
		got = append(got, w.ForeignID+" "+w.Title+" "+w.CoverURL[strings.LastIndex(w.CoverURL, "/")+1:])
	}
	want := []string{"ol:OL1W Demon Slayer 1 2-L.jpg", "ol:OL2W Uzumaki 4-L.jpg"}
	if !slices.Equal(got, want) {
		t.Fatalf("works = %q, want %q", got, want)
	}
	if _, err := s.Comics(context.Background(), "westerns", nil, 1, 10); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown tab: err = %v", err)
	}
}

func TestDiscoverCuratedSeries(t *testing.T) {
	defer func(list []curatedEntry) { curatedList = list }(curatedList)
	curatedList = []curatedEntry{
		curatedSeries("Saga", "saga", "Ann Writer", ""),
		curatedSeries("Missing", "missing", "Ann Writer", ""),
		{kind: kindAuthor, id: "ol:OL1A", name: "Ann Writer", author: "Ann Writer"},
		{kind: kindAuthor, id: "ol:OL404A", name: "Nobody", author: "Nobody"},
	}
	var calls atomic.Int32
	s := newTestService(t, Config{EnableOpenLibrary: true, EnableAudible: true}, map[string]http.HandlerFunc{
		// Audible names the series of a book; the author page comes from Open Library.
		"GET /au/1.0/catalog/products": func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			product := func(asin, title, position string) string {
				return `{"asin":"` + asin + `","title":"` + title + `","authors":[{"name":"Ann Writer"}],"language":"english",
					"product_images":{"500":"https://img/` + asin + `.jpg"},"series":[{"title":"Saga","sequence":"` + position + `"}]}`
			}
			io.WriteString(w, `{"products":[`+product("B000000002", "Two", "2")+`,`+product("B000000001", "One", "1")+`]}`)
		},
		"GET /ol/search.json": serveJSON(`{"docs":[
			{"key":"/works/OL8W","title":"Eight","author_name":["Ann Writer"],"author_key":["OL1A"],"language":["eng"]},
			{"key":"/works/OL9W","title":"Nine","author_name":["Ann Writer"],"author_key":["OL1A"],"language":["eng"],"cover_i":9}]}`),
		"GET /ol/authors/OL1A.json": serveJSON(`{"name":"Ann Writer"}`),
	})
	now := time.Now()
	s.now = func() time.Time { return now }

	var wg sync.WaitGroup
	results := make([][]Curated, 4)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			if results[i], err = s.CuratedSeries(context.Background(), []string{"en"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	list := results[0]
	if len(list) != 2 || list[0].ForeignID != "name:saga|writer" || list[0].Kind != "series" || list[0].BookCount != 2 ||
		!strings.HasSuffix(list[0].CoverURL, "/B000000001.jpg") || list[1].ForeignID != "ol:OL1A" || list[1].Kind != "author" {
		t.Fatalf("list = %+v", list)
	}
	if list[0].Authors[0] != (model.AuthorRef{Name: "Ann Writer"}) {
		t.Errorf("authors = %+v", list[0].Authors)
	}

	// Cached for a day: no provider traffic, even once the response cache is gone.
	before := calls.Load()
	s.cache.clear()
	now = now.Add(23 * time.Hour)
	if _, err := s.CuratedSeries(context.Background(), []string{"en"}); err != nil || calls.Load() != before {
		t.Fatalf("err = %v, calls = %d, want %d", err, calls.Load(), before)
	}
	now = now.Add(2 * time.Hour)
	s.cache.clear()
	if _, err := s.CuratedSeries(context.Background(), []string{"en"}); err != nil || calls.Load() == before {
		t.Fatalf("expired list not resolved again: err = %v", err)
	}
}
