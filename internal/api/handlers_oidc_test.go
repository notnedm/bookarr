package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/config"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/oidc/oidctest"
	"github.com/notnedm/bookarr/internal/store"
)

func newOIDCFixture(t *testing.T, change func(*config.OIDCConfig)) (*coreFixture, *oidctest.IdP) {
	t.Helper()
	f, idp := newCoreFixture(t), oidctest.New(t)
	cfg := config.OIDCConfig{Issuer: idp.URL, ClientID: oidctest.ClientID, ClientSecret: oidctest.ClientSecret, AutoCreateUsers: true}
	if change != nil {
		change(&cfg)
	}
	f.srv.Config.URLBase = "/books"
	f.srv.Config.Auth = config.AuthConfig{Method: config.MethodOIDC, Methods: []string{config.MethodOIDC}}
	f.srv.Config.OIDC = cfg
	f.srv.HTTPClient = http.DefaultClient
	f.handler = f.srv.Handler()
	return f, idp
}

func (f *coreFixture) get(path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest("GET", "/books/api/v1/auth/oidc/"+path, nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != http.StatusFound {
		f.t.Fatalf("GET %s = %d %s, want a redirect", path, w.Code, w.Body)
	}
	return w
}

func cookieNamed(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// startOIDC begins a login and approves it, returning the callback query and
// the browser's cookie.
func (f *coreFixture) startOIDC(idp *oidctest.IdP, next string) (string, *http.Cookie) {
	f.t.Helper()
	w := f.get("login?next="+url.QueryEscape(next), nil)
	cookie := cookieNamed(w, oidcCookie)
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		f.t.Fatalf("login cookie = %+v", cookie)
	}
	target, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		f.t.Fatal(err)
	}
	if got, want := target.Query().Get("redirect_uri"), "http://example.com/books/api/v1/auth/oidc/callback"; got != want {
		f.t.Fatalf("redirect_uri = %q, want %q", got, want)
	}
	code, state := idp.Authorize(target.String())
	return "callback?" + url.Values{"code": {code}, "state": {state}}.Encode(), cookie
}

// signInOIDC runs a whole login and returns where it ended and the session.
func (f *coreFixture) signInOIDC(idp *oidctest.IdP, next string) (string, *http.Cookie) {
	f.t.Helper()
	callback, cookie := f.startOIDC(idp, next)
	w := f.get(callback, cookie)
	if c := cookieNamed(w, oidcCookie); c == nil || c.MaxAge >= 0 {
		f.t.Fatal("login cookie not cleared")
	}
	return w.Header().Get("Location"), cookieNamed(w, auth.SessionCookie)
}

func oidcError(msg string) string { return "/books/login?error=" + url.QueryEscape(msg) }

func (f *coreFixture) oidcUser(idp *oidctest.IdP, sub string) *store.User {
	f.t.Helper()
	u, err := f.st.GetUserByOIDCSubject(context.Background(), idp.URL+"|"+sub)
	if err != nil {
		f.t.Fatal(err)
	}
	return u
}

func TestOIDCSignIn(t *testing.T) {
	f, idp := newOIDCFixture(t, func(c *config.OIDCConfig) { c.AdminGroups = []string{"admins"} })

	location, session := f.signInOIDC(idp, "/library?q=a")
	if location != "/books/library?q=a" || session == nil {
		t.Fatalf("location %q, session %v", location, session)
	}
	owner := f.oidcUser(idp, "alice")
	if owner.AuthProvider != store.ProviderOIDC || owner.Permissions != model.PermAdmin || owner.Username != "alice" {
		t.Fatalf("owner = %+v", owner)
	}

	idp.Claims = map[string]any{"sub": "bob", "preferred_username": "bob"}
	f.signInOIDC(idp, "/")
	if bob := f.oidcUser(idp, "bob"); bob.Permissions != model.DefaultUserPermissions {
		t.Fatalf("bob = %+v", bob)
	}

	// Admin groups grant on every login and are never taken away; the profile
	// follows the provider.
	for _, groups := range [][]string{{"admins"}, {}} {
		idp.Claims = map[string]any{"sub": "bob", "preferred_username": "robert", "groups": groups}
		f.signInOIDC(idp, "/")
		if bob := f.oidcUser(idp, "bob"); !bob.Permissions.Has(model.PermAdmin) || bob.Username != "robert" {
			t.Fatalf("groups %v: bob = %+v", groups, bob)
		}
	}
	if n, err := f.st.CountUsers(context.Background()); err != nil || n != 2 {
		t.Fatalf("users = %d, %v", n, err)
	}
}

