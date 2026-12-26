package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestShelfTransitions(t *testing.T) {
	f := newCoreFixture(t)
	_, user := f.user(1, model.PermRequest)
	put := func(body string, want int) model.ShelfItemDTO {
		t.Helper()
		w := f.call(user, "PUT", "me/shelf/ol:OL1W", body, want)
		if want != http.StatusOK {
			return model.ShelfItemDTO{}
		}
		return decodeBody[model.ShelfItemDTO](t, w)
	}

	// Not in the library: the snapshot comes from the metadata provider.
	got := put(`{"status":"want","rating":4}`, http.StatusOK)
	if got.Book.Title != "Dune" || got.Book.ID != 0 || got.StartedAt != nil || got.FinishedAt != nil || got.Rating != 4 {
		t.Fatalf("want = %+v", got)
	}
	reading := put(`{"status":"reading","mediaType":"ebook"}`, http.StatusOK)
	if reading.StartedAt == nil || reading.FinishedAt != nil || reading.Rating != 4 || !reading.AddedAt.Equal(got.AddedAt) {
		t.Fatalf("reading = %+v", reading)
	}
	finished := put(`{"status":"finished"}`, http.StatusOK)
	if finished.FinishedAt == nil || !finished.StartedAt.Equal(*reading.StartedAt) || finished.MediaType != model.MediaEbook {
		t.Fatalf("finished = %+v", finished)
	}
	dated := put(`{"status":"finished","startedAt":"2020-01-01T00:00:00Z","finishedAt":"2020-02-01T00:00:00Z"}`, http.StatusOK)
	// An unrelated edit keeps the chosen date.
	again := put(`{"status":"finished","rating":0}`, http.StatusOK)
	if again.Rating != 0 || !again.FinishedAt.Equal(*dated.FinishedAt) {
		t.Fatalf("again = %+v", again)
	}
	put(`{"status":"finished","startedAt":"2020-03-01T00:00:00Z","finishedAt":"2020-02-01T00:00:00Z"}`, http.StatusBadRequest)
	// Only the finish was chosen: the stored start gives way.
	early := put(`{"status":"finished","finishedAt":"2019-01-01T00:00:00Z"}`, http.StatusOK)
	if !early.StartedAt.Equal(*early.FinishedAt) {
		t.Fatalf("early = %+v", early)
	}
	future := time.Now().AddDate(0, 0, 2).UTC().Format(time.RFC3339)
	put(`{"status":"reading","startedAt":"`+future+`"}`, http.StatusBadRequest)
	put(`{"status":"abandoned"}`, http.StatusBadRequest)
	put(`{"status":"want","rating":6}`, http.StatusBadRequest)
	if back := put(`{"status":"want"}`, http.StatusOK); back.StartedAt != nil || back.FinishedAt != nil {
		t.Fatalf("back = %+v", back)
	}
	f.call(user, "PUT", "me/shelf/ol:OL404W", `{"status":"want"}`, http.StatusNotFound)

	f.call(user, "DELETE", "me/shelf/ol:OL1W", "", http.StatusNoContent)
	if c := decodeBody[store.ShelfCounts](t, f.call(user, "GET", "me/shelf/counts", "", http.StatusOK)); c != (store.ShelfCounts{}) {
		t.Errorf("counts = %+v", c)
	}
}

// Finishing a book that was never started, with a past date, records no start.
func TestShelfBackdatedFinishHasNoStart(t *testing.T) {
	f := newCoreFixture(t)
	_, user := f.user(1, model.PermRequest)
	body := `{"status":"finished","finishedAt":"2020-07-02T00:00:00Z"}`
	for _, before := range []string{"", `{"status":"want"}`} {
		if before != "" {
			f.call(user, "PUT", "me/shelf/ol:OL1W", before, http.StatusOK)
		}
		got := decodeBody[model.ShelfItemDTO](t, f.call(user, "PUT", "me/shelf/ol:OL1W", body, http.StatusOK))
		if got.StartedAt != nil || got.FinishedAt == nil || got.FinishedAt.Year() != 2020 {
			t.Fatalf("after %q: %+v", before, got.ShelfEntry)
		}
	}
	// Reading stamps a start of now, which a backdated finish pulls back.
	f.call(user, "PUT", "me/shelf/ol:OL1W", `{"status":"reading"}`, http.StatusOK)
	got := decodeBody[model.ShelfItemDTO](t, f.call(user, "PUT", "me/shelf/ol:OL1W", body, http.StatusOK))
	if got.StartedAt == nil || !got.StartedAt.Equal(*got.FinishedAt) {
		t.Fatalf("after reading: %+v", got.ShelfEntry)
	}
}

