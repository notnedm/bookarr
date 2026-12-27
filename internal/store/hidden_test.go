package store

import (
	"context"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
)

func TestHiddenMarks(t *testing.T) {
	ctx, s := context.Background(), newStore(t)
	alice, bob := &User{PlexID: 1}, &User{PlexID: 2}
	must(t, s.CreateUser(ctx, alice))
	must(t, s.CreateUser(ctx, bob))
	author := []model.AuthorRef{{Name: "Art Spiegelman"}}
	add := func(userID int64, scope, foreignID, title string) {
		t.Helper()
		must(t, s.AddHidden(ctx, &HiddenBook{UserID: userID, Scope: scope, ForeignID: foreignID, Title: title, Authors: author}))
	}
	add(alice.ID, ScopeHidden, "ol:OL1W", "Maus")
	add(alice.ID, ScopeHidden, "ol:OL1W", "Maus") // again: one entry
	add(0, ScopeHidden, "ol:OL2W", "Breakdowns")
	add(0, ScopeHidden, "ol:OL2W", "Breakdowns")

	// Another provider's records of the same books, and a namesake.
	books := []model.BookDTO{
		{Work: model.Work{ForeignID: "hc:1", Title: "MAUS (Graphic Novel)", Authors: []model.AuthorRef{{Name: "Spiegelman, Art"}}}},
		{Work: model.Work{ForeignID: "gb:2", Title: "Breakdowns", Authors: author}},
		{Work: model.Work{ForeignID: "hc:3", Title: "Maus", Authors: []model.AuthorRef{{Name: "Someone Else"}}}},
	}
	marks, err := s.HiddenMarks(ctx, alice.ID, books)
	must(t, err)
	if marks[0] != (HiddenMark{Mine: true}) || marks[1] != (HiddenMark{Everyone: true}) || marks[2] != (HiddenMark{}) {
		t.Errorf("alice = %+v", marks)
	}
	marks, err = s.HiddenMarks(ctx, bob.ID, books)
	must(t, err)
	if marks[0] != (HiddenMark{}) || marks[1] != (HiddenMark{Everyone: true}) {
		t.Errorf("bob = %+v", marks)
	}

	add(0, ScopeSensitive, "ol:OL1W", "Maus")
	add(0, ScopeAllowed, "hc:1", "Maus")
	marks, err = s.HiddenMarks(ctx, bob.ID, books[:1])
	must(t, err)
	if marks[0] != (HiddenMark{Allowed: true}) {
		t.Errorf("allowed must replace sensitive, got %+v", marks[0])
	}

	for userID, want := range map[int64]int{alice.ID: 1, bob.ID: 0, 0: 2} {
		list, err := s.ListHidden(ctx, userID, "", "", nil)
		must(t, err)
		if len(list) != want {
			t.Errorf("list %d = %+v, want %d", userID, list, want)
		}
	}
	list, err := s.ListHidden(ctx, alice.ID, "hc:1", "Maus", author)
	must(t, err)
	if len(list) != 1 || list[0].ForeignID != "ol:OL1W" {
		t.Errorf("entries covering hc:1 = %+v", list)
	}
}
