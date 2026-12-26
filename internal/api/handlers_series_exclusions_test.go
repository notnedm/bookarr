package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
)

func TestSeriesExclusionsEndpoint(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	_, manager := f.user(1, model.PermManageLibrary)
	_, plain := f.user(2, model.PermRequest)
	for _, w := range []model.Work{seriesWork("ol:OL1W", "Dune", "1"), seriesWork("ol:OL2W", "Dune Messiah", "2")} {
		if _, err := f.srv.Library.AddBook(ctx, &w, []model.MediaType{model.MediaEbook}, true); err != nil {
			t.Fatal(err)
		}
	}
	const path = "series/name:dune%7Cherbert/exclusions"
	set := func(body string) model.SeriesDTO {
		return decodeBody[model.SeriesDTO](t, f.call(manager, "PUT", path, body, http.StatusOK))
	}
	f.call(plain, "PUT", path, `{"foreignIds":["ol:OL2W"],"excluded":true}`, http.StatusForbidden)
	f.call(manager, "PUT", path, `{"foreignIds":["ol:OL2W"]}`, http.StatusBadRequest)

	excluded := func(s model.SeriesDTO) map[string]bool {
		out := map[string]bool{}
		for _, b := range s.Books {
			if b.Excluded {
				out[b.ForeignID] = true
			}
		}
		return out
	}
	got := set(`{"foreignIds":["ol:OL2W"],"excluded":true}`)
	if e := excluded(got); len(e) != 1 || !e["ol:OL2W"] || got.Stats[model.MediaEbook] != (model.SeriesStats{Total: 1, Missing: 1}) {
		t.Fatalf("excluded = %v, stats = %+v", e, got.Stats)
	}
	list := decodeBody[model.Page[model.SeriesDTO]](t, f.call(manager, "GET", "library/series", "", http.StatusOK))
	if e := excluded(list.Results[0]); !e["ol:OL2W"] || list.Results[0].Stats[model.MediaEbook].Total != 1 {
		t.Errorf("library series = %+v", list.Results[0])
	}
	got = set(`{"foreignIds":["ol:OL2W"],"excluded":false}`)
	if len(excluded(got)) != 0 || got.Stats[model.MediaEbook].Total != 2 {
		t.Errorf("included again = %+v", got.Stats)
	}
}
