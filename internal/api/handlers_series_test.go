package api

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func seriesWork(id, title, position string) model.Work {
	return model.Work{
		ForeignID: id, Title: title, Authors: []model.AuthorRef{{Name: "Frank Herbert"}},
		Series: "Dune", SeriesPosition: position, SeriesForeignID: "name:dune|herbert",
	}
}

func TestSeriesMergesLibraryState(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	_, manager := f.user(1, model.PermManageLibrary)
	_, plain := f.user(2, model.PermRequest)

	second := seriesWork("ol:OL2W", "Dune Messiah", "2")
	id, err := f.srv.Library.AddBook(ctx, &second, []model.MediaType{model.MediaEbook}, true)
	if err != nil {
		t.Fatal(err)
	}
	local, err := f.st.GetSeriesByForeignID(ctx, "name:dune|herbert")
	if err != nil {
		t.Fatal(err)
	}
	dto, err := f.srv.seriesDTO(ctx, &model.SeriesDetail{
		ForeignID: local.ForeignID, Name: "Dune",
		Works: []model.Work{seriesWork("ol:OL1W", "Dune", "1"), second},
	}, local, nil)
	if err != nil {
		t.Fatal(err)
	}
	if dto.ID != local.ID || len(dto.Books) != 2 || dto.Books[0].ID != 0 || dto.Books[1].ID != id {
		t.Fatalf("series = %+v", dto)
	}
	if got := dto.Stats[model.MediaEbook]; got != (model.SeriesStats{Total: 2, Missing: 1}) {
		t.Errorf("ebook stats = %+v", got)
	}
	if got := dto.Stats[model.MediaAudiobook]; got != (model.SeriesStats{Total: 2}) {
		t.Errorf("audiobook stats = %+v", got)
	}

	// The library list holds only series a plain user can download from.
	list := func(c *http.Cookie) model.Page[model.SeriesDTO] {
		return decodeBody[model.Page[model.SeriesDTO]](t, f.call(c, "GET", "library/series", "", http.StatusOK))
	}
	if got := list(plain); got.Total != 0 {
		t.Errorf("plain user sees %+v", got)
	}
	got := list(manager)
	if got.Total != 1 || len(got.Results[0].Books) != 1 || got.Results[0].Books[0].SeriesForeignID != local.ForeignID {
		t.Fatalf("library series = %+v", got)
	}

	// Removing the last book removes the series.
	if err := f.srv.Library.DeleteBook(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if got := list(manager); got.Total != 0 {
		t.Errorf("after delete = %+v", got)
	}
}

func TestSeriesMatchesOtherProviderIDs(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	add := func(id, title, position string) int64 {
		w := seriesWork(id, title, position)
		bookID, err := f.srv.Library.AddBook(ctx, &w, []model.MediaType{model.MediaEbook}, true)
		if err != nil {
			t.Fatal(err)
		}
		return bookID
	}
	messiah := add("ol:OL2W", "Dune Messiah", "2")
	extra := add("ol:OL3W", "Paul of Dune", "1.5")
	local, err := f.st.GetSeriesByForeignID(ctx, "name:dune|herbert")
	if err != nil {
		t.Fatal(err)
	}
	dto, err := f.srv.seriesDTO(ctx, &model.SeriesDetail{
		ForeignID: local.ForeignID, Name: "Dune",
		Works: []model.Work{seriesWork("hc:1", "Dune", "1"), seriesWork("hc:2", "Dune Messiah", "2")},
	}, local, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, b := range dto.Books {
		got = append(got, b.ID)
	}
	if want := []int64{0, extra, messiah}; !slices.Equal(got, want) {
		t.Fatalf("books = %v, want %v", got, want)
	}
	if b := dto.Books[2]; b.ForeignID != "ol:OL2W" || b.Media[model.MediaEbook].Status != model.StatusProcessing {
		t.Errorf("matched book = %+v", b)
	}
}

// A request under another provider's id is the same request.
func TestRequestDedupesAcrossProviders(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	_, user := f.user(1, model.PermRequest)
	f.call(user, "POST", "requests", `{"foreignId":"ol:OL1W","mediaTypes":["ebook"]}`, http.StatusCreated)
	book, err := f.st.GetBookByForeignID(ctx, "ol:OL1W")
	if err != nil {
		t.Fatal(err)
	}
	book.HardcoverID = "7"
	if err := f.st.UpsertBook(ctx, book); err != nil {
		t.Fatal(err)
	}
	f.srv.Metadata = metadata.New(metadata.Config{EnableHardcover: true, HardcoverAPIKey: "k"},
		&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			body := `{"data":{"books":[{"id":7,"title":"Dune"}]}}`
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}, f.srv.Logger)

	f.call(user, "POST", "requests", `{"foreignId":"hc:7","mediaTypes":["ebook"]}`, http.StatusConflict)
	batch := `{"foreignIds":["hc:7"],"mediaTypes":["ebook"]}`
	if got := decodeBody[[]model.RequestDTO](t, f.call(user, "POST", "requests/batch", batch, http.StatusCreated)); len(got) != 0 {
		t.Errorf("batch = %+v", got)
	}
}

func TestBatchRequestsSkipAndKindle(t *testing.T) {
	f := newCoreFixture(t)
	_, user := f.user(1, model.PermRequest)

	f.call(user, "POST", "requests", `{"foreignId":"ol:OL1W","mediaTypes":["ebook"],"kindle":true}`, http.StatusCreated)
	body := `{"foreignIds":["ol:OL1W","ol:OL1W"],"mediaTypes":["ebook","audiobook"],"kindle":true}`
	created := decodeBody[[]model.RequestDTO](t, f.call(user, "POST", "requests/batch", body, http.StatusCreated))
	if len(created) != 1 || created[0].MediaType != model.MediaAudiobook || created[0].Kindle {
		t.Fatalf("batch = %+v", created)
	}
	if again := decodeBody[[]model.RequestDTO](t, f.call(user, "POST", "requests/batch", body, http.StatusCreated)); len(again) != 0 {
		t.Errorf("second batch = %+v", again)
	}

	requests, _, err := f.st.ListRequests(context.Background(), store.RequestFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range requests {
		if q.Kindle != (q.MediaType == model.MediaEbook) {
			t.Errorf("%s kindle = %v", q.MediaType, q.Kindle)
		}
	}
	if len(requests) != 2 {
		t.Errorf("%d requests", len(requests))
	}
}
