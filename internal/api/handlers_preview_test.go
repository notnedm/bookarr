package api

import (
	"archive/zip"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestPreview(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	user, reader := f.user(1, model.PermDownload)
	_, noDownload := f.user(2, model.PermRequest)

	dir := t.TempDir()
	epub := filepath.Join(dir, "Dune.epub")
	out, err := os.Create(epub)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(out)
	for name, body := range map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="content.opf"/></rootfiles></container>`,
		"content.opf":            `<package><manifest><item id="c" href="c.xhtml"/></manifest><spine><itemref idref="c"/></spine></package>`,
		"c.xhtml":                `<html><head></head></html>`,
		"s.css":                  `p{}`,
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	out.Close()

	w := seriesWork("ol:OL1W", "Dune", "1")
	bookID, err := f.srv.Library.AddBook(ctx, &w, []model.MediaType{model.MediaEbook}, true)
	if err != nil {
		t.Fatal(err)
	}
	media, err := f.st.GetBookMedia(ctx, bookID, model.MediaEbook)
	if err != nil {
		t.Fatal(err)
	}
	file := store.MediaFile{MediaID: media.ID, Path: epub, Format: "epub"}
	if err := f.st.UpsertFile(ctx, &file); err != nil {
		t.Fatal(err)
	}
	path := "files/" + strconv.FormatInt(file.ID, 10) + "/preview"

	f.call(noDownload, "POST", path, "", http.StatusForbidden)
	got := decodeBody[model.PreviewDTO](t, f.call(reader, "POST", path, "", http.StatusOK))
	if got.Kind != "epub" || got.Title != "Dune" || len(got.Spine) != 1 {
		t.Fatalf("preview = %+v", got)
	}
	// The token alone grants the resources.
	res := f.call(nil, "GET", "preview/"+got.Token+"/res/"+got.Spine[0].Href, "", http.StatusOK)
	if !strings.Contains(res.Body.String(), `<head><style id="bookarr-reader">`) || !strings.HasSuffix(res.Header().Get("Content-Security-Policy"), "; sandbox") ||
		res.Header().Get("Content-Length") != strconv.Itoa(res.Body.Len()) {
		t.Errorf("resource = %q %v", res.Body, res.Header())
	}
	if body := f.call(nil, "GET", "preview/"+got.Token+"/res/c.xhtml?rs=s120", "", http.StatusOK).Body.String(); !strings.Contains(body, "font-size:120%") {
		t.Errorf("settings not applied: %q", body)
	}
	if body := f.call(nil, "GET", "preview/"+got.Token+"/res/s.css?rs=s120", "", http.StatusOK).Body.String(); body != `p{}` {
		t.Errorf("stylesheet changed: %q", body)
	}
	f.call(nil, "GET", "preview/"+got.Token+"/res/..%2Fsecret", "", http.StatusNotFound)
	f.call(nil, "GET", "preview/"+got.Token+"/pdf", "", http.StatusNotFound)
	f.call(nil, "GET", "preview/x"+got.Token+"/res/c.xhtml", "", http.StatusForbidden)

	if p := redactPreviewToken("/base/api/v1/preview/" + got.Token + "/res/c.xhtml"); strings.Contains(p, got.Token) {
		t.Errorf("token in log path %q", p)
	}

	// A token is no good once its user loses the permission or the account.
	resource := "preview/" + got.Token + "/res/c.xhtml"
	for _, query := range []string{`UPDATE users SET permissions = 0 WHERE id = ?`, `DELETE FROM users WHERE id = ?`} {
		if _, err := f.st.DB.ExecContext(ctx, query, user.ID); err != nil {
			t.Fatal(err)
		}
		f.call(nil, "GET", resource, "", http.StatusForbidden)
	}
}
