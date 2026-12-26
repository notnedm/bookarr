package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
)

func TestSeriesLinking(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st, ctx := New(conn), context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	book := func(id, title, position string) int64 {
		b := Book{ForeignID: id, Title: title}
		check(st.UpsertBook(ctx, &b))
		check(st.CreateMedia(ctx, &BookMedia{BookID: b.ID, MediaType: model.MediaEbook}))
		check(st.LinkBookSeries(ctx, b.ID, &Series{ForeignID: "name:s|a", Name: "The S"}, position))
		return b.ID
	}
	// Numeric order, not text order; non-numeric last.
	ten := book("ol:10", "Ten", "10")
	extra := book("ol:x", "Extra", "")
	two := book("ol:2", "Two", "2")
	half := book("ol:25", "Half", "2.5")

	series, err := st.GetSeriesByForeignID(ctx, "name:s|a")
	check(err)
	rows, err := st.SeriesMedia(ctx, series.ID, model.MediaEbook)
	check(err)
	var order []int64
	for _, r := range rows {
		order = append(order, r.BookID)
	}
	if want := []int64{two, half, ten, extra}; !slices.Equal(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}

	// A later result without a position keeps the known one.
	check(st.LinkBookSeries(ctx, two, &Series{ForeignID: "name:s|a", Name: "The S"}, ""))
	links, err := st.SeriesForBooks(ctx, []int64{two})
	check(err)
	if got := links[two]; len(got) != 1 || got[0].Position != "2" {
		t.Fatalf("links = %+v", got)
	}

	// Moving every book to another series removes the emptied one.
	for _, id := range []int64{ten, extra, two, half} {
		check(st.LinkBookSeries(ctx, id, &Series{ForeignID: "hc:series:1", Name: "Other"}, ""))
	}
	list, total, err := st.ListLibrarySeries(ctx, false, 0, 0)
	check(err)
	if total != 1 || len(list) != 1 || list[0].ForeignID != "hc:series:1" {
		t.Fatalf("series = %d %+v", total, list)
	}
	if _, total, err := st.ListLibrarySeries(ctx, true, 0, 0); err != nil || total != 0 {
		t.Fatalf("available series = %d, %v", total, err)
	}

	// The same series under other providers' ids stays one row, under the best
	// id whatever order they arrive in.
	for _, v := range []Series{
		{ForeignID: "name:saga|doe", Name: "The Saga", AuthorName: "Jane Doe"},
		{ForeignID: "audible:series:A", Name: "Saga", AuthorName: "J. Doe"},
		{ForeignID: "hc:series:9", Name: "Saga", AuthorName: "Jane Doe"},
		{ForeignID: "name:saga|doe", Name: "saga (name)", AuthorName: "Jane Doe"},
		{ForeignID: "audible:series:A", Name: "Saga: Audible", AuthorName: "Jane Doe"},
	} {
		check(st.LinkBookSeries(ctx, ten, &v, "1"))
	}
	for _, id := range []string{"name:saga|doe", "audible:series:A", "hc:series:9"} {
		got, err := st.GetSeriesByForeignID(ctx, id)
		check(err)
		if got.ForeignID != "hc:series:9" || got.Name != "Saga" {
			t.Errorf("%s resolves to %+v", id, got)
		}
	}
	// Another author's series of that name is a different one.
	check(st.LinkBookSeries(ctx, two, &Series{ForeignID: "name:saga|roe", Name: "Saga", AuthorName: "Ann Roe"}, "1"))
	if _, total, err := st.ListLibrarySeries(ctx, false, 0, 0); err != nil || total != 3 {
		t.Errorf("series = %d, %v", total, err)
	}
}
