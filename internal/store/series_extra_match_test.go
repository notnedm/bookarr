package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
)

func TestFindBookForWork(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st, ctx := New(conn), context.Background()
	herbert := []model.AuthorRef{{Name: "Frank Herbert"}}
	dune := Book{ForeignID: "ol:OL1W", OpenLibraryID: "OL1W", HardcoverID: "7", GoogleID: "g1", ISBN13: "9780000000001",
		Title: "The Dune", Authors: herbert, Audiobook: &model.AudiobookInfo{ASIN: "B01"}}
	saga := Book{ForeignID: "ol:OL2W", Title: "Saga: One", Authors: []model.AuthorRef{{Name: "Ann O'Brien"}}}
	for _, b := range []*Book{&dune, &saga} {
		if err := st.UpsertBook(ctx, b); err != nil {
			t.Fatal(err)
		}
	}

	for name, tc := range map[string]struct {
		work model.Work
		want int64 // 0 = not found
	}{
		"foreign id":        {model.Work{ForeignID: "ol:OL1W"}, dune.ID},
		"hardcover id":      {model.Work{ForeignID: "hc:7"}, dune.ID},
		"google id":         {model.Work{ForeignID: "gb:g1"}, dune.ID},
		"isbn13":            {model.Work{ForeignID: "zz:9", ISBN13: "9780000000001"}, dune.ID},
		"audible asin":      {model.Work{ForeignID: "audible:B01"}, dune.ID},
		"title and surname": {model.Work{ForeignID: "zz:9", Title: "Dune!", Subtitle: "Deluxe", Authors: []model.AuthorRef{{Name: "Herbert, Frank"}}}, dune.ID},
		"punctuated name":   {model.Work{ForeignID: "hc:9", Title: "Saga", Authors: []model.AuthorRef{{Name: "A. O’Brien"}}}, saga.ID},
		"series note":       {model.Work{ForeignID: "zz:X", Title: "Dune (Dune Chronicles, Book One) [Unabridged]", Authors: herbert}, dune.ID},
		"other hardcover":   {model.Work{ForeignID: "hc:9", ISBN13: "9780000000001", Title: "Dune", Authors: herbert}, 0},
		"graphic title":     {model.Work{ForeignID: "zz:9", Title: "Dune", Subtitle: "The Graphic Novel", Authors: herbert}, 0},
		"graphic isbn":      {model.Work{ForeignID: "zz:9", Title: "Dune: The Graphic Novel", ISBN13: "9780000000001"}, 0},
		"other subtitle":    {model.Work{ForeignID: "hc:9", Title: "Saga: Two", Authors: saga.Authors}, 0},
		"other author":      {model.Work{ForeignID: "hc:9", Title: "Dune", Authors: saga.Authors}, 0},
		"no author":         {model.Work{ForeignID: "hc:9", Title: "Dune"}, 0},
	} {
		b, err := st.FindBookForWork(ctx, &tc.work)
		switch {
		case tc.want == 0:
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("%s: %v, %v", name, b, err)
			}
		case err != nil || b.ID != tc.want:
			t.Errorf("%s: %v, %v, want book %d", name, b, err, tc.want)
		}
	}
}
