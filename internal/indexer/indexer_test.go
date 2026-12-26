package indexer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func server(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func TestProwlarrSearch(t *testing.T) {
	body := fixture(t, "prowlarr_search.json")
	var got *http.Request
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.Write(body)
	})

	rel, err := Search(context.Background(), s.Client(),
		Config{ID: 3, Name: "Prowlarr", Kind: "prowlarr", BaseURL: s.URL + "/", APIKey: "secret"},
		SearchQuery{Title: "Project Hail Mary", Author: "Andy Weir", MediaType: model.MediaEbook})
	if err != nil {
		t.Fatal(err)
	}
	q := got.URL.Query()
	if got.URL.Path != "/api/v1/search" || got.Header.Get("X-Api-Key") != "secret" ||
		q.Get("query") != "Project Hail Mary Andy Weir" || q.Get("type") != "search" ||
		!slices.Equal(q["categories"], []string{"7000", "7020"}) || q.Get("limit") != "100" {
		t.Errorf("request = %s (key %q)", got.URL, got.Header.Get("X-Api-Key"))
	}
	if len(rel) != 2 {
		t.Fatalf("got %d releases, want 2", len(rel))
	}
	first := rel[0]
	if first.IndexerID != 3 || first.Indexer != "ExampleTracker" || first.Seeders != 42 || first.Size != 2097152 ||
		!slices.Equal(first.Categories, []int{7000, 7020}) || first.PublishDate.Year() != 2021 {
		t.Errorf("release = %+v", first)
	}
	if rel[1].DownloadURL != "" || !strings.HasPrefix(rel[1].MagnetURL, "magnet:") {
		t.Errorf("magnet downloadUrl not moved: %+v", rel[1])
	}
}

func TestProwlarrTest(t *testing.T) {
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("X-Api-Key") != "good":
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/api/v1/system/status":
			w.Write([]byte(`{"version":"1.0"}`))
		default:
			w.Write([]byte("<html></html>"))
		}
	})
	cfg := Config{Kind: "prowlarr", BaseURL: s.URL, APIKey: "good"}
	if err := Test(context.Background(), s.Client(), cfg); err != nil {
		t.Errorf("good key: %v", err)
	}
	cfg.APIKey = "bad"
	if err := Test(context.Background(), s.Client(), cfg); err == nil || !strings.Contains(err.Error(), "invalid API key") {
		t.Errorf("bad key: %v", err)
	}
	cfg.APIKey, cfg.BaseURL = "good", s.URL+"/wrong"
	if err := Test(context.Background(), s.Client(), cfg); err == nil {
		t.Error("HTML response accepted")
	}
}

func TestTorznabSearch(t *testing.T) {
	for _, tc := range []struct {
		caps string
		want url.Values
	}{
		{"caps_book.xml", url.Values{"t": {"book"}, "title": {"Dune"}, "author": {"Frank Herbert"}}},
		{"caps_nobook.xml", url.Values{"t": {"search"}, "q": {"Dune Frank Herbert"}}},
	} {
		t.Run(tc.caps, func(t *testing.T) {
			capsBody, feed := fixture(t, tc.caps), fixture(t, "torznab_search.xml")
			var got url.Values
			s := server(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/1/api" {
					http.NotFound(w, r)
					return
				}
				if r.URL.Query().Get("t") == "caps" {
					w.Write(capsBody)
					return
				}
				got = r.URL.Query()
				w.Write(feed)
			})
			rel, err := Search(context.Background(), s.Client(),
				Config{ID: 5, Name: "Idx", Kind: "torznab", BaseURL: s.URL + "/1/api/", APIKey: "k", Categories: []int{7020, 3030}},
				SearchQuery{Title: "Dune", Author: "Frank Herbert", MediaType: model.MediaAudiobook, Limit: 25})
			if err != nil {
				t.Fatal(err)
			}
			tc.want.Set("cat", "3030")
			tc.want.Set("limit", "25")
			tc.want.Set("apikey", "k")
			if got.Encode() != tc.want.Encode() {
				t.Errorf("params = %s, want %s", got.Encode(), tc.want.Encode())
			}
			if len(rel) != 2 {
				t.Fatalf("got %d releases, want 2", len(rel))
			}
			r := rel[0]
			want := time.Date(2021, 5, 4, 12, 0, 0, 0, time.UTC)
			if r.Size != 734003200 || r.Seeders != 12 || r.Leechers != 3 || r.Protocol != "torrent" ||
				r.DownloadURL != "https://idx.example/dl/9.torrent" || r.MagnetURL != "magnet:?xt=urn:btih:abc" ||
				r.InfoURL != "https://idx.example/details/9" || !r.PublishDate.Equal(want) ||
				!slices.Equal(r.Categories, []int{3030, 100045}) || r.Indexer != "Idx" || r.IndexerID != 5 {
				t.Errorf("release = %+v", r)
			}
			if !strings.HasPrefix(rel[1].MagnetURL, "magnet:?xt=urn:btih:0123456789") || rel[1].PublishDate.IsZero() {
				t.Errorf("infohash release = %+v", rel[1])
			}
		})
	}
}

func TestTorznabErrors(t *testing.T) {
	capsBody := fixture(t, "caps_book.xml")
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "caps" {
			w.Write(capsBody)
			return
		}
		w.Write([]byte(`<?xml version="1.0"?><error code="100" description="Incorrect user credentials"/>`))
	})
	cfg := Config{Name: "N", Kind: "newznab", BaseURL: s.URL, APIKey: "topsecret"}
	_, err := Search(context.Background(), s.Client(), cfg, SearchQuery{Title: "Dune"})
	if err == nil || !strings.Contains(err.Error(), "Incorrect user credentials") {
		t.Errorf("search error = %v", err)
	}
	if err := Test(context.Background(), s.Client(), cfg); err == nil {
		t.Error("Test accepted bad credentials served behind anonymous caps")
	}

	s.Close()
	_, err = Search(context.Background(), s.Client(), cfg, SearchQuery{Title: "Dune"})
	if err == nil || strings.Contains(err.Error(), "topsecret") {
		t.Errorf("transport error leaks the key or is nil: %v", err)
	}
}

func TestResponseCap(t *testing.T) {
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"title":"` + strings.Repeat("a", maxResponseSize) + `"}]`))
	})
	_, err := Search(context.Background(), s.Client(), Config{Kind: "prowlarr", BaseURL: s.URL}, SearchQuery{Title: "x"})
	if err == nil || !strings.Contains(err.Error(), errTooLarge.Error()) {
		t.Errorf("err = %v", err)
	}
}
