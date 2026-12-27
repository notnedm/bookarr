package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
)

func TestMergeDuplicateSeries(t *testing.T) {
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
	// Rows as an earlier release stored them, which upsertSeries would now merge.
	series := func(foreignID, name string) int64 {
		id, err := insert(ctx, conn, `INSERT INTO series(foreign_id, name, author_name) VALUES(?,?,'Rick Riordan')`, foreignID, name)
		must(err)
		return id
	}
	book := func(seriesID int64, id, title, subtitle, position string) int64 {
		b := Book{ForeignID: id, Title: title, Subtitle: subtitle}
		must(st.UpsertBook(ctx, &b))
		must(st.CreateMedia(ctx, &BookMedia{BookID: b.ID, MediaType: model.MediaEbook}))
		_, err := conn.Exec(`INSERT INTO book_series(book_id, series_id, position, position_num) VALUES(?,?,?,?)`,
			b.ID, seriesID, position, PositionNum(position))
		must(err)
		return b.ID
	}
	old := series("name:percy jackson and the olympians|riordan", "Percy Jackson & the Olympians")
	kept := series("hc:series:5193", "Percy Jackson and the Olympians")
	senior := series("hc:series:164368", "Percy Jackson and the Olympians: The Senior Year Adventures")
	first := book(old, "ol:1", "The Lightning Thief", "", "1")
	second := book(kept, "ol:2", "The Sea of Monsters", "", "2")
	third := book(kept, "ol:3", "The Titan's Curse", "", "3")
	omnibus := book(kept, "hc:219252", "The Lightning Thief", "Lighting Thief / Sea of Monsters / Titan's Curse", "1")
	book(senior, "ol:s1", "The Chalice of the Gods", "", "1")
	_, err = conn.Exec(`INSERT INTO series_aliases(foreign_id, series_id) VALUES('audible:series:A', ?)`, old)
	must(err)
	// One exclusion made on each row, the second on a book of the other.
	must(st.SetSeriesExclusions(ctx, old, []string{"ol:9", "ol:3"}, true))
	must(st.SetSeriesExclusions(ctx, kept, []string{"ol:9"}, true))

	for range 2 {
		must(st.MergeDuplicateSeries(ctx))

		list, total, err := st.ListLibrarySeries(ctx, false, 0, 0)
		must(err)
		if total != 2 || len(list) != 2 {
			t.Fatalf("series = %+v", list)
		}
		for _, id := range []string{"name:percy jackson and the olympians|riordan", "audible:series:A", "hc:series:5193"} {
			got, err := st.GetSeriesByForeignID(ctx, id)
			must(err)
			if got.ID != kept || got.ForeignID != "hc:series:5193" {
				t.Errorf("%s resolves to %+v", id, got)
			}
		}
		members, err := st.SeriesBookIDs(ctx, []int64{kept, senior}, false)
		must(err)
		if want := []int64{first, second, third}; !slices.Equal(members[kept], want) || len(members[senior]) != 1 {
			t.Errorf("members = %v, want %v without %d", members, want, omnibus)
		}
		media, err := st.SeriesMedia(ctx, kept, model.MediaEbook)
		must(err)
		if len(media) != 3 || !media[2].Excluded || media[0].Excluded {
			t.Errorf("media = %+v", media)
		}
		exclusions, err := st.SeriesExclusions(ctx, []int64{kept})
		must(err)
		if got := exclusions[kept]; len(got) != 2 || !got["ol:9"] || !got["ol:3"] {
			t.Errorf("exclusions = %v", got)
		}
	}

	// A series holding only an omnibus is not listed.
	only := series("hc:series:7", "Heroes")
	book(only, "ol:box", "Heroes Box Set", "", "")
	if _, total, err := st.ListLibrarySeries(ctx, false, 0, 0); err != nil || total != 2 {
		t.Errorf("series = %d, %v", total, err)
	}
}

func TestSeriesKey(t *testing.T) {
	key := func(name string) string {
		n, _ := seriesKey(name, "x")
		return n
	}
	for _, c := range [][2]string{
		{"Percy Jackson & the Olympians", "Percy Jackson and the Olympians"},
		{"Fire + Ice", "Fire and Ice"},
		{"The Expanse Series", "Expanse"},
		{"A Twilight Saga", "Twilight"},
		{"The Old Kingdom Sequence", "Old Kingdom"},
	} {
		if key(c[0]) != key(c[1]) {
			t.Errorf("%q and %q differ", c[0], c[1])
		}
	}
	if key("Saga") != "saga" || key("Dune") == key("Dune Chronicles") {
		t.Errorf("Saga = %q", key("Saga"))
	}
}
