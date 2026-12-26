package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/acquisition"
	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/config"
	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/jobs"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/plex"
	"github.com/notnedm/bookarr/internal/store"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fakeOpenLibrary serves one work, "Dune", without ever touching the network.
var fakeOpenLibrary = roundTrip(func(r *http.Request) (*http.Response, error) {
	status, body := http.StatusOK, `{"entries":[]}`
	switch r.URL.Path {
	case "/works/OL1W.json":
		body = `{"type":{"key":"/type/work"},"title":"Dune"}`
	case "/works/OL1W/editions.json":
	default:
		status = http.StatusNotFound
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
})

type coreFixture struct {
	t       *testing.T
	st      *store.Store
	srv     *Server
	handler http.Handler
	nextPin atomic.Int64 // id of the next PIN plex.tv hands out
}

// newCoreFixture runs the API against a fake plex.tv where the PIN id selects
// the account: id N is claimed by plex user N, whose token is "tN". Only
// account 3 can reach the server "m1"; PIN 99 is unclaimed.
func newCoreFixture(t *testing.T) *coreFixture {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	f := &coreFixture{t: t, st: st}

	plexTV := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account := strings.TrimPrefix(r.Header.Get("X-Plex-Token"), "t")
		switch {
		case r.URL.Path == "/api/v2/pins":
			io.WriteString(w, `{"id":`+strconv.FormatInt(f.nextPin.Load(), 10)+`,"code":"c"}`)
		case r.URL.Path == "/api/v2/pins/99":
			io.WriteString(w, `{"authToken":null}`)
		case strings.HasPrefix(r.URL.Path, "/api/v2/pins/"):
			io.WriteString(w, `{"authToken":"t`+strings.TrimPrefix(r.URL.Path, "/api/v2/pins/")+`"}`)
		case r.URL.Path == "/api/v2/user":
			io.WriteString(w, `{"id":`+account+`,"username":"user`+account+`"}`)
		case r.URL.Path == "/api/v2/resources" && account == "3":
			io.WriteString(w, `[{"name":"Home","clientIdentifier":"m1","provides":"server"}]`)
		case r.URL.Path == "/api/v2/resources":
			io.WriteString(w, `[]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(plexTV.Close)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hc := &http.Client{Transport: fakeOpenLibrary}
	meta := metadata.New(metadata.Config{EnableOpenLibrary: true}, hc, logger)
	lib := library.New(st, meta, logger)
	srv := New(Deps{
		Store: st, Logger: logger, HTTPClient: hc, Jobs: jobs.New(logger), Metadata: meta,
		Plex:    &plex.Client{ClientID: "test", BaseURL: plexTV.URL},
		Library: lib, Acquisition: acquisition.New(st, lib, hc, logger),
	})
	// No background searches: they would outlive the test.
	if err := st.SetAcquisition(context.Background(), store.Acquisition{MissingSearchHours: 12, QueuePollSeconds: 30}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close(time.Second) })
	f.srv, f.handler = srv, srv.Handler()
	return f
}

// call performs a request and checks its status.
func (f *coreFixture) call(cookie *http.Cookie, method, path, body string, want int) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != want {
		f.t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, want)
	}
	return w
}

func decodeBody[T any](t *testing.T, w *httptest.ResponseRecorder) (v T) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	return v
}

// pin starts a sign-in with PIN id and returns the cookie bound to it.
func (f *coreFixture) pin(id int) *http.Cookie {
	f.t.Helper()
	f.nextPin.Store(int64(id))
	for _, c := range f.call(nil, "POST", "auth/plex/pin", "", http.StatusOK).Result().Cookies() {
		if c.Name == pinCookie && c.HttpOnly && c.SameSite == http.SameSiteLaxMode {
			return c
		}
	}
	f.t.Fatal("no PIN cookie")
	return nil
}

// checkPin starts and completes a sign-in with PIN id.
func (f *coreFixture) checkPin(id, want int) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.call(f.pin(id), "POST", "auth/plex/pin/"+strconv.Itoa(id)+"/check", "", want)
}

func (f *coreFixture) login(plexID int) (model.UserDTO, *http.Cookie) {
	f.t.Helper()
	w := f.checkPin(plexID, http.StatusOK)
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SessionCookie {
			return decodeBody[model.UserDTO](f.t, w), c
		}
	}
	f.t.Fatal("no session cookie")
	return model.UserDTO{}, nil
}

// user creates a user with perms and returns a session for them.
func (f *coreFixture) user(plexID int64, perms model.Permission) (*store.User, *http.Cookie) {
	f.t.Helper()
	u := &store.User{PlexID: plexID, Permissions: perms}
	if err := f.st.CreateUser(context.Background(), u); err != nil {
		f.t.Fatal(err)
	}
	token, _, err := auth.NewSession(context.Background(), f.st, u.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return u, &http.Cookie{Name: auth.SessionCookie, Value: token}
}

func TestAPIKeyBeforeFirstSignIn(t *testing.T) {
	f := newCoreFixture(t)
	f.srv.Config.Auth = config.AuthConfig{Method: config.MethodLocal, Methods: []string{config.MethodLocal}}
	if err := f.st.SetAPIKey(context.Background(), "secret"); err != nil {
		t.Fatal(err)
	}
	call := func(key, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
		r.Header.Set("X-Api-Key", key)
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, want)
		}
		return w
	}

	call("wrong", "GET", "settings/indexers", "", http.StatusUnauthorized)
	call("secret", "GET", "settings/indexers", "", http.StatusOK)
	// Past authentication: the empty client is what gets rejected.
	call("secret", "POST", "settings/download-clients/test", `{}`, http.StatusBadRequest)
	call("secret", "POST", "requests", `{"foreignId":"ol:OL1W","mediaTypes":["ebook"]}`, http.StatusConflict)
	call("secret", "GET", "auth/me", "", http.StatusConflict)

	// The first user is the owner, whatever permissions were asked for.
	owner := decodeBody[model.UserDTO](t, call("secret", "POST", "users",
		`{"username":"first","password":"password123","permissions":0}`, http.StatusCreated))
	if !owner.IsOwner || owner.Permissions != model.PermAdmin {
		t.Errorf("first user = %+v, want the owner with PermAdmin", owner)
	}
	if got := decodeBody[model.UserDTO](t, call("secret", "GET", "auth/me", "", http.StatusOK)); got.ID != owner.ID {
		t.Errorf("api key acts as user %d, want the owner %d", got.ID, owner.ID)
	}
}

func TestPlexLogin(t *testing.T) {
	f := newCoreFixture(t)
	f.checkPin(99, http.StatusAccepted)

	owner, cookie := f.login(1)
	if !owner.IsOwner || owner.Permissions != model.PermAdmin || owner.Username != "user1" {
		t.Fatalf("owner = %+v", owner)
	}
	f.call(cookie, "GET", "auth/me", "", http.StatusOK)

	// Without a selected server nobody else gets in.
	f.checkPin(3, http.StatusForbidden)
	if err := f.st.SetPlex(context.Background(), store.Plex{MachineID: "m1"}); err != nil {
		t.Fatal(err)
	}
	f.checkPin(2, http.StatusForbidden)
	friend, _ := f.login(3)
	if friend.IsOwner || friend.Permissions != model.DefaultUserPermissions {
		t.Fatalf("friend = %+v", friend)
	}
	if again, _ := f.login(3); again.ID != friend.ID {
		t.Fatalf("second login made user %d, want %d", again.ID, friend.ID)
	}

	f.call(cookie, "POST", "auth/logout", "", http.StatusNoContent)
	f.call(cookie, "GET", "auth/me", "", http.StatusUnauthorized)
}

func TestPlexPinBoundToBrowser(t *testing.T) {
	f := newCoreFixture(t)
	other := f.pin(2)
	mine := f.pin(1)
	const check = "auth/plex/pin/1/check"
	f.call(nil, "POST", check, "", http.StatusForbidden)
	f.call(&http.Cookie{Name: pinCookie, Value: "wrong"}, "POST", check, "", http.StatusForbidden)
	f.call(other, "POST", check, "", http.StatusForbidden) // nonce of another PIN
	w := f.call(mine, "POST", check, "", http.StatusOK)
	cleared := false
	for _, c := range w.Result().Cookies() {
		cleared = cleared || (c.Name == pinCookie && c.MaxAge < 0)
	}
	if !cleared {
		t.Error("PIN cookie not cleared")
	}
	f.call(mine, "POST", check, "", http.StatusForbidden) // single use
}

func TestSettingsEscalation(t *testing.T) {
	ctx := context.Background()
	f := newCoreFixture(t)
	_, admin := f.user(1, model.PermAdmin)
	_, manager := f.user(2, model.PermManageSettings|model.PermRequest)
	if err := f.st.SetAPIKey(ctx, "k3y"); err != nil {
		t.Fatal(err)
	}

	if body := f.call(manager, "GET", "settings/general", "", http.StatusOK).Body.String(); strings.Contains(body, "apiKey") {
		t.Errorf("non-admin sees the API key: %s", body)
	}
	if body := f.call(admin, "GET", "settings/general", "", http.StatusOK).Body.String(); !strings.Contains(body, `"apiKey":"********"`) {
		t.Errorf("admin does not see the API key: %s", body)
	}
	f.call(manager, "POST", "settings/general/regenerate-api-key", "", http.StatusForbidden)
	if key, err := f.st.APIKey(ctx); err != nil || key != "k3y" {
		t.Fatalf("key = %q, %v", key, err)
	}

	f.call(manager, "PUT", "settings/general", `{"defaultPermissions":1}`, http.StatusForbidden)   // admin
	f.call(manager, "PUT", "settings/general", `{"defaultPermissions":208}`, http.StatusForbidden) // manage library
	// The stored default (request|download) may be sent back although the
	// manager lacks download.
	f.call(manager, "PUT", "settings/general", `{"appTitle":"x","defaultPermissions":80}`, http.StatusOK)
	f.call(admin, "PUT", "settings/general", `{"defaultPermissions":1}`, http.StatusOK)
}

func TestAbandonedRequestStopsAcquisition(t *testing.T) {
	ctx := context.Background()
	f := newCoreFixture(t)
	_, admin := f.user(1, model.PermAdmin)

	for i, method := range []string{"decline", "delete"} {
		book := store.Book{ForeignID: "ol:" + method, Title: method}
		if err := f.st.UpsertBook(ctx, &book); err != nil {
			t.Fatal(err)
		}
		media := store.BookMedia{BookID: book.ID, MediaType: model.MediaEbook, Status: store.MediaDownloading, Monitored: true}
		if err := f.st.CreateMedia(ctx, &media); err != nil {
			t.Fatal(err)
		}
		q := store.Request{BookID: book.ID, MediaType: model.MediaEbook, Status: model.RequestApproved, RequestedBy: 1}
		if err := f.st.CreateRequest(ctx, &q); err != nil {
			t.Fatal(err)
		}
		download := store.Download{MediaID: media.ID, Status: model.DownloadDownloading}
		if err := f.st.CreateDownload(ctx, &download); err != nil {
			t.Fatal(err)
		}

		path := "requests/" + strconv.FormatInt(q.ID, 10)
		if i == 0 {
			f.call(admin, "POST", path+"/decline", "", http.StatusOK)
		} else {
			f.call(admin, "DELETE", path, "", http.StatusNoContent)
		}
		m, err := f.st.GetMedia(ctx, media.ID)
		if err != nil || m.Monitored || m.Status != store.MediaMissing {
			t.Errorf("%s: media = %+v, %v", method, m, err)
		}
		if _, err := f.st.GetDownload(ctx, download.ID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: download still there: %v", method, err)
		}
	}
}

func TestCloseCancelsBackgroundWork(t *testing.T) {
	f := newCoreFixture(t)
	var cancelled atomic.Bool
	f.srv.runBackground(time.Hour, func(ctx context.Context) {
		<-ctx.Done()
		cancelled.Store(true)
	})
	f.srv.Close(5 * time.Second)
	if !cancelled.Load() {
		t.Fatal("Close returned before the background work did")
	}
}

func TestConvertRefusedForKindleCompatibleBook(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	_, downloader := f.user(1, model.PermDownload)
	book := store.Book{ForeignID: "ol:1", Title: "Book"}
	if err := f.st.UpsertBook(ctx, &book); err != nil {
		t.Fatal(err)
	}
	media := store.BookMedia{BookID: book.ID, MediaType: model.MediaEbook, Status: store.MediaAvailable}
	if err := f.st.CreateMedia(ctx, &media); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"epub", "mobi"} {
		file := store.MediaFile{MediaID: media.ID, Path: "/lib/book." + format, Size: 1, Format: format}
		if err := f.st.UpsertFile(ctx, &file); err != nil {
			t.Fatal(err)
		}
	}
	path := "library/" + strconv.FormatInt(book.ID, 10) + "/media/"
	f.call(downloader, "POST", path+"ebook/convert", "", http.StatusConflict)
	f.call(downloader, "POST", path+"audiobook/convert", "", http.StatusBadRequest)
}

func TestRequestLifecycle(t *testing.T) {
	f := newCoreFixture(t)
	_, admin := f.user(1, model.PermAdmin)
	_, alice := f.user(2, model.DefaultUserPermissions)
	_, bob := f.user(3, model.DefaultUserPermissions)

	create := func(c *http.Cookie, types string, want int) *httptest.ResponseRecorder {
		t.Helper()
		return f.call(c, "POST", "requests", `{"foreignId":"ol:OL1W","mediaTypes":[`+types+`]}`, want)
	}
	pending := decodeBody[[]model.RequestDTO](t, create(alice, `"ebook"`, http.StatusCreated))
	if len(pending) != 1 || pending[0].Status != model.RequestPending || pending[0].Book.Title != "Dune" ||
		pending[0].Book.Media[model.MediaEbook].Status != model.StatusPending {
		t.Fatalf("user request = %+v", pending)
	}
	create(bob, `"ebook"`, http.StatusConflict)
	// A conflicting type must not leave the other one half-created.
	create(admin, `"audiobook","ebook"`, http.StatusConflict)

	approved := decodeBody[[]model.RequestDTO](t, create(admin, `"audiobook"`, http.StatusCreated))
	if len(approved) != 1 || approved[0].Status != model.RequestApproved || approved[0].ModifiedBy == nil {
		t.Fatalf("admin request = %+v", approved)
	}
	if m := approved[0].Book.Media[model.MediaAudiobook]; !m.Monitored || m.Status != model.StatusProcessing {
		t.Fatalf("approved media = %+v", m)
	}

	id := strconv.FormatInt(pending[0].ID, 10)
	if page := decodeBody[model.Page[model.RequestDTO]](t, f.call(bob, "GET", "requests", "", http.StatusOK)); page.Total != 0 {
		t.Fatalf("bob sees %d requests of others", page.Total)
	}
	f.call(bob, "DELETE", "requests/"+id, "", http.StatusForbidden)
	f.call(alice, "POST", "requests/"+id+"/approve", "", http.StatusForbidden)

	declined := decodeBody[model.RequestDTO](t, f.call(admin, "POST", "requests/"+id+"/decline", `{"reason":"no"}`, http.StatusOK))
	if declined.Status != model.RequestDeclined || declined.Note != "no" {
		t.Fatalf("declined = %+v", declined)
	}
	f.call(alice, "DELETE", "requests/"+id, "", http.StatusForbidden) // no longer pending
	f.call(admin, "DELETE", "requests/"+id, "", http.StatusNoContent)
}

func TestSettingsSecretsStayMasked(t *testing.T) {
	ctx := context.Background()
	f := newCoreFixture(t)
	_, admin := f.user(1, model.PermAdmin)

	created := decodeBody[indexerDTO](t, f.call(admin, "POST", "settings/indexers",
		`{"name":"p","kind":"prowlarr","baseUrl":"http://p","apiKey":"s3cret"}`, http.StatusCreated))
	if created.APIKey != secretMask {
		t.Fatalf("apiKey = %q", created.APIKey)
	}
	path := "settings/indexers/" + strconv.FormatInt(created.ID, 10)
	f.call(admin, "PUT", path, `{"name":"renamed","apiKey":"********"}`, http.StatusOK)
	idx, err := f.st.GetIndexer(ctx, created.ID)
	if err != nil || idx.APIKey != "s3cret" || idx.Name != "renamed" || idx.BaseURL != "http://p" {
		t.Fatalf("indexer = %+v, %v", idx, err)
	}

	client := decodeBody[clientDTO](t, f.call(admin, "POST", "settings/download-clients",
		`{"name":"t","kind":"transmission","host":"localhost","port":9091,"password":"pw"}`, http.StatusCreated))
	if client.Password != secretMask || client.Label != "bookarr" {
		t.Fatalf("client = %+v", client)
	}
	f.call(admin, "PUT", "settings/download-clients/"+strconv.FormatInt(client.ID, 10), `{"password":"********","port":9092}`, http.StatusOK)
	if c, err := f.st.GetDownloadClient(ctx, client.ID); err != nil || c.Password != "pw" || c.Port != 9092 {
		t.Fatalf("client = %+v, %v", c, err)
	}

	f.call(admin, "POST", "settings/download-clients", `{"name":"s","kind":"sabnzbd","host":"sab","port":8080}`,
		http.StatusBadRequest) // no API key
	sab := decodeBody[clientDTO](t, f.call(admin, "POST", "settings/download-clients",
		`{"name":"s","kind":"sabnzbd","host":"sab","port":8080,"apiKey":"nzbkey"}`, http.StatusCreated))
	if sab.APIKey != secretMask {
		t.Fatalf("client = %+v", sab)
	}
	sabID := strconv.FormatInt(sab.ID, 10)
	f.call(admin, "PUT", "settings/download-clients/"+sabID, `{"apiKey":"********","port":8081}`, http.StatusOK)
	if c, err := f.st.GetDownloadClient(ctx, sab.ID); err != nil || c.APIKey != "nzbkey" || c.Port != 8081 {
		t.Fatalf("client = %+v, %v", c, err)
	}
	// Testing a saved client uses the stored key behind the mask.
	var sentKey string
	f.srv.HTTPClient = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		sentKey = r.FormValue("apikey")
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: r,
			Body: io.NopCloser(strings.NewReader(`{"status":false,"error":"API Key Incorrect"}`))}, nil
	})}
	f.call(admin, "POST", "settings/download-clients/test",
		`{"id":`+sabID+`,"name":"s","kind":"sabnzbd","host":"sab","port":8081,"apiKey":"********"}`, http.StatusBadRequest)
	if sentKey != "nzbkey" {
		t.Fatalf("test sent apikey %q", sentKey)
	}

	f.call(admin, "PUT", "settings/metadata", `{"googleBooksApiKey":"gk"}`, http.StatusOK)
	f.call(admin, "PUT", "settings/metadata", `{"googleBooksApiKey":"********"}`, http.StatusOK)
	if m, err := f.st.Metadata(ctx); err != nil || m.GoogleBooksAPIKey != "gk" {
		t.Fatalf("metadata = %+v, %v", m, err)
	}
}

func TestPermissionBoundaries(t *testing.T) {
	f := newCoreFixture(t)
	owner, admin := f.user(1, model.PermAdmin)
	_, manager := f.user(2, model.PermManageUsers|model.PermRequest)
	plain, user := f.user(3, model.PermRequest)

	f.call(nil, "GET", "search?q=x", "", http.StatusUnauthorized)
	f.call(user, "GET", "users", "", http.StatusForbidden)
	f.call(user, "GET", "settings/general", "", http.StatusForbidden)
	f.call(manager, "GET", "settings/jobs", "", http.StatusForbidden)

	plainPath := "users/" + strconv.FormatInt(plain.ID, 10)
	f.call(manager, "PUT", plainPath, `{"permissions":1}`, http.StatusForbidden) // admin
	f.call(manager, "PUT", plainPath, `{"permissions":2}`, http.StatusForbidden) // not held
	f.call(manager, "PUT", plainPath, `{"permissions":20}`, http.StatusOK)
	ownerPath := "users/" + strconv.FormatInt(owner.ID, 10)
	f.call(admin, "PUT", ownerPath, `{"permissions":16}`, http.StatusForbidden)
	f.call(manager, "DELETE", ownerPath, "", http.StatusForbidden)

	f.call(admin, "POST", "users/import-from-plex", "", http.StatusBadRequest) // no server selected
	f.call(admin, "POST", "settings/jobs/nope/run", "", http.StatusNotFound)
}

func TestEnvManagedSettings(t *testing.T) {
	f := newCoreFixture(t)
	_, admin := f.user(1, model.PermAdmin)
	if err := f.st.SetEnv(map[string]map[string]string{
		"general":  {"appTitle": "Env"},
		"metadata": {"hardcoverApiKey": "envkey"},
	}); err != nil {
		t.Fatal(err)
	}
	f.st.SetEnvAPIKey(strings.Repeat("k", 32))

	body := f.call(admin, "PUT", "settings/general", `{"appTitle":"mine","applicationUrl":"http://b"}`, http.StatusOK).Body.String()
	for _, want := range []string{`"appTitle":"Env"`, `"envManaged":["appTitle"]`, `"apiKeyEnvManaged":true`, `"applicationUrl":"http://b"`} {
		if !strings.Contains(body, want) {
			t.Errorf("general lacks %s: %s", want, body)
		}
	}
	f.call(admin, "POST", "settings/general/regenerate-api-key", "", http.StatusConflict)

	body = f.call(admin, "GET", "settings/metadata", "", http.StatusOK).Body.String()
	if !strings.Contains(body, `"envManaged":["hardcoverApiKey"]`) || strings.Contains(body, "envkey") {
		t.Errorf("metadata = %s", body)
	}
	if body := f.call(admin, "GET", "settings/acquisition", "", http.StatusOK).Body.String(); !strings.Contains(body, `"envManaged":[]`) {
		t.Errorf("acquisition = %s", body)
	}
}

func TestManagedRowsAreReadOnly(t *testing.T) {
	ctx := context.Background()
	f := newCoreFixture(t)
	_, admin := f.user(1, model.PermAdmin)

	idx := store.Indexer{Name: "x (Prowlarr)", Kind: "torznab", BaseURL: "http://prowlarr:9696/1/", APIKey: "key",
		Categories: []int{7000, 7020}, Enabled: true, Priority: 25, ManagedBy: "prowlarr", ProwlarrID: 1}
	if err := f.st.CreateIndexer(ctx, &idx); err != nil {
		t.Fatal(err)
	}
	path := "settings/indexers/" + strconv.FormatInt(idx.ID, 10)
	f.call(admin, "PUT", path, `{"name":"other"}`, http.StatusConflict)
	f.call(admin, "PUT", path, `{"categories":[3030]}`, http.StatusConflict)
	f.call(admin, "DELETE", path, "", http.StatusConflict)
	f.call(admin, "PUT", path, `{"apiKey":"********","enabled":false,"priority":3}`, http.StatusOK)
	if got, err := f.st.GetIndexer(ctx, idx.ID); err != nil || got.Enabled || got.Priority != 3 || got.APIKey != "key" ||
		got.ManagedBy != "prowlarr" || got.ProwlarrID != 1 {
		t.Fatalf("indexer = %+v, %v", got, err)
	}

	client := store.DownloadClient{Name: "t", Kind: "transmission", Host: "transmission", Port: 9091, Password: "pw",
		APIKey: "key", Enabled: true, ManagedBy: "env", EnvKey: "TRANSMISSION"}
	if err := f.st.CreateDownloadClient(ctx, &client); err != nil {
		t.Fatal(err)
	}
	path = "settings/download-clients/" + strconv.FormatInt(client.ID, 10)
	f.call(admin, "PUT", path, `{"port":1}`, http.StatusConflict)
	f.call(admin, "PUT", path, `{"password":"new"}`, http.StatusConflict)
	f.call(admin, "PUT", path, `{"apiKey":"new"}`, http.StatusConflict)
	f.call(admin, "DELETE", path, "", http.StatusConflict)
	f.call(admin, "PUT", path, `{"password":"********","apiKey":"********","enabled":false}`, http.StatusOK)
	if got, err := f.st.GetDownloadClient(ctx, client.ID); err != nil || got.Enabled || got.Password != "pw" || got.APIKey != "key" || got.ManagedBy != "env" ||
		got.EnvKey != "TRANSMISSION" {
		t.Fatalf("client = %+v, %v", got, err)
	}

	folder := store.RootFolder{Path: "/data/media/ebooks", MediaType: model.MediaEbook, ManagedBy: "env"}
	if err := f.st.CreateRootFolder(ctx, &folder); err != nil {
		t.Fatal(err)
	}
	f.call(admin, "DELETE", "settings/root-folders/"+strconv.FormatInt(folder.ID, 10), "", http.StatusConflict)
}
