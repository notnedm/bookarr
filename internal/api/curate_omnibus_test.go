package api

import (
	"context"
	"slices"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
)

func TestDropOmnibus(t *testing.T) {
	books := func() []model.BookDTO {
		return []model.BookDTO{
			{Work: model.Work{ForeignID: "plain", Title: "The Lightning Thief"}},
			{Work: model.Work{ForeignID: "subtitle", Title: "The Lightning Thief", Subtitle: "Lighting Thief / Sea of Monsters / Titan's Curse"}},
			{Work: model.Work{ForeignID: "stories", Title: "Stories", Subtitle: "A Collection"}},
			{Work: model.Work{ForeignID: "poems", Title: "The Collected Poems"}},
			{Work: model.Work{ForeignID: "box", Title: "Percy Jackson Box Set"}},
			{Work: model.Work{ForeignID: "collection", Title: "Percy", Collection: []model.WorkRef{{ForeignID: "a"}}}},
		}
	}
	ids := func(query string) []string {
		var out []string
		for _, b := range dropOmnibus(books(), query) {
			out = append(out, b.ForeignID)
		}
		return out
	}
	for _, query := range []string{"", "percy jackson", "completely percy"} {
		if got, want := ids(query), []string{"plain", "stories", "poems"}; !slices.Equal(got, want) {
			t.Errorf("%q keeps %v, want %v", query, got, want)
		}
	}
	for _, query := range []string{
		"percy box set", "Percy Boxed Set", "percy omnibus", "percy collection", "complete percy",
		"percy trilogy", "percy books 1-3", "lightning thief / sea of monsters",
	} {
		if got := ids(query); len(got) != len(books()) {
			t.Errorf("%q keeps %v, want all", query, got)
		}
	}
}

func TestSeriesCountsIgnoreOmnibus(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	_, manager := f.user(1, model.PermManageLibrary)
	omnibus := seriesWork("ol:OL9W", "Dune", "1")
	omnibus.Subtitle = "Dune / Dune Messiah"
	for _, w := range []model.Work{omnibus, seriesWork("ol:OL2W", "Dune Messiah", "2")} {
		if _, err := f.srv.Library.AddBook(ctx, &w, []model.MediaType{model.MediaEbook}, true); err != nil {
			t.Fatal(err)
		}
	}
	check := func(where string, s model.SeriesDTO) {
		t.Helper()
		ids := []string{}
		for _, b := range s.Books {
			ids = append(ids, b.ForeignID)
		}
		if slices.Contains(ids, omnibus.ForeignID) || s.Stats[model.MediaEbook].Total != len(ids) {
			t.Errorf("%s: books %v, stats %+v", where, ids, s.Stats)
		}
	}
	list := decodeBody[model.Page[model.SeriesDTO]](t, f.call(manager, "GET", "library/series", "", 200))
	if len(list.Results) != 1 || len(list.Results[0].Books) != 1 {
		t.Fatalf("library series = %+v", list)
	}
	check("list", list.Results[0])

	local, err := f.st.GetSeriesByForeignID(ctx, "name:dune|herbert")
	if err != nil {
		t.Fatal(err)
	}
	// The provider listing the record under its own id must not bring it back.
	page, err := f.srv.seriesDTO(ctx, &model.SeriesDetail{ForeignID: local.ForeignID, Name: "Dune",
		Works: []model.Work{omnibus, seriesWork("ol:OL2W", "Dune Messiah", "2")}}, local, nil)
	if err != nil {
		t.Fatal(err)
	}
	check("page", page)
}
