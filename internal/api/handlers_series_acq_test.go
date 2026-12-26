package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/acquisition"
	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestManualImportEndpoints(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := db.Open(filepath.Join(dir, "test.db"))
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

	content := filepath.Join(dir, "downloads", "Release")
	books := filepath.Join(dir, "books")
	must(os.MkdirAll(content, 0o755))
	must(os.MkdirAll(books, 0o755))
	must(os.WriteFile(filepath.Join(content, "odd name.epub"), []byte("x"), 0o644))
	must(st.CreateRootFolder(ctx, &store.RootFolder{Path: books, MediaType: model.MediaEbook, IsDefault: true}))

	// disconnect cancels the request in flight when the client is next asked.
	disconnect := func() {}
	transmission := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		disconnect()
		_ = json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": map[string]any{"torrents": []any{map[string]any{
			"hashString": "abc", "name": "Release", "status": 6, "percentDone": 1, "downloadDir": filepath.Dir(content),
		}}}})
	}))
	defer transmission.Close()
	u, err := url.Parse(transmission.URL)
	must(err)
	client := store.DownloadClient{Name: "tr", Kind: "transmission", Host: u.Hostname(), Enabled: true}
	client.Port, err = strconv.Atoi(u.Port())
	must(err)
	must(st.CreateDownloadClient(ctx, &client))

	book := store.Book{ForeignID: "ol:1", Title: "Book"}
	must(st.UpsertBook(ctx, &book))
	media := store.BookMedia{BookID: book.ID, MediaType: model.MediaEbook, Status: store.MediaDownloading}
	must(st.CreateMedia(ctx, &media))
	download := store.Download{
		MediaID: media.ID, DownloadClientID: client.ID, ClientItemID: "abc", ReleaseTitle: "Release",
		Status: model.DownloadImportBlocked,
	}
	must(st.CreateDownload(ctx, &download))

	user := store.User{PlexID: 1, Permissions: model.PermManageLibrary}
	must(st.CreateUser(ctx, &user))
	token, _, err := auth.NewSession(ctx, st, user.ID)
	must(err)
	call := func(method, path, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/queue/"+strconv.FormatInt(download.ID, 10)+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
		if method == "POST" && path == "/import" && want == http.StatusNoContent {
			rctx, cancel := context.WithCancel(r.Context())
			r, disconnect = r.WithContext(rctx), cancel
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}

	var review library.ImportReview
	must(json.Unmarshal(call("GET", "/files", "", http.StatusOK), &review))
	if review.DownloadID != download.ID || len(review.Files) != 1 || review.Files[0].Path != "odd name.epub" ||
		review.Files[0].Suggestion == nil || review.Files[0].Suggestion.Key != "media:"+strconv.FormatInt(media.ID, 10) {
		t.Fatalf("review = %+v", review)
	}
	call("POST", "/import", `{"assignments":[{"path":"../x.epub","mediaType":"ebook","mediaId":1}]}`, http.StatusBadRequest)
	body := `{"assignments":[{"path":"odd name.epub","mediaType":"ebook","mediaId":` + strconv.FormatInt(media.ID, 10) + `}]}`
	call("POST", "/import/preview", body, http.StatusOK)
	call("POST", "/import", body, http.StatusNoContent)

	d, err := st.GetDownload(ctx, download.ID)
	must(err)
	files, err := st.ListFiles(ctx, media.ID)
	must(err)
	if d.Status != model.DownloadImported || len(files) != 1 {
		t.Errorf("download %s, files %v", d.Status, files)
	}
	call("GET", "/files", "", http.StatusConflict)
}
