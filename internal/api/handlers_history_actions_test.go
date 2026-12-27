package api

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestBlocklistFromHistory(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, admin := f.user(1, model.PermManageLibrary)
	_, reader := f.user(2, model.PermRequest)

	root := store.RootFolder{Path: t.TempDir(), MediaType: model.MediaEbook}
	must(f.st.CreateRootFolder(ctx, &root))
	book := store.Book{ForeignID: "ol:OL1W", Title: "Dune"}
	must(f.st.UpsertBook(ctx, &book))
	media := store.BookMedia{BookID: book.ID, MediaType: model.MediaEbook, RootFolderID: root.ID}
	must(f.st.CreateMedia(ctx, &media))
	file := func(name string) store.MediaFile {
		row := store.MediaFile{MediaID: media.ID, Path: filepath.Join(root.Path, name), Format: "epub"}
		must(os.WriteFile(row.Path, []byte("x"), 0o600))
		must(f.st.UpsertFile(ctx, &row))
		return row
	}
	imported, other := file("imported.epub"), file("other.epub")
	download := store.Download{MediaID: media.ID, GUID: "secret-guid", ReleaseTitle: "Dune EPUB"}
	must(f.st.CreateDownload(ctx, &download))

	event := func(name string, data map[string]any) string {
		h := store.HistoryEvent{BookID: book.ID, MediaID: media.ID, MediaType: media.MediaType, Event: name, SourceTitle: "Dune EPUB", Data: data}
		must(f.st.AddHistory(ctx, &h))
		return "history/" + strconv.FormatInt(h.ID, 10) + "/blocklist"
	}
	grabbed := event("grabbed", map[string]any{"downloadId": download.ID, "indexer": "idx", "infoUrl": "https://idx.example/details/9"})
	other2 := event("imported", map[string]any{"downloadId": download.ID, "fileIds": []int64{imported.ID}})

	// A removal that fails leaves the entry behind; the retry must finish it.
	must(os.Remove(imported.Path))
	must(os.MkdirAll(filepath.Join(imported.Path, "busy"), 0o700))

	f.call(reader, "POST", grabbed, `{}`, http.StatusForbidden)
	f.call(admin, "POST", other2, `{}`, http.StatusBadRequest)
	marked := func() bool {
		t.Helper()
		page := decodeBody[model.Page[model.HistoryDTO]](t, f.call(admin, "GET", "history?event=grabbed", "", http.StatusOK))
		return page.Results[0].Data["blocklisted"] == true
	}
	if marked() {
		t.Error("marked blocklisted before blocklisting")
	}
	f.call(admin, "POST", grabbed, `{"removeFiles":true}`, http.StatusInternalServerError)
	if !marked() {
		t.Error("grabbed event not marked blocklisted")
	}
	f.call(admin, "POST", grabbed, `{}`, http.StatusConflict)
	must(os.RemoveAll(imported.Path))
	must(os.WriteFile(imported.Path, []byte("x"), 0o600))
	got := decodeBody[blocklistDTO](t, f.call(admin, "POST", grabbed, `{"removeFiles":true}`, http.StatusOK))
	if got.BookTitle != "Dune" || got.Indexer != "idx" || got.InfoURL != "https://idx.example/details/9" {
		t.Errorf("entry = %+v", got)
	}
	f.call(admin, "POST", grabbed, `{"removeFiles":true}`, http.StatusConflict)

	blocked, err := f.st.MediaBlocklist(ctx, media.ID)
	must(err)
	if len(blocked) != 1 || blocked[0].GUID != "secret-guid" {
		t.Errorf("blocklist = %+v", blocked)
	}
	events, _, err := f.st.ListHistory(ctx, store.HistoryFilter{Event: "blocklisted"})
	must(err)
	if len(events) != 1 || events[0].MediaID != media.ID {
		t.Errorf("history = %+v", events)
	}
	if _, err := os.Stat(imported.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("imported file kept: %v", err)
	}
	if _, err := os.Stat(other.Path); err != nil {
		t.Errorf("unrelated file: %v", err)
	}
}
