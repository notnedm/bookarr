package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/prowlarrsync"
	"github.com/notnedm/bookarr/internal/store"
)

func TestProwlarrSettings(t *testing.T) {
	f := newCoreFixture(t)
	f.srv.Prowlarr = prowlarrsync.New(f.st, http.DefaultClient, slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, admin := f.user(1, model.PermAdmin)
	_, plain := f.user(2, model.DefaultUserPermissions)

	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/system/status":
			io.WriteString(w, `{"version":"1.2.3"}`)
		case "/api/v1/indexer", "/api/v1/tag":
			b, err := os.ReadFile("../prowlarrsync/testdata/" + map[string]string{
				"/api/v1/indexer": "indexers.json", "/api/v1/tag": "tags.json"}[r.URL.Path])
			if err != nil {
				t.Error(err)
			}
			w.Write(b)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(prowlarr.Close)

	for _, route := range [][2]string{
		{"GET", "settings/prowlarr"}, {"PUT", "settings/prowlarr"}, {"POST", "settings/prowlarr/test"},
		{"GET", "settings/prowlarr/indexers"}, {"POST", "settings/prowlarr/sync"},
	} {
		f.call(plain, route[0], route[1], "{}", http.StatusForbidden)
	}

	f.call(admin, "GET", "settings/prowlarr/indexers", "", http.StatusBadRequest) // unconfigured
	f.call(admin, "PUT", "settings/prowlarr", `{"url":"ftp://x"}`, http.StatusBadRequest)
	f.call(admin, "PUT", "settings/prowlarr", `{"syncIntervalMinutes":4}`, http.StatusBadRequest)

	// syncEnabled is off so that no background sync races the assertions.
	f.call(admin, "PUT", "settings/prowlarr",
		`{"url":"`+prowlarr.URL+`/","apiKey":"key","syncEnabled":false,"syncIntervalMinutes":30}`, http.StatusOK)
	got := decodeBody[prowlarrDTO](t, f.call(admin, "GET", "settings/prowlarr", "", http.StatusOK))
	if got.APIKey != secretMask || got.URL != prowlarr.URL || got.SyncIntervalMinutes != 30 || got.EnvManaged == nil {
		t.Fatalf("settings = %+v", got)
	}
	f.call(admin, "PUT", "settings/prowlarr", `{"apiKey":"********","tags":[" books ",""]}`, http.StatusOK)
	stored, err := f.st.Prowlarr(context.Background())
	if err != nil || stored.APIKey != "key" || len(stored.Tags) != 1 || stored.Tags[0] != "books" {
		t.Fatalf("stored = %+v, %v", stored, err)
	}

	test := `{"url":"` + prowlarr.URL + `","apiKey":"********"}`
	if v := decodeBody[map[string]string](t, f.call(admin, "POST", "settings/prowlarr/test", test, http.StatusOK)); v["version"] != "1.2.3" {
		t.Fatalf("test = %v", v)
	}
	f.call(admin, "POST", "settings/prowlarr/test", `{"url":"`+prowlarr.URL+`","apiKey":"no"}`, http.StatusBadRequest)

	res := decodeBody[prowlarrsync.Result](t, f.call(admin, "POST", "settings/prowlarr/sync", "", http.StatusOK))
	if res != (prowlarrsync.Result{Added: 1, Skipped: 3}) {
		t.Fatalf("sync = %+v", res)
	}
	remote := decodeBody[[]prowlarrsync.RemoteIndexer](t, f.call(admin, "GET", "settings/prowlarr/indexers", "", http.StatusOK))
	if len(remote) != 4 || remote[0].BookarrIndexerID == 0 {
		t.Fatalf("indexers = %+v", remote)
	}

	if err := f.st.SetProwlarr(context.Background(), store.Prowlarr{URL: prowlarr.URL, APIKey: "no"}); err != nil {
		t.Fatal(err)
	}
	f.call(admin, "POST", "settings/prowlarr/sync", "", http.StatusBadGateway)
}
