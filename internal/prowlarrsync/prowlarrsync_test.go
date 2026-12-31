package prowlarrsync

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/indexer"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const testKey = "prowlarr-test-key"

// fakeProwlarr serves the fixtures and a Torznab API for every indexer.
type fakeProwlarr struct {
	*httptest.Server
	mu       sync.Mutex
	indexers []map[string]any
}

func newFakeProwlarr(t *testing.T) *fakeProwlarr {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	f := &fakeProwlarr{}
	if err := json.Unmarshal(read("indexers.json"), &f.indexers); err != nil {
		t.Fatal(err)
	}
	tags := read("tags.json")
	mux := http.NewServeMux()
	api := func(path string, body func() any) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Api-Key") != testKey {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			json.NewEncoder(w).Encode(body())
		})
	}
	api("/api/v1/system/status", func() any { return map[string]string{"version": "1.2.3"} })
	api("/api/v1/tag", func() any { return json.RawMessage(tags) })
	api("/api/v1/indexer", func() any { return f.indexers })
	mux.HandleFunc("GET /{id}/api", func(w http.ResponseWriter, r *http.Request) {
		switch q := r.URL.Query(); {
		case q.Get("apikey") != testKey:
			w.WriteHeader(http.StatusUnauthorized)
		case q.Get("t") == "caps":
			io.WriteString(w, `<caps><searching><book-search available="yes" supportedParams="q,title,author"/></searching></caps>`)
		default:
			io.WriteString(w, `<rss><channel><item><title>Frank Herbert - Dune EPUB</title><guid>g1</guid>`+
				`<enclosure url="http://tracker.example/1.torrent" length="1000"/></item></channel></rss>`)
		}
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeProwlarr) edit(fn func([]map[string]any) []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.indexers = fn(f.indexers)
}

func newService(t *testing.T, cfg store.Prowlarr) (*Service, *store.Store) {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	if err := st.SetProwlarr(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	return New(st, http.DefaultClient, slog.New(slog.NewTextHandler(io.Discard, nil))), st
}

func config(url string) store.Prowlarr {
	return store.Prowlarr{URL: url + "/", APIKey: testKey, SyncEnabled: true, SyncIntervalMinutes: 60, Tags: []string{}}
}

func TestEligibility(t *testing.T) {
	f := newFakeProwlarr(t)
	for _, tc := range []struct {
		name    string
		usenet  bool
		tags    []string
		reasons []string // by indexer id
	}{
		{"torrent only", false, nil, []string{"", "no book categories", "usenet indexers are not synced", "disabled in Prowlarr"}},
		{"usenet", true, nil, []string{"", "no book categories", "", "disabled in Prowlarr"}},
		{"matching tag", true, []string{"Books"}, []string{"", "no book categories", "missing tag: Books", "disabled in Prowlarr"}},
		{"other tags", false, []string{"a", "b"}, []string{"missing tag: a, b", "no book categories", "usenet indexers are not synced", "disabled in Prowlarr"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config(f.URL)
			cfg.IncludeUsenet, cfg.Tags = tc.usenet, tc.tags
			s, _ := newService(t, cfg)
			got, err := s.Indexers(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.reasons) {
				t.Fatalf("got %d indexers", len(got))
			}
			for i, r := range got {
				if r.Reason != tc.reasons[i] || r.Eligible != (tc.reasons[i] == "") {
					t.Errorf("%s: eligible=%v reason=%q, want %q", r.Name, r.Eligible, r.Reason, tc.reasons[i])
				}
			}
			if want := []int{3030, 7000, 7020}; !slices.Equal(got[0].BookCategories, want) {
				t.Errorf("book categories = %v, want %v", got[0].BookCategories, want)
			}
		})
	}
}

func TestSync(t *testing.T) {
	ctx := context.Background()
	f := newFakeProwlarr(t)
	s, st := newService(t, config(f.URL))
	own := store.Indexer{Name: "Mine", Kind: "torznab", BaseURL: "http://mine.example", Enabled: true}
	if err := st.CreateIndexer(ctx, &own); err != nil {
		t.Fatal(err)
	}

	sync := func(want Result) []store.Indexer {
		t.Helper()
		got, err := s.Sync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("result = %+v, want %+v", got, want)
		}
		rows, err := st.ListIndexers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(rows, func(i store.Indexer) bool { return i.ID == own.ID })
	}

	rows := sync(Result{Added: 1, Skipped: 3})
	row := rows[0]
	if row.Name != "BookTracker (Prowlarr)" || row.Kind != "torznab" || row.BaseURL != f.URL+"/1/" || row.APIKey != testKey ||
		row.ManagedBy != "prowlarr" || row.ProwlarrID != 1 || !row.Enabled || row.Priority != 25 {
		t.Fatalf("row = %+v", row)
	}
	releases, err := indexer.Search(ctx, http.DefaultClient, indexer.Config{
		ID: row.ID, Name: row.Name, Kind: row.Kind, BaseURL: row.BaseURL, APIKey: row.APIKey, Categories: row.Categories,
	}, indexer.SearchQuery{Title: "Dune", Author: "Frank Herbert", MediaType: model.MediaEbook})
	if err != nil || len(releases) != 1 {
		t.Fatalf("search = %v, %v", releases, err)
	}
	remote, err := s.Indexers(ctx)
	if err != nil || remote[0].BookarrIndexerID != row.ID || remote[1].BookarrIndexerID != 0 {
		t.Fatalf("indexers = %+v, %v", remote, err)
	}
	sync(Result{Skipped: 3})

	row.Enabled, row.Priority = false, 3
	if err := st.UpdateIndexer(ctx, &row); err != nil {
		t.Fatal(err)
	}
	f.edit(func(in []map[string]any) []map[string]any { in[0]["name"] = "Renamed"; return in })
	rows = sync(Result{Updated: 1, Skipped: 3})
	if got := rows[0]; got.ID != row.ID || got.Name != "Renamed (Prowlarr)" || got.Enabled || got.Priority != 3 {
		t.Fatalf("after rename: %+v", got)
	}

	f.edit(func(in []map[string]any) []map[string]any { return in[1:] })
	if rows = sync(Result{Removed: 1, Skipped: 3}); len(rows) != 0 {
		t.Fatalf("after removal: %+v", rows)
	}
	if _, err := st.GetIndexer(ctx, own.ID); err != nil {
		t.Fatalf("user indexer: %v", err)
	}
}

func TestSyncKeepsRequiredClient(t *testing.T) {
	prowlarr := newFakeProwlarr(t)
	s, st := newService(t, config(prowlarr.URL))
	ctx := context.Background()
	if _, err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	client := store.DownloadClient{Name: "tr", Kind: "transmission"}
	if err := st.CreateDownloadClient(ctx, &client); err != nil {
		t.Fatal(err)
	}
	rows, err := st.ListIndexers(ctx)
	if err != nil || len(rows) == 0 {
		t.Fatalf("indexers = %v, %v", rows, err)
	}
	row := rows[0]
	row.DownloadClientID = client.ID
	if err := st.UpdateIndexer(ctx, &row); err != nil {
		t.Fatal(err)
	}
	// A new API key makes the sync rewrite every managed row.
	stale := row
	stale.APIKey = "old"
	if err := st.UpdateIndexer(ctx, &stale); err != nil {
		t.Fatal(err)
	}
	if res, err := s.Sync(ctx); err != nil || res.Updated != 1 {
		t.Fatalf("sync = %+v, %v", res, err)
	}
	got, err := st.GetIndexer(ctx, row.ID)
	if err != nil || got.DownloadClientID != client.ID || got.APIKey != testKey {
		t.Fatalf("indexer = %+v, %v", got, err)
	}
}

func TestErrors(t *testing.T) {
	ctx := context.Background()
	f := newFakeProwlarr(t)
	s, _ := newService(t, store.Prowlarr{SyncEnabled: true})

	if v, err := s.Test(ctx, config(f.URL)); err != nil || v != "1.2.3" {
		t.Fatalf("Test = %q, %v", v, err)
	}
	bad := config(f.URL)
	bad.APIKey = "wrong"
	if _, err := s.Test(ctx, bad); !errors.Is(err, ErrUpstream) || err.Error() != "invalid Prowlarr API key" {
		t.Errorf("bad key: %v", err)
	}
	gone := httptest.NewServer(nil)
	gone.Close()
	_, err := s.Test(ctx, config(gone.URL))
	if want := "cannot reach Prowlarr at " + strings.TrimPrefix(gone.URL, "http://"); err == nil || err.Error() != want {
		t.Errorf("unreachable: %v, want %q", err, want)
	}

	// Unconfigured: neither the job nor a sync does anything.
	if res, err := s.Sync(ctx); err != nil || res != (Result{}) {
		t.Errorf("unconfigured Sync = %+v, %v", res, err)
	}
	if err := s.Job(ctx); err != nil {
		t.Errorf("unconfigured Job: %v", err)
	}
	// Disabled sync makes no request, so the unreachable URL goes unnoticed.
	off := config(gone.URL)
	off.SyncEnabled = false
	disabled, _ := newService(t, off)
	if err := disabled.Job(ctx); err != nil {
		t.Errorf("disabled Job: %v", err)
	}
}
