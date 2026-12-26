package library

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestAddBookReusesMatchAndLinksSeries(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st, ctx := store.New(conn), context.Background()
	s := New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	authors := []model.AuthorRef{{Name: "Frank Herbert"}}

	first, err := s.AddBook(ctx, &model.Work{ForeignID: "ol:OL1W", Title: "Dune", Authors: authors, Language: "en"},
		[]model.MediaType{model.MediaEbook}, true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.AddBook(ctx, &model.Work{
		ForeignID: "hc:7", Title: "Dune", Authors: []model.AuthorRef{{Name: "F. Herbert"}}, Language: "de", ISBN13: "9780000000001",
		Series: "Dune", SeriesPosition: "1", SeriesForeignID: "hc:series:1",
	}, []model.MediaType{model.MediaEbook}, true)
	if err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Fatalf("duplicate book %d next to %d", second, first)
	}
	b, err := st.GetBook(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if b.ForeignID != "ol:OL1W" || b.OpenLibraryID != "OL1W" || b.HardcoverID != "7" || b.ISBN13 != "9780000000001" ||
		b.Language != "en" || b.Authors[0].Name != "Frank Herbert" {
		t.Errorf("book = %+v", b)
	}
	links, err := st.SeriesForBooks(ctx, []int64{first})
	if err != nil {
		t.Fatal(err)
	}
	if got := links[first]; len(got) != 1 || got[0].ForeignID != "hc:series:1" || got[0].Position != "1" {
		t.Errorf("series = %+v", got)
	}
}
