package api

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestBookDTOStatusMapping(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := store.New(conn)
	s := New(Deps{Store: st, Library: library.New(st, nil, nil)})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	user := store.User{PlexID: 1, Permissions: model.DefaultUserPermissions}
	admin := store.User{PlexID: 2, Permissions: model.PermAdmin}
	must(st.CreateUser(ctx, &user))
	book := func(foreignID string) int64 {
		b := store.Book{ForeignID: foreignID, Title: foreignID}
		must(st.UpsertBook(ctx, &b))
		return b.ID
	}
	request := func(bookID int64, mt model.MediaType, status model.RequestStatus) {
		must(st.CreateRequest(ctx, &store.Request{BookID: bookID, MediaType: mt, Status: status, RequestedBy: user.ID}))
	}

	requested := book("requested")
	request(requested, model.MediaEbook, model.RequestDeclined)
	request(requested, model.MediaEbook, model.RequestPending)
	request(requested, model.MediaAudiobook, model.RequestDeclined)

	owned := book("owned")
	request(owned, model.MediaEbook, model.RequestPending) // the media row wins
	ebook := store.BookMedia{BookID: owned, MediaType: model.MediaEbook, Status: store.MediaAvailable, Path: "/lib/a"}
	audio := store.BookMedia{BookID: owned, MediaType: model.MediaAudiobook, Status: store.MediaDownloading, Monitored: true}
	must(st.CreateMedia(ctx, &ebook))
	must(st.CreateMedia(ctx, &audio))
	must(st.UpsertFile(ctx, &store.MediaFile{MediaID: ebook.ID, Path: "/lib/a/sub/x.epub", Size: 7, Format: "epub"}))
	must(st.CreateDownload(ctx, &store.Download{MediaID: audio.ID, Status: model.DownloadFailed, Progress: 0.9}))
	must(st.CreateDownload(ctx, &store.Download{MediaID: audio.ID, Status: model.DownloadDownloading, Progress: 0.25}))

	// Missing media that nobody monitors falls back to the request history.
	dropped := book("dropped")
	request(dropped, model.MediaEbook, model.RequestDeclined)
	request(dropped, model.MediaAudiobook, model.RequestApproved)
	must(st.CreateMedia(ctx, &store.BookMedia{BookID: dropped, MediaType: model.MediaEbook}))
	must(st.CreateMedia(ctx, &store.BookMedia{BookID: dropped, MediaType: model.MediaAudiobook}))
	wanted := book("wanted")
	must(st.CreateMedia(ctx, &store.BookMedia{BookID: wanted, MediaType: model.MediaEbook, Monitored: true}))
	must(st.CreateMedia(ctx, &store.BookMedia{BookID: wanted, MediaType: model.MediaAudiobook, Status: store.MediaDownloading}))

	works := []model.Work{{ForeignID: "owned"}, {ForeignID: "unknown"}, {ForeignID: "requested"}, {ForeignID: "dropped"}, {ForeignID: "wanted"}}
	got, err := s.bookDTOs(ctx, works, &user)
	must(err)

	for i, want := range [][2]model.MediaStatus{
		{model.StatusAvailable, model.StatusProcessing},
		{model.StatusUnknown, model.StatusUnknown},
		{model.StatusPending, model.StatusDeclined},
		{model.StatusDeclined, model.StatusUnknown},
		{model.StatusProcessing, model.StatusProcessing},
	} {
		e, a := got[i].Media[model.MediaEbook], got[i].Media[model.MediaAudiobook]
		if e == nil || a == nil || e.Status != want[0] || a.Status != want[1] || got[i].ForeignID != works[i].ForeignID {
			t.Fatalf("book %d: ebook %+v audiobook %+v, want %v", i, e, a, want)
		}
	}
	e, a := got[0].Media[model.MediaEbook], got[0].Media[model.MediaAudiobook]
	if e.Path != "" || e.SizeOnDisk != 7 || len(e.Files) != 1 || e.Files[0].RelPath != "sub/x.epub" || e.Files[0].Name != "x.epub" {
		t.Errorf("ebook = %+v", e)
	}
	if a.DownloadProgress == nil || *a.DownloadProgress != 0.25 || !a.Monitored {
		t.Errorf("audiobook = %+v", a)
	}

	byID, err := s.bookDTOByID(ctx, owned, &admin)
	must(err)
	if byID.ID != owned || byID.AddedAt == nil || byID.Media[model.MediaEbook].Path != "/lib/a" {
		t.Errorf("admin view = %+v", byID)
	}
}