func TestShelfSnapshotFromLibraryAndBookDTO(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	_, user := f.user(1, model.PermRequest)
	_, other := f.user(2, model.PermRequest)
	// The metadata provider does not know this book; only the library does.
	w := model.Work{
		ForeignID: "ol:OL7W", Title: "Emma", Authors: []model.AuthorRef{{Name: "Jane Austen"}},
		PageCount: 300, HardcoverID: "7",
	}
	id, err := f.srv.Library.AddBook(ctx, &w, []model.MediaType{model.MediaEbook}, true)
	if err != nil {
		t.Fatal(err)
	}
	item := decodeBody[model.ShelfItemDTO](t, f.call(user, "PUT", "me/shelf/ol:OL7W", `{"status":"reading"}`, http.StatusOK))
	if item.Book.ID != id || item.Book.PageCount != 300 || item.Book.Media[model.MediaEbook].Status != model.StatusProcessing {
		t.Fatalf("item = %+v", item.Book)
	}

	u, err := f.st.GetUserByPlexID(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Another provider's result for the same book matches by foreign id only
	// when not in the library; the library one carries the entry.
	books, err := f.srv.bookDTOs(ctx, []model.Work{w, {ForeignID: "ol:OL1W", Title: "Dune"}}, u)
	if err != nil {
		t.Fatal(err)
	}
	if books[0].Shelf == nil || books[0].Shelf.Status != model.ShelfReading || books[1].Shelf != nil {
		t.Fatalf("shelf = %+v, %+v", books[0].Shelf, books[1].Shelf)
	}
	list := decodeBody[model.Page[model.ShelfItemDTO]](t, f.call(user, "GET", "me/shelf?status=reading", "", http.StatusOK))
	if list.Total != 1 || list.Results[0].Book.Shelf == nil {
		t.Fatalf("list = %+v", list)
	}
	theirs := decodeBody[model.Page[model.ShelfItemDTO]](t, f.call(other, "GET", "me/shelf", "", http.StatusOK))
	if theirs.Total != 0 {
		t.Errorf("other user sees %+v", theirs)
	}
}

func TestDownloadEventsSkipRangeContinuations(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	_, user := f.user(1, model.PermDownload)
	path := filepath.Join(t.TempDir(), "book.epub")
	if err := os.WriteFile(path, []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	book := store.Book{ForeignID: "ol:1", Title: "Book"}
	if err := f.st.UpsertBook(ctx, &book); err != nil {
		t.Fatal(err)
	}
	media := store.BookMedia{BookID: book.ID, MediaType: model.MediaEbook, Status: store.MediaAvailable}
	if err := f.st.CreateMedia(ctx, &media); err != nil {
		t.Fatal(err)
	}
	file := store.MediaFile{MediaID: media.ID, Path: path, Size: 7, Format: "epub"}
	if err := f.st.UpsertFile(ctx, &file); err != nil {
		t.Fatal(err)
	}
	get := func(url, rng string, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, url, nil)
		r.AddCookie(user)
		if rng != "" {
			r.Header.Set("Range", rng)
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %q = %d, want %d", url, rng, w.Code, want)
		}
	}
	fileURL := "/api/v1/files/" + strconv.FormatInt(file.ID, 10) + "/download"
	get(fileURL, "", http.StatusOK)
	get(fileURL, "bytes=0-", http.StatusPartialContent)
	get(fileURL, "bytes=3-", http.StatusPartialContent)
	get("/api/v1/files/999/download", "", http.StatusNotFound)
	get("/api/v1/library/"+strconv.FormatInt(book.ID, 10)+"/media/ebook/download", "", http.StatusOK)

	got, err := f.st.CountActivity(ctx, 0, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil || got.Downloads != 3 {
		t.Fatalf("downloads = %d, %v", got.Downloads, err)
	}
}

func TestWrapped(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	me, user := f.user(1, model.PermRequest)
	second, _ := f.user(2, model.PermRequest)
	third, _ := f.user(3, model.PermRequest)
	_, manager := f.user(4, model.PermManageUsers)

	finish := func(userID int64, id string, month time.Month, b store.ShelfBook) {
		t.Helper()
		at := time.Date(2025, month, 10, 12, 0, 0, 0, time.Local)
		b.UserID, b.ForeignID, b.Status, b.FinishedAt = userID, id, model.ShelfFinished, &at
		if err := f.st.UpsertShelfBook(ctx, &b); err != nil {
			t.Fatal(err)
		}
	}
	finish(me.ID, "ol:a", time.January, store.ShelfBook{
		Title: "A", Author: "Zed", PageCount: 100, Genres: []string{"SF"}, PublishedDate: "1990",
		ShelfEntry: model.ShelfEntry{MediaType: model.MediaEbook, Rating: 5},
	})
	finish(me.ID, "ol:b", time.March, store.ShelfBook{
		Title: "B", Author: "Amy", PageCount: 500, Genres: []string{"SF", "Classic"}, Series: "Saga", PublishedDate: "1850-01-01",
	})
	finish(me.ID, "ol:c", time.March, store.ShelfBook{
		Title: "C", Author: "Amy", PageCount: 900, DurationSeconds: 5400,
		ShelfEntry: model.ShelfEntry{MediaType: model.MediaAudiobook, Rating: 4},
	})
	finish(second.ID, "ol:a", time.May, store.ShelfBook{Title: "A", Genres: []string{"SF"}})

	get := func() model.WrappedDTO {
		t.Helper()
		return decodeBody[model.WrappedDTO](t, f.call(user, "GET", "me/wrapped/2025", "", http.StatusOK))
	}
	got := get()
	if got.ReaderPercentile != 0 {
		t.Errorf("percentile with two readers = %d", got.ReaderPercentile)
	}
	finish(third.ID, "ol:a", time.May, store.ShelfBook{Title: "A"})
	got = get()
	if got.ReaderPercentile != 66 {
		t.Errorf("percentile = %d", got.ReaderPercentile)
	}
	if got.Year != 2025 || got.BooksFinished != 3 || got.EbooksFinished != 1 || got.AudioFinished != 1 ||
		got.PagesRead != 600 || got.MinutesListened != 90 || got.AverageRating != 4.5 || got.BusiestMonth != 3 ||
		got.Monthly != [12]int{0: 1, 2: 2} {
		t.Errorf("totals = %+v", got)
	}
	if want := []model.WrappedCount{{Name: "Amy", Count: 2}, {Name: "Zed", Count: 1}}; !slices.Equal(got.TopAuthors, want) {
		t.Errorf("authors = %v", got.TopAuthors)
	}
	if want := []model.WrappedCount{{Name: "SF", Count: 2}, {Name: "Classic", Count: 1}}; !slices.Equal(got.TopGenres, want) {
		t.Errorf("genres = %v", got.TopGenres)
	}
	titles := []string{got.FirstBook.Book.Title, got.LastBook.Book.Title, got.LongestBook.Book.Title, got.OldestBook.Book.Title}
	if !slices.Equal(titles, []string{"A", "C", "C", "B"}) || len(got.FavouriteBooks) != 1 || got.FavouriteBooks[0].Book.Title != "A" {
		t.Errorf("highlights = %v, favourites = %+v", titles, got.FavouriteBooks)
	}

	f.call(user, "GET", "wrapped/2025", "", http.StatusForbidden)
	server := decodeBody[model.ServerWrappedDTO](t, f.call(manager, "GET", "wrapped/2025", "", http.StatusOK))
	if server.ActiveReaders != 3 || server.BooksFinished != 5 || server.Monthly != [12]int{0: 1, 2: 2, 4: 2} {
		t.Errorf("server = %+v", server)
	}
}
