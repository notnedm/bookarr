package api

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
)

func TestDiscoverComicsAndSeries(t *testing.T) {
	f := newCoreFixture(t)
	f.srv.Metadata = metadata.New(metadata.Config{EnableOpenLibrary: true}, &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		status, body := http.StatusOK, ""
		switch q := r.URL.Query().Get("q"); {
		case r.URL.Path == "/search.json" && strings.Contains(q, `publisher:"DC Comics"`):
			body = `{"docs":[{"key":"/works/OL5W","title":"Watchmen","language":["eng"]}]}`
		case r.URL.Path == "/authors/OL21594A.json":
			body = `{"name":"Jane Austen"}`
		case r.URL.Path == "/search.json" && q == "author_key:OL21594A":
			body = `{"docs":[{"key":"/works/OL6W","title":"Emma","language":["eng"]},{"key":"/works/OL7W","title":"Persuasion","language":["eng"]}]}`
		case r.URL.Path == "/search.json":
			body = `{"docs":[]}`
		default:
			status = http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}, nil)
	_, user := f.user(1, model.DefaultUserPermissions)

	f.call(nil, "GET", "discover/comics?tab=dc", "", http.StatusUnauthorized)
	f.call(nil, "GET", "discover/series", "", http.StatusUnauthorized)
	f.call(user, "GET", "discover/comics?tab=westerns", "", http.StatusNotFound)

	page := decodeBody[model.Page[model.BookDTO]](t, f.call(user, "GET", "discover/comics?tab=dc", "", http.StatusOK))
	if len(page.Results) != 1 || page.Results[0].ForeignID != "ol:OL5W" || page.Total <= len(page.Results) {
		t.Fatalf("comics = %+v", page)
	}
	if m := page.Results[0].Media[model.MediaEbook]; m == nil || m.Status != model.StatusUnknown {
		t.Errorf("media state = %+v", m)
	}

	// Only the author resolves; every series lookup finds nothing and is skipped.
	series := decodeBody[struct{ Results []metadata.Curated }](t, f.call(user, "GET", "discover/series", "", http.StatusOK))
	if len(series.Results) != 1 || series.Results[0].ForeignID != "ol:OL21594A" || series.Results[0].BookCount != 2 {
		t.Fatalf("series = %+v", series.Results)
	}
}
