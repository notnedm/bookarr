package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestRequestUpdatesReachOnlyTheRequester(t *testing.T) {
	f := newCoreFixture(t)
	f.srv.Events = events.New()
	requester, user := f.user(1, model.PermRequest)
	_, manager := f.user(2, model.PermManageRequests|model.PermManageLibrary)
	created := decodeBody[[]model.RequestDTO](t,
		f.call(user, "POST", "requests", `{"foreignId":"ol:OL1W","mediaTypes":["ebook"]}`, http.StatusCreated))

	own, cancelOwn := f.srv.Events.Subscribe(requester.ID, requester.Permissions)
	defer cancelOwn()
	others, cancelOthers := f.srv.Events.Subscribe(requester.ID+1, model.PermManageRequests|model.PermManageLibrary)
	defer cancelOthers()
	f.call(manager, "POST", "requests/"+strconv.FormatInt(created[0].ID, 10)+"/decline", `{"reason":"no"}`, http.StatusOK)

	updated := false
	for len(own) > 0 {
		updated = updated || (<-own).Type == "request.updated"
	}
	if !updated || len(others) != 0 {
		t.Errorf("requester updated = %v, events to others = %d", updated, len(others))
	}
}

func TestOmnibusRequestsRefused(t *testing.T) {
	f := newCoreFixture(t)
	_, user := f.user(1, model.PermRequest)
	volume := func(id, title string) string {
		return `{"id":"` + id + `","volumeInfo":{"title":"` + title + `","authors":["Ann Writer"],"language":"en"}}`
	}
	f.srv.Metadata = metadata.New(metadata.Config{EnableGoogleBooks: true},
		&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			body := `{"items":[` + volume("va", "Dawn") + `,` + volume("vb", "Noon") + `]}`
			switch {
			case strings.HasSuffix(r.URL.Path, "/volumes/box"):
				body = volume("box", "Dawn / Noon")
			case strings.HasSuffix(r.URL.Path, "/volumes/va"):
				body = volume("va", "Dawn")
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}, f.srv.Logger)

	w := f.call(user, "POST", "requests", `{"foreignId":"gb:box","mediaTypes":["ebook"]}`, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "omnibus edition") {
		t.Errorf("error = %s", w.Body)
	}
	created := decodeBody[[]model.RequestDTO](t, f.call(user, "POST", "requests/batch",
		`{"foreignIds":["gb:box","gb:va"],"mediaTypes":["ebook"]}`, http.StatusCreated))
	if len(created) != 1 || created[0].Book.ForeignID != "gb:va" {
		t.Errorf("batch = %+v", created)
	}
	if _, err := f.st.GetBookByForeignID(context.Background(), "gb:box"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the omnibus was added to the library: %v", err)
	}
}

func TestAbandonPackMedia(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	media := func(id, title string) *store.BookMedia {
		bookID, err := f.srv.Library.AddBook(ctx, &model.Work{ForeignID: id, Title: title},
			[]model.MediaType{model.MediaEbook}, true)
		check(err)
		m, err := f.st.GetBookMedia(ctx, bookID, model.MediaEbook)
		check(err)
		check(f.st.SetMediaStatus(ctx, m.ID, store.MediaDownloading))
		return m
	}
	first, second := media("ol:OL1W", "One"), media("ol:OL2W", "Two")
	d := store.Download{MediaID: first.ID, ReleaseTitle: "Pack"}
	check(f.st.CreateDownload(ctx, &d))
	check(f.st.SetDownloadMedia(ctx, d.ID, []int64{first.ID, second.ID}))

	// The other book is still wanted: the pack stays, re-pointed to it.
	check(f.srv.abandonMedia(ctx, first.BookID, model.MediaEbook))
	kept, err := f.st.GetDownload(ctx, d.ID)
	check(err)
	covered, err := f.st.DownloadMedia(ctx, []store.Download{*kept})
	check(err)
	if kept.MediaID != second.ID || !slices.Equal(covered[d.ID], []int64{second.ID}) {
		t.Fatalf("download = media %d covering %v", kept.MediaID, covered[d.ID])
	}
	m, err := f.st.GetMedia(ctx, first.ID)
	check(err)
	if m.Monitored || m.Status != store.MediaMissing {
		t.Errorf("abandoned media = %+v", m)
	}

	// Nothing else is wanted: the download goes.
	check(f.srv.abandonMedia(ctx, second.BookID, model.MediaEbook))
	if _, err := f.st.GetDownload(ctx, d.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("download still there: %v", err)
	}
}
