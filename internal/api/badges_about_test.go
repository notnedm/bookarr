package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestUpdateNewerVersion(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"0.3.0", "0.2.9", true},
		{"0.10.0", "0.9.0", true},
		{"0.3.0", "0.3.0", false},
		{"0.2.0", "0.3.0", false},
		{"0.3.0", "0.3.0-rc.1", true},
		{"0.3.0-rc.10", "0.3.0-rc.9", true},
		{"0.3.0", "0.3.0-4-g1a2b3c4-dirty", false}, // built after the tag
		{"0.3.1", "0.3.0-4-g1a2b3c4", true},
		{"0.3.0", "dev", false},
		{"0.3.0", "edge-1a2b3c4", false},
		{"nightly", "0.3.0", false},
	} {
		if got := newerVersion(c.latest, c.current); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.latest, c.current, got)
		}
	}
}

func TestUpdateCheckerCaches(t *testing.T) {
	calls, status := 0, http.StatusOK
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		body := `{"tag_name":"v0.4.0","body":"` + strings.Repeat("é", maxReleaseNotes) + `"}`
		return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	now := time.Now()
	c := newUpdateChecker(client, slog.New(slog.DiscardHandler), "0.3.0", true)
	c.now = func() time.Time { return now }

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // a gone caller must not poison the cache
	info := c.check(ctx)
	if !info.UpdateAvailable || info.Latest != "0.4.0" || len(info.ReleaseNotes) > maxReleaseNotes || info.Error != "" {
		t.Fatalf("first check: %+v", info)
	}
	now = now.Add(updateCacheTTL - time.Minute)
	c.check(context.Background())
	if calls != 1 {
		t.Fatalf("calls = %d within the TTL", calls)
	}
	now, status = now.Add(2*time.Minute), http.StatusForbidden
	if info = c.check(context.Background()); info.Error == "" || info.Latest != "0.4.0" {
		t.Fatalf("failed check: %+v", info)
	}
	now = now.Add(updateErrorTTL - time.Minute)
	c.check(context.Background())
	now, status = now.Add(2*time.Minute), http.StatusOK
	if info = c.check(context.Background()); info.Error != "" || calls != 3 {
		t.Fatalf("after the error TTL: calls %d, %+v", calls, info)
	}

	disabled := newUpdateChecker(client, c.logger, "0.3.0", false)
	if info = disabled.check(context.Background()); info.Enabled || info.UpdateAvailable || calls != 3 {
		t.Fatalf("disabled: calls %d, %+v", calls, info)
	}
}

func TestBadgesAndNeedsActionRequests(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	manager, admin := f.user(1, model.PermManageRequests|model.PermManageLibrary)
	_, plain := f.user(2, model.PermRequest)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	book := &store.Book{ForeignID: "ol:OL1W", Title: "Dune"}
	must(f.st.UpsertBook(ctx, book))
	media := &store.BookMedia{BookID: book.ID, MediaType: model.MediaEbook, Monitored: true, Status: store.MediaMissing}
	must(f.st.CreateMedia(ctx, media))

	old := time.Now().Add(-time.Hour)
	var ids []int64
	for i, status := range []model.RequestStatus{model.RequestFailed, model.RequestApproved, model.RequestPending, model.RequestPending} {
		q := &store.Request{BookID: book.ID, MediaType: model.MediaEbook, Status: status, RequestedBy: manager.ID, CreatedAt: old.Add(time.Duration(i) * time.Minute)}
		must(f.st.CreateRequest(ctx, q))
		ids = append(ids, q.ID)
	}
	list := func(filter string) []int64 {
		t.Helper()
		page := decodeBody[model.Page[model.RequestDTO]](t, f.call(admin, "GET", "requests?filter="+filter, "", http.StatusOK))
		out := make([]int64, len(page.Results))
		for i, q := range page.Results {
			out[i] = q.ID
		}
		return out
	}
	if got, want := list("needs-action"), []int64{ids[2], ids[3], ids[0]}; !slices.Equal(got, want) {
		t.Errorf("needs-action = %v, want pending then failed, oldest first: %v", got, want)
	}
	if got := list("other"); !slices.Equal(got, []int64{ids[1]}) {
		t.Errorf("other = %v", got)
	}

	// Two failed attempts count once; a blocked import is counted apart.
	var failed []int64
	for range 2 {
		d := &store.Download{MediaID: media.ID, Status: model.DownloadFailed}
		must(f.st.CreateDownload(ctx, d))
		failed = append(failed, d.ID)
	}
	must(f.st.CreateDownload(ctx, &store.Download{Status: model.DownloadImportBlocked}))

	badges := func(cookie *http.Cookie) badgesDTO {
		t.Helper()
		return decodeBody[badgesDTO](t, f.call(cookie, "GET", "badges", "", http.StatusOK))
	}
	got := badges(admin)
	if got.Requests.NeedsAction != 3 || got.Activity.ImportBlocked != 1 || got.Activity.Failed != 1 || got.Activity.NeedsAction != 2 {
		t.Errorf("manager badges = %+v", got)
	}
	if got := badges(plain); got != (badgesDTO{}) {
		t.Errorf("badges without permissions = %+v", got)
	}

	// Removing the failure does not bring the earlier attempt back.
	f.call(admin, "DELETE", "queue/"+strconv.FormatInt(failed[1], 10), "", http.StatusNoContent)
	if got := badges(admin); got.Activity.Failed != 0 {
		t.Errorf("failed after removal = %d", got.Activity.Failed)
	}
}

func TestAboutAndAPIKeyPermissions(t *testing.T) {
	const key = "0123456789abcdef"
	f := newCoreFixture(t)
	if err := f.st.SetAPIKey(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	_, admin := f.user(1, model.PermAdmin)
	_, settings := f.user(2, model.PermManageSettings)
	if body := f.call(admin, "GET", "settings/general", "", http.StatusOK).Body.String(); strings.Contains(body, key) {
		t.Errorf("general leaks the API key: %s", body)
	}
	got := decodeBody[map[string]string](t, f.call(admin, "GET", "settings/general/api-key", "", http.StatusOK))
	if got["apiKey"] != key {
		t.Errorf("api-key = %v", got)
	}
	f.call(settings, "GET", "settings/general/api-key", "", http.StatusForbidden)
	f.call(settings, "GET", "settings/about", "", http.StatusOK)
}
