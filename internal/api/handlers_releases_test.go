package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/acquisition"
	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestStreamedReleaseSearch(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	st := store.New(conn)
	logger := slog.New(slog.DiscardHandler)
	lib := library.New(st, nil, logger)
	h := New(Deps{Store: st, Logger: logger, Library: lib, Acquisition: acquisition.New(st, lib, http.DefaultClient, logger)}).Handler()

	release := make(chan struct{})
	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("indexerIds") == "2" {
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		_, _ = w.Write([]byte("[]"))
	}))
	defer prowlarr.Close()
	book := store.Book{ForeignID: "ol:1", Title: "Book"}
	must(st.UpsertBook(ctx, &book))
	must(st.CreateMedia(ctx, &store.BookMedia{BookID: book.ID, MediaType: model.MediaEbook}))
	fast := store.Indexer{Name: "fast", Kind: "prowlarr", BaseURL: prowlarr.URL, Enabled: true}
	slow := store.Indexer{Name: "slow", Kind: "prowlarr", BaseURL: prowlarr.URL + "?indexerIds=2", Enabled: true}
	must(st.CreateIndexer(ctx, &fast))
	must(st.CreateIndexer(ctx, &slow))
	user := store.User{PlexID: 1, Permissions: model.PermManageLibrary}
	must(st.CreateUser(ctx, &user))
	token, _, err := auth.NewSession(ctx, st, user.ID)
	must(err)

	srv := httptest.NewServer(h)
	defer srv.Close()
	path := srv.URL + "/api/v1/library/" + strconv.FormatInt(book.ID, 10) + "/media/ebook/releases"
	get := func(url string) *http.Response {
		t.Helper()
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		t.Cleanup(cancel)
		r, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		must(err)
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
		res, err := http.DefaultClient.Do(r)
		must(err)
		t.Cleanup(func() { res.Body.Close() })
		return res
	}

	res := get(path + "?stream=1")
	lines := json.NewDecoder(res.Body)
	var line model.ReleaseProgress
	// Arrives while the slow indexer is still searching.
	must(lines.Decode(&line))
	if res.Header.Get("Content-Type") != "application/x-ndjson" || line.Done || line.Releases == nil {
		t.Fatalf("first line = %+v, %s", line, res.Header.Get("Content-Type"))
	}
	close(release)
	line = model.ReleaseProgress{}
	must(lines.Decode(&line))
	if !line.Done || line.Error != "" {
		t.Fatalf("last line = %+v", line)
	}

	// Without stream the answer is still one array.
	var all []model.ReleaseDTO
	must(json.NewDecoder(get(path).Body).Decode(&all))
	if all == nil {
		t.Error("not an array")
	}

	// Nothing answered: a plain error, not a stream.
	prowlarr.Close()
	if res := get(path + "?stream=1"); res.StatusCode != http.StatusBadGateway {
		t.Errorf("all failed: %d", res.StatusCode)
	}
}
