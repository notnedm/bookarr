package api

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestUploadFieldLimits(t *testing.T) {
	f := newCoreFixture(t)
	f.srv.Config.Upload.MaxSizeMB, f.srv.Config.Upload.TempDir = 1, t.TempDir()
	_, admin := f.user(1, model.PermAdmin)
	for name, tc := range map[string]struct {
		fields, size int
		want         string
	}{
		"count": {maxUploadFields + 1, 1, "too many form fields"},
		"bytes": {2, maxUploadFieldBytes/2 + 1, "form fields are too long"},
	} {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		for i := range tc.fields {
			mw.WriteField("f"+strconv.Itoa(i), strings.Repeat("x", tc.size))
		}
		mw.Close()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/library/upload", &body)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		r.AddCookie(admin)
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestUpload(t *testing.T) {
	ctx := context.Background()
	f := newCoreFixture(t)
	root, staging := t.TempDir(), filepath.Join(t.TempDir(), "uploads")
	f.srv.Config.Upload.MaxSizeMB, f.srv.Config.Upload.TempDir = 1, staging
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.st.CreateRootFolder(ctx, &store.RootFolder{Path: root, MediaType: model.MediaEbook, IsDefault: true}))
	book := store.Book{ForeignID: "ol:1", Title: "Book", Authors: []model.AuthorRef{{Name: "Writer"}}}
	must(f.st.UpsertBook(ctx, &book))
	_, admin := f.user(1, model.PermAdmin)
	_, reader := f.user(2, model.PermRequest)

	upload := func(cookie *http.Cookie, want int, name, content string) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		must(mw.WriteField("mediaType", "ebook"))
		must(mw.WriteField("bookId", strconv.FormatInt(book.ID, 10)))
		part, err := mw.CreateFormFile("files", name)
		must(err)
		part.Write([]byte(content))
		must(mw.Close())
		r := httptest.NewRequest(http.MethodPost, "/api/v1/library/upload", &body)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("upload %s = %d %s, want %d", name, w.Code, w.Body, want)
		}
		if left, _ := os.ReadDir(staging); len(left) != 0 {
			t.Fatalf("upload %s left %d staging folders", name, len(left))
		}
		return w
	}

	upload(reader, http.StatusForbidden, "a.epub", "x")
	upload(admin, http.StatusBadRequest, "a.exe", "x")
	upload(admin, http.StatusBadRequest, ".hidden", "x")
	upload(admin, http.StatusRequestEntityTooLarge, "a.epub", strings.Repeat("x", 1<<20+1))

	w := upload(admin, http.StatusOK, "../x.epub", "epub")
	dto := decodeBody[model.BookDTO](t, w)
	files := dto.Media[model.MediaEbook].Files
	if len(files) != 1 {
		t.Fatalf("files = %+v", files)
	}
	m, err := f.st.GetBookMedia(ctx, book.ID, model.MediaEbook)
	must(err)
	if rel, err := filepath.Rel(root, m.Path); err != nil || strings.HasPrefix(rel, "..") {
		t.Errorf("imported to %q, outside %q", m.Path, root)
	}
}
