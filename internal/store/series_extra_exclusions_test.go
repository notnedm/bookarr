package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
)

func TestSeriesExclusions(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st, ctx := New(conn), context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// A series without library books survives orphan cleanup while it holds one.
	series := Series{ForeignID: "name:dune|herbert", Name: "Dune", AuthorName: "Frank Herbert"}
	must(st.EnsureSeries(ctx, &series))
	must(st.SetSeriesExclusions(ctx, series.ID, []string{"ol:OL1W"}, true))
	must(st.DeleteOrphanSeries(ctx))
	if _, err := st.GetSeries(ctx, series.ID); err != nil {
		t.Fatal(err)
	}

	// A book joining the library later is excluded already.
	book := Book{ForeignID: "ol:OL1W", Title: "Dune"}
	must(st.UpsertBook(ctx, &book))
	must(st.CreateMedia(ctx, &BookMedia{BookID: book.ID, MediaType: model.MediaEbook}))
	linked := series
	must(st.LinkBookSeries(ctx, book.ID, &linked, "1"))
	rows, err := st.SeriesMedia(ctx, linked.ID, model.MediaEbook)
	must(err)
	if linked.ID != series.ID || len(rows) != 1 || !rows[0].Excluded {
		t.Fatalf("series %d, media = %+v", linked.ID, rows)
	}

	must(st.SetSeriesExclusions(ctx, series.ID, []string{"ol:OL1W"}, false))
	rows, err = st.SeriesMedia(ctx, series.ID, model.MediaEbook)
	must(err)
	all, err := st.SeriesExclusions(ctx, []int64{series.ID})
	must(err)
	if rows[0].Excluded || len(all[series.ID]) != 0 {
		t.Errorf("still excluded: %+v %v", rows, all)
	}

	// An exclusion under another provider's id applies, and including the book
	// under its own id removes it for good.
	other := Book{ForeignID: "ol:OL2W", Title: "Dune Messiah", HardcoverID: "9"}
	must(st.SetSeriesExclusions(ctx, series.ID, []string{"hc:9"}, true))
	must(st.UpsertBook(ctx, &other))
	must(st.CreateMedia(ctx, &BookMedia{BookID: other.ID, MediaType: model.MediaEbook}))
	excluded := func() bool {
		linked := series
		must(st.LinkBookSeries(ctx, other.ID, &linked, "2"))
		rows, err := st.SeriesMedia(ctx, series.ID, model.MediaEbook)
		must(err)
		return rows[1].Excluded
	}
	if !excluded() {
		t.Fatal("exclusion under hc: id ignored")
	}
	must(st.SetSeriesExclusions(ctx, series.ID, []string{"ol:OL2W"}, false))
	if excluded() {
		t.Error("excluded again after a relink")
	}
}