func TestOIDCNextSanitised(t *testing.T) {
	f, idp := newOIDCFixture(t, nil)
	for _, next := range []string{"//evil.example", "https://evil.example", `/\evil.example`, "/\t/evil.example", ""} {
		if location, _ := f.signInOIDC(idp, next); location != "/books/" {
			t.Errorf("next %q led to %q", next, location)
		}
	}
}

func TestOIDCRejections(t *testing.T) {
	f, idp := newOIDCFixture(t, func(c *config.OIDCConfig) { c.AllowedGroups = []string{"readers"} })

	idp.Claims = map[string]any{"sub": "carol", "groups": "readers"}
	callback, cookie := f.startOIDC(idp, "/")
	for _, c := range []*http.Cookie{nil, {Name: oidcCookie, Value: "other"}} {
		w := f.get(callback, c)
		if w.Header().Get("Location") != oidcError(oidcExpired) || cookieNamed(w, auth.SessionCookie) != nil {
			t.Fatalf("cookie %v: location %q", c, w.Header().Get("Location"))
		}
	}

	// Those attempts did not use up the state of the browser that owns it.
	if cookieNamed(f.get(callback, cookie), auth.SessionCookie) == nil {
		t.Fatal("no session for the browser that started the login")
	}

	idp.Claims = map[string]any{"groups": []string{"others"}}
	if location, session := f.signInOIDC(idp, "/"); location != oidcError(oidcNotAllowed) || session != nil {
		t.Fatalf("group denial: %q %v", location, session)
	}
	idp.Claims = map[string]any{"groups": "readers", "nonce": "forged"}
	if location, session := f.signInOIDC(idp, "/"); location != oidcError(oidcFailed) || session != nil {
		t.Fatalf("bad token: %q %v", location, session)
	}
	if n, err := f.st.CountUsers(context.Background()); err != nil || n != 1 {
		t.Fatalf("users = %d, %v", n, err)
	}
}

func TestOIDCLinkByEmail(t *testing.T) {
	ctx := context.Background()
	f, idp := newOIDCFixture(t, func(c *config.OIDCConfig) { c.AutoCreateUsers, c.LinkByEmail = false, true })
	local := store.User{AuthProvider: store.ProviderLocal, Username: "al", Email: "Alice@example.com", Permissions: model.PermAdmin}
	if err := f.st.CreateUser(ctx, &local); err != nil {
		t.Fatal(err)
	}

	idp.Claims = map[string]any{"email_verified": false}
	if location, _ := f.signInOIDC(idp, "/"); location != oidcError(oidcNoAccount) {
		t.Fatalf("unverified email: %q", location)
	}
	idp.Claims = nil
	if _, session := f.signInOIDC(idp, "/"); session == nil {
		t.Fatal("no session")
	}
	u := f.oidcUser(idp, "alice")
	if u.ID != local.ID || u.AuthProvider != store.ProviderLocal || u.Username != "al" {
		t.Fatalf("linked = %+v", u)
	}
}

func TestOIDCBootstrapWithoutAutoCreate(t *testing.T) {
	f, idp := newOIDCFixture(t, func(c *config.OIDCConfig) {
		c.AutoCreateUsers, c.AllowedGroups = false, []string{"readers"}
	})
	idp.Claims = map[string]any{"groups": "others"}
	if location, _ := f.signInOIDC(idp, "/"); location != oidcError(oidcNotAllowed) {
		t.Fatalf("outsider on an empty install: %q", location)
	}
	idp.Claims = map[string]any{"groups": "readers"}
	if _, session := f.signInOIDC(idp, "/"); session == nil {
		t.Fatal("no session for the first user")
	}
	if u := f.oidcUser(idp, "alice"); u.Permissions != model.PermAdmin {
		t.Fatalf("owner = %+v", u)
	}
	idp.Claims = map[string]any{"sub": "bob", "groups": "readers"}
	if location, session := f.signInOIDC(idp, "/"); location != oidcError(oidcNoAccount) || session != nil {
		t.Fatalf("second user: %q %v", location, session)
	}
}

func TestOIDCDisabled(t *testing.T) {
	f := newCoreFixture(t)
	f.call(nil, "GET", "auth/oidc/login", "", http.StatusNotFound)
	f.call(nil, "GET", "auth/oidc/callback?code=c&state=s", "", http.StatusNotFound)
}
