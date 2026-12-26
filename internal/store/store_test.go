package store

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return New(conn)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestMigrationsReopenAndSeed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dir with #?%", "x.db")
	must(t, os.MkdirAll(filepath.Dir(path), 0o750))
	for range 2 {
		conn, err := db.Open(path)
		must(t, err)
		profiles, err := New(conn).ListQualityProfiles(context.Background())
		must(t, err)
		if len(profiles) != 2 || profiles[0].MediaType != model.MediaEbook || !profiles[1].IsDefault || profiles[1].MinBitrateKbps != 32 {
			t.Fatalf("seeded profiles = %+v", profiles)
		}
		must(t, conn.Close())
	}
}

func TestSettingsKeepDefaultsForAbsentFields(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	must(t, s.SetJSON(ctx, "general", map[string]any{"appTitle": "Shelf"}))
	g, err := s.General(ctx)
	must(t, err)
	if g.AppTitle != "Shelf" || !g.NewPlexUserAccess || !slices.Equal(g.Languages, []string{"en"}) || g.DefaultPermissions != 80 {
		t.Fatalf("general = %+v", g)
	}
}

func TestListLibraryFilters(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	add := func(foreignID, title, author string, media ...BookMedia) {
		b := Book{ForeignID: foreignID, Title: title, Authors: []model.AuthorRef{{Name: author}}}
		must(t, s.UpsertBook(ctx, &b))
		for _, m := range media {
			m.BookID = b.ID
			must(t, s.CreateMedia(ctx, &m))
		}
	}
	add("ol:1", "The Zebra", "Ann Young",
		BookMedia{MediaType: model.MediaEbook, Status: MediaAvailable},
		BookMedia{MediaType: model.MediaAudiobook, Status: MediaMissing, Monitored: true})
	add("ol:2", "Apple 100%", "Bob Adams", BookMedia{MediaType: model.MediaEbook, Status: MediaMissing})
	add("ol:3", "Not In Library", "Cy Cole")

	yes := true
	for name, tc := range map[string]struct {
		filter LibraryFilter
		want   []string
	}{
		"all, article ignored in title sort": {LibraryFilter{}, []string{"ol:2", "ol:1"}},
		"by author surname":                  {LibraryFilter{Sort: "author"}, []string{"ol:2", "ol:1"}},
		"status applies to the media type":   {LibraryFilter{MediaType: model.MediaEbook, Status: "available"}, []string{"ol:1"}},
		"monitored and missing":              {LibraryFilter{Status: "missing", Monitored: &yes}, []string{"ol:1"}},
		"available only":                     {LibraryFilter{AvailableOnly: true}, []string{"ol:1"}},
		"available only for media type":      {LibraryFilter{AvailableOnly: true, MediaType: model.MediaAudiobook}, nil},
		"query matches author":               {LibraryFilter{Query: "adams"}, []string{"ol:2"}},
		"query wildcards are literal":        {LibraryFilter{Query: "%"}, []string{"ol:2"}},
	} {
		books, total, err := s.ListLibrary(ctx, tc.filter)
		must(t, err)
		var got []string
		for _, b := range books {
			got = append(got, b.ForeignID)
		}
		if !slices.Equal(got, tc.want) || total != len(tc.want) {
			t.Errorf("%s: got %v (total %d), want %v", name, got, total, tc.want)
		}
	}

	books, total, err := s.ListLibrary(ctx, LibraryFilter{Limit: 1, Offset: 1})
	must(t, err)
	if total != 2 || len(books) != 1 || books[0].ForeignID != "ol:1" || books[0].Authors[0].Name != "Ann Young" {
		t.Fatalf("page = %+v total %d", books, total)
	}
}

func TestRequestsCountsAndLatest(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	alice := User{PlexID: 1, Username: "alice"}
	bob := User{PlexID: 2, Username: "bob"}
	must(t, s.CreateUser(ctx, &alice))
	must(t, s.CreateUser(ctx, &bob))
	book := Book{ForeignID: "ol:1", Title: "T"}
	must(t, s.UpsertBook(ctx, &book))
	create := func(u User, mt model.MediaType, status model.RequestStatus) int64 {
		r := Request{BookID: book.ID, MediaType: mt, Status: status, RequestedBy: u.ID}
		must(t, s.CreateRequest(ctx, &r))
		return r.ID
	}
	create(alice, model.MediaEbook, model.RequestDeclined)
	newest := create(bob, model.MediaEbook, model.RequestPending)
	create(alice, model.MediaAudiobook, model.RequestApproved)

	all, err := s.CountRequests(ctx, 0)
	must(t, err)
	if want := (RequestCounts{Pending: 1, Approved: 1, Declined: 1, Total: 3}); all != want {
		t.Errorf("counts = %+v, want %+v", all, want)
	}
	mine, err := s.CountRequests(ctx, bob.ID)
	must(t, err)
	if want := (RequestCounts{Pending: 1, Total: 1}); mine != want {
		t.Errorf("bob counts = %+v, want %+v", mine, want)
	}

	list, total, err := s.ListRequests(ctx, RequestFilter{RequestedBy: alice.ID, Limit: 1})
	must(t, err)
	if total != 2 || len(list) != 1 || list[0].MediaType != model.MediaAudiobook {
		t.Errorf("alice page = %+v total %d", list, total)
	}

	latest, err := s.LatestRequests(ctx, []int64{book.ID})
	must(t, err)
	if got := latest[book.ID][model.MediaEbook]; got.ID != newest || got.Status != model.RequestPending {
		t.Errorf("latest ebook request = %+v", got)
	}

	users, err := s.ListUsers(ctx)
	must(t, err)
	if users[0].RequestCount != 2 || users[1].RequestCount != 1 {
		t.Errorf("request counts = %+v", users)
	}
}
