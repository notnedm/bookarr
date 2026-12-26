package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestMiddlewareAndPermissions(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := store.New(conn)

	if err := st.SetAPIKey(ctx, "secret"); err != nil {
		t.Fatal(err)
	}
	var got *store.User
	probe := Middleware(st)(RequireUser(func(_ http.ResponseWriter, r *http.Request) { got, _ = UserFrom(r.Context()) }))
	actAs := func() *store.User {
		got = nil
		probe.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/?apikey=secret", nil))
		return got
	}
	if u := actAs(); u == nil || !IsSystem(u) || u.Permissions != model.PermAdmin {
		t.Fatalf("api key without an owner acts as %+v", u)
	}

	owner := store.User{PlexID: 1, Permissions: model.PermAdmin}
	member := store.User{PlexID: 2, Permissions: model.DefaultUserPermissions}
	for _, u := range []*store.User{&owner, &member} {
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	if u := actAs(); u == nil || u.ID != owner.ID {
		t.Fatalf("api key with an owner acts as %+v", u)
	}
	token, expires, err := NewSession(ctx, st, member.ID)
	if err != nil {
		t.Fatal(err)
	}

	h := Middleware(st)(Require(model.PermManageSettings, func(w http.ResponseWriter, _ *http.Request) {}))
	download := Middleware(st)(Require(model.PermDownload, func(w http.ResponseWriter, _ *http.Request) {}))
	cookie := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: v}) }
	}
	status := func(h http.Handler, url string, with func(*http.Request)) int {
		r := httptest.NewRequest("GET", url, nil)
		if with != nil {
			with(r)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}

	for name, tc := range map[string]struct {
		h    http.Handler
		url  string
		with func(*http.Request)
		want int
	}{
		"anonymous":            {h, "/", nil, 401},
		"member lacks perm":    {h, "/", cookie(token), 403},
		"member has perm":      {download, "/", cookie(token), 200},
		"forged cookie":        {download, "/", cookie("nope"), 401},
		"api key header":       {h, "/", func(r *http.Request) { r.Header.Set("X-Api-Key", "secret") }, 200},
		"api key query":        {h, "/?apikey=secret", nil, 200},
		"wrong api key":        {h, "/?apikey=wrong", nil, 401},
		"stored hash as token": {download, "/", cookie(hashToken(token)), 401},
	} {
		if got := status(tc.h, tc.url, tc.with); got != tc.want {
			t.Errorf("%s: status %d, want %d", name, got, tc.want)
		}
	}

	if err := DeleteSession(ctx, st, token); err != nil {
		t.Fatal(err)
	}
	if got := status(download, "/", cookie(token)); got != 401 {
		t.Errorf("after logout: status %d", got)
	}

	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	SetCookie(w, r, token, expires)
	if c := w.Result().Cookies()[0]; !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie = %+v", c)
	}
}
