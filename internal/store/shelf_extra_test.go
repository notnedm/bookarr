package store

import (
	"context"
	"slices"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
)

func shelve(t *testing.T, st *Store, userID int64, foreignID, title string, status model.ShelfStatus) {
	t.Helper()
	must(t, st.UpsertShelfBook(context.Background(), &ShelfBook{
		UserID: userID, ForeignID: foreignID, Title: title, ShelfEntry: model.ShelfEntry{Status: status},
	}))
}

func TestShelfLinkAndList(t *testing.T) {
	st, ctx := newStore(t), context.Background()
	u := &User{PlexID: 1}
	must(t, st.CreateUser(ctx, u))
	shelve(t, st, u.ID, "hc:7", "Dune", model.ShelfWant)
	shelve(t, st, u.ID, "audible:B01", "Dune (audio)", model.ShelfReading)
	shelve(t, st, u.ID, "ol:OL9W", "Another", model.ShelfFinished)

	book := Book{ForeignID: "ol:OL1W", Title: "Dune", HardcoverID: "7", Audiobook: &model.AudiobookInfo{ASIN: "B01"}}
	must(t, st.UpsertBook(ctx, &book))
	must(t, st.LinkShelfBook(ctx, &book, &model.Work{ForeignID: book.ForeignID}))

	// The library's id finds rows shelved under other providers' ids.
	row, err := st.FindShelfBook(ctx, u.ID, "ol:OL1W", book.ID)
	must(t, err)
	if row.BookID != book.ID {
		t.Fatalf("row = %+v", row)
	}
	refs, err := st.ShelfRefs(ctx, u.ID, []string{"ol:OL9W"}, []int64{book.ID})
	must(t, err)
	if len(refs) != 3 {
		t.Fatalf("refs = %+v", refs)
	}

	counts, err := st.CountShelf(ctx, u.ID)
	must(t, err)
	if counts != (ShelfCounts{Want: 1, Reading: 1, Finished: 1}) {
		t.Errorf("counts = %+v", counts)
	}
	rows, total, err := st.ListShelf(ctx, u.ID, "", "title", 2, 0)
	must(t, err)
	var titles []string
	for _, r := range rows {
		titles = append(titles, r.Title)
	}
	if total != 3 || !slices.Equal(titles, []string{"Another", "Dune"}) {
		t.Errorf("titles = %v of %d", titles, total)
	}

	must(t, st.DeleteShelfBook(ctx, u.ID, "ol:OL1W", book.ID))
	if counts, err = st.CountShelf(ctx, u.ID); err != nil || counts != (ShelfCounts{Finished: 1}) {
		t.Errorf("after delete = %+v, %v", counts, err)
	}
}
