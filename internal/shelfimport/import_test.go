package shelfimport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const goodreadsCSV = "\ufeff" + `Book Id,Title,Author,Author l-f,Additional Authors,ISBN,ISBN13,My Rating,Average Rating,Publisher,Binding,Number of Pages,Year Published,Original Publication Year,Date Read,Date Added,Bookshelves,Bookshelves with positions,Exclusive Shelf,My Review,Spoiler,Private Notes,Read Count,Owned Copies
234225,"Dune (Dune, #1)",Frank Herbert,"Herbert, Frank",,="0441013597",="9780441013593",5,4.27,Ace,Paperback,604,2005,1965,2024/03/02,2023/01/15,,,read,"Great, ""really""",,,1,0
77,Home Printed,Nobody Known,"Known, Nobody",,="",="",0,0,,Audible Audio,120,,,,2024/05/01,,,read,,,,1,0
88,Someday,Jane Doe,"Doe, Jane",,="",="",0,0,,Paperback,,,,,2024/06/01,to-read,,to-read,,,,0,0
99,Abandoned,Jane Doe,"Doe, Jane",,="",="",0,0,,Paperback,,,,,2024/06/01,dnf,,dnf,,,,0,0
`

const storyGraphCSV = `Title,Authors,Contributors,ISBN/UID,Format,Read Status,Date Added,Last Date Read,Dates Read,Read Count,Moods,Pace,Star Rating,Review,Tags,Owned?
Dune,"Frank Herbert, Someone Else",,9780441013593,audio,read,2023/01/15,2024/03/02,2024/02/01-2024/03/02,1,adventurous,slow,4.25,,,No
Untracked,Jane Doe,,6f1c2a9e-uid,digital,currently-reading,2024-04-01,,,0,,,,,,No
`

func TestParseGoodreads(t *testing.T) {
	f, err := Parse(strings.NewReader(goodreadsCSV))
	if err != nil {
		t.Fatal(err)
	}
	if f.Source != Goodreads || len(f.Rows) != 3 || f.Skipped != 1 {
		t.Fatalf("file = %+v", f)
	}
	dune := f.Rows[0]
	if dune.ID != "234225" || dune.ISBN13 != "9780441013593" || dune.ISBN != "0441013597" || dune.Rating != 5 ||
		dune.Pages != 604 || dune.Status != model.ShelfFinished || dune.StatusDate.In(time.Local).Format("2006-01-02") != "2024-03-02" {
		t.Errorf("dune = %+v", dune)
	}
	// Finished without a read date: the date added stands in.
	home := f.Rows[1]
	if home.ISBN13 != "" || home.MediaType != model.MediaAudiobook || !home.StatusDate.Equal(home.Added) || home.Added.IsZero() {
		t.Errorf("home = %+v", home)
	}
	if f.Rows[2].Status != model.ShelfWant {
		t.Errorf("want = %+v", f.Rows[2])
	}
}

func TestParseStoryGraph(t *testing.T) {
	f, err := Parse(strings.NewReader(storyGraphCSV))
	if err != nil {
		t.Fatal(err)
	}
	if f.Source != StoryGraph || len(f.Rows) != 2 {
		t.Fatalf("file = %+v", f)
	}
	dune, other := f.Rows[0], f.Rows[1]
	if dune.Author != "Frank Herbert" || dune.ISBN13 != "9780441013593" || dune.Rating != 4 ||
		dune.MediaType != model.MediaAudiobook || dune.Status != model.ShelfFinished {
		t.Errorf("dune = %+v", dune)
	}
	if other.ID != "6f1c2a9e-uid" || other.ISBN13 != "" || other.Status != model.ShelfReading || other.MediaType != model.MediaEbook {
		t.Errorf("other = %+v", other)
	}
}

func TestParseRejectsOtherCSV(t *testing.T) {
	if _, err := Parse(strings.NewReader("a,b\n1,2\n")); err == nil {
		t.Fatal("accepted")
	}
}

type finder map[string]*model.Work // by ISBN or title; a nil entry fails

func (f finder) Find(_ context.Context, isbn, title, _ string) (*model.Work, error) {
	if w, ok := f[isbn+title]; ok && w == nil {
		return nil, errors.New("provider down")
	}
	if w := f[isbn+title]; w != nil {
		return w, nil
	}
	return nil, metadata.ErrNotFound
}

func TestImport(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st, ctx := store.New(conn), context.Background()
	u := &store.User{PlexID: 1}
	if err := st.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	known := finder{"9780441013593": {ForeignID: "ol:OL1W", Title: "Dune", PageCount: 500}}
	s := New(st, known, func(events.Event) {}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.interval = 0
	run := func(csv string) Summary {
		t.Helper()
		f, err := Parse(strings.NewReader(csv))
		if err != nil {
			t.Fatal(err)
		}
		j, err := s.Begin(u.ID, f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Begin(u.ID, f); err != ErrRunning {
			t.Fatalf("second import: %v", err)
		}
		j.Run(ctx)
		sum, ok := s.Summary(u.ID, j.ID)
		if !ok || sum.Status != StatusCompleted || sum.Done != sum.Total {
			t.Fatalf("summary = %+v", sum)
		}
		return sum
	}
	row := func(id string) *store.ShelfBook {
		t.Helper()
		b, err := st.FindShelfBook(ctx, u.ID, id, 0)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return b
	}

	if got := run(goodreadsCSV).Counts; got != (Counts{Added: 1, Unmatched: 2, Skipped: 1}) {
		t.Fatalf("first = %+v", got)
	}
	if b := row("import:goodreads:77"); b.Title != "Home Printed" || b.Author != "Nobody Known" || b.PageCount != 120 || b.FinishedAt == nil {
		t.Errorf("unmatched = %+v", b)
	}
	// A lookup that fails says nothing about the book: nothing is stored.
	known["Outage"] = nil
	outage := "Book Id,Title,Author,Exclusive Shelf\n5,Outage,Jane Doe,read\n"
	if got := run(outage).Counts; got != (Counts{Skipped: 1}) {
		t.Fatalf("outage = %+v", got)
	}
	if _, err := st.FindShelfBook(ctx, u.ID, "import:goodreads:5", 0); err != store.ErrNotFound {
		t.Errorf("stored during outage: %v", err)
	}
	// The same file again changes nothing.
	if got := run(goodreadsCSV).Counts; got != (Counts{Unmatched: 2, Skipped: 2}) {
		t.Fatalf("again = %+v", got)
	}

	// A book matched on a later import moves to its identity.
	known["Home Printed"] = &model.Work{ForeignID: "ol:OL2W", Title: "Home Printed"}
	run(goodreadsCSV)
	if b := row("ol:OL2W"); b.FinishedAt == nil || b.PageCount != 120 {
		t.Errorf("moved = %+v", b)
	}
	if _, err := st.FindShelfBook(ctx, u.ID, "import:goodreads:77", 0); err != store.ErrNotFound {
		t.Errorf("old key: %v", err)
	}

	// An older status does not replace a newer one, but fills a rating.
	b := row("ol:OL1W")
	later := time.Now().UTC().Truncate(time.Second)
	b.FinishedAt, b.Rating = &later, 0
	if err := st.UpsertShelfBook(ctx, b); err != nil {
		t.Fatal(err)
	}
	run(goodreadsCSV)
	if b = row("ol:OL1W"); !b.FinishedAt.Equal(later) || b.Rating != 5 {
		t.Errorf("merged = %+v", b.ShelfEntry)
	}
}
