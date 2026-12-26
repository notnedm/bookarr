package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestFileDownloadPermission(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := store.New(conn)
	logger := slog.New(slog.DiscardHandler)
	h := New(Deps{Store: st, Logger: logger, Library: library.New(st, nil, logger)}).Handler()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	path := filepath.Join(dir, "book.epub")
	must(os.WriteFile(path, []byte("content"), 0o644))
	book := store.Book{ForeignID: "ol:1", Title: "Book"}
	must(st.UpsertBook(ctx, &book))
	media := store.BookMedia{BookID: book.ID, MediaType: model.MediaEbook, Status: store.MediaAvailable}
	must(st.CreateMedia(ctx, &media))
	file := store.MediaFile{MediaID: media.ID, Path: path, Size: 7, Format: "epub"}
	must(st.UpsertFile(ctx, &file))

	session := func(plexID int64, perms model.Permission) string {
		u := store.User{PlexID: plexID, Permissions: perms}
		must(st.CreateUser(ctx, &u))
		token, _, err := auth.NewSession(ctx, st, u.ID)
		must(err)
		return token
	}
	url := "/api/v1/files/" + strconv.FormatInt(file.ID, 10) + "/download"
	for name, tc := range map[string]struct {
		token string
		want  int
	}{
		"anonymous":        {"", http.StatusUnauthorized},
		"without download": {session(1, model.PermRequest), http.StatusForbidden},
		"with download":    {session(2, model.PermDownload), http.StatusOK},
	} {
		r := httptest.NewRequest(http.MethodGet, url, nil)
		if tc.token != "" {
			r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: tc.token})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		body, _ := io.ReadAll(w.Body)
		if w.Code != tc.want || (tc.want == http.StatusOK) != (string(body) == "content") {
			t.Errorf("%s: %d %q", name, w.Code, body)
		}
	}
}
