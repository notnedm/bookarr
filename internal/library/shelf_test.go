package library

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestWatchlistNotification(t *testing.T) {
	e := newEnv(t)
	var got []string
	e.s.Notify = func(ctx context.Context, userID int64, n model.NotificationDTO) {
		e.must(e.st.CreateNotification(ctx, userID, &n))
		got = append(got, fmt.Sprintf("%d %s", userID, n.Type))
	}
	user := func(plexID int64) int64 {
		u := &store.User{PlexID: plexID}
		e.must(e.st.CreateUser(e.ctx, u))
		return u.ID
	}
	shelve := func(userID int64, status model.ShelfStatus) {
		e.must(e.st.UpsertShelfBook(e.ctx, &store.ShelfBook{
			UserID: userID, ForeignID: "ol:Hobbit", Title: "Hobbit",
			ShelfEntry: model.ShelfEntry{Status: status},
		}))
	}
	want, reading, finished, requester := user(1), user(2), user(3), user(4)
	// Shelved before the book is in the library: AddBook links the rows.
	shelve(want, model.ShelfWant)
	shelve(reading, model.ShelfReading)
	shelve(finished, model.ShelfFinished)
	shelve(requester, model.ShelfWant)
	bookID, mediaID := e.add("Hobbit", model.MediaEbook)
	if row, err := e.st.FindShelfBook(e.ctx, want, "ol:Hobbit", 0); err != nil || row.BookID != bookID {
		t.Fatalf("shelf row = %+v, %v", row, err)
	}
	e.must(e.st.CreateRequest(e.ctx, &store.Request{
		BookID: bookID, MediaType: model.MediaEbook, Status: model.RequestAvailable, RequestedBy: requester,
	}))

	e.s.AfterImport(e.ctx, mediaID)
	e.s.AfterImport(e.ctx, mediaID) // an upgrade announces nothing

	expect := []string{
		fmt.Sprintf("%d watchlist.available", want),
		fmt.Sprintf("%d watchlist.available", reading),
		fmt.Sprintf("%d request.available", requester),
	}
	if !slices.Equal(got, expect) {
		t.Fatalf("notifications = %v, want %v", got, expect)
	}
}
