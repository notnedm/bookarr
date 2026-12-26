package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/config"
	"github.com/notnedm/bookarr/internal/model"
)

func newLocalFixture(t *testing.T) *coreFixture {
	f := newCoreFixture(t)
	f.srv.Config.Auth = config.AuthConfig{Method: config.MethodLocal, Methods: []string{config.MethodLocal}}
	return f
}

func sessionCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SessionCookie {
			return c
		}
	}
	t.Fatal("no session cookie")
	return nil
}

const setupBody = `{"username":"Ann","password":"password-one"}`

func TestLocalAccounts(t *testing.T) {
	f := newLocalFixture(t)
	required := func() bool {
		return decodeBody[statusResponse](t, f.call(nil, "GET", "status", "", http.StatusOK)).Auth.SetupRequired
	}
	if !required() {
		t.Fatal("setup not required on an empty database")
	}
	f.call(nil, "POST", "auth/setup", `{"username":"Ann","password":"short"}`, http.StatusBadRequest)
	w := f.call(nil, "POST", "auth/setup", setupBody, http.StatusOK)
	owner, ownerCookie := decodeBody[model.UserDTO](t, w), sessionCookie(t, w)
	if !owner.IsOwner || owner.Permissions != model.PermAdmin || owner.AuthProvider != "local" {
		t.Fatalf("owner = %+v", owner)
	}
	if required() {
		t.Error("setup still required")
	}
	f.call(nil, "POST", "auth/setup", setupBody, http.StatusConflict)

	// Users.
	body := `{"username":"bob","password":"password-bob","permissions":20}`
	bob := decodeBody[model.UserDTO](t, f.call(ownerCookie, "POST", "users", body, http.StatusCreated))
	if bob.AuthProvider != "local" || bob.IsOwner || bob.Permissions != model.PermRequest|model.PermManageUsers {
		t.Fatalf("bob = %+v", bob)
	}
	f.call(ownerCookie, "POST", "users", `{"username":"BOB","password":"password-bob","permissions":16}`, http.StatusConflict)
	f.call(nil, "POST", "users", body, http.StatusUnauthorized)

	login := func(name, pw string, want int) *httptest.ResponseRecorder {
		return f.call(nil, "POST", "auth/local", `{"username":"`+name+`","password":"`+pw+`"}`, want)
	}
	bobCookie := sessionCookie(t, login("BOB", "password-bob", http.StatusOK))
	f.call(bobCookie, "POST", "users", `{"username":"eve","password":"password-eve","permissions":1}`, http.StatusForbidden)
	ownerPath := "users/" + strconv.FormatInt(owner.ID, 10) + "/password"
	f.call(bobCookie, "PUT", ownerPath, `{"password":"password-hax"}`, http.StatusForbidden)

	// Changing the password keeps this session and ends the others.
	other := sessionCookie(t, login("bob", "password-bob", http.StatusOK))
	f.call(bobCookie, "POST", "auth/me/password", `{"currentPassword":"nope","newPassword":"password-new"}`, http.StatusBadRequest)
	f.call(bobCookie, "POST", "auth/me/password", `{"currentPassword":"password-bob","newPassword":"password-new"}`, http.StatusNoContent)
	f.call(bobCookie, "GET", "auth/me", "", http.StatusOK)
	f.call(other, "GET", "auth/me", "", http.StatusUnauthorized)
	login("bob", "password-bob", http.StatusUnauthorized)
	login("bob", "password-new", http.StatusOK)

	// An admin reset signs the user out.
	bobPath := "users/" + strconv.FormatInt(bob.ID, 10) + "/password"
	f.call(ownerCookie, "PUT", bobPath, `{"password":"password-reset"}`, http.StatusNoContent)
	f.call(bobCookie, "GET", "auth/me", "", http.StatusUnauthorized)
	f.call(ownerCookie, "GET", "auth/me", "", http.StatusOK)
	login("bob", "password-reset", http.StatusOK)
}

func TestLocalLoginLockout(t *testing.T) {
	f := newLocalFixture(t)
	f.call(nil, "POST", "auth/setup", setupBody, http.StatusOK)
	bad := `{"username":"ann","password":"wrong-password"}`
	f.call(nil, "POST", "auth/local", `{"username":"nobody","password":"wrong-password"}`, http.StatusUnauthorized)
	for range 5 {
		f.call(nil, "POST", "auth/local", bad, http.StatusUnauthorized)
	}
	w := f.call(nil, "POST", "auth/local", `{"username":"Ann","password":"password-one"}`, http.StatusTooManyRequests)
	if n, err := strconv.Atoi(w.Header().Get("Retry-After")); err != nil || n < 1 || n > 900 {
		t.Errorf("Retry-After = %q", w.Header().Get("Retry-After"))
	}
}

func TestConcurrentSetupHasOneWinner(t *testing.T) {
	f := newLocalFixture(t)
	var wg sync.WaitGroup
	codes := make([]int, 4)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("POST", "/api/v1/auth/setup", strings.NewReader(setupBody))
			w := httptest.NewRecorder()
			f.handler.ServeHTTP(w, r)
			codes[i] = w.Code
		}()
	}
	wg.Wait()
	won := 0
	for _, code := range codes {
		switch code {
		case http.StatusOK:
			won++
		case http.StatusConflict:
		default:
			t.Errorf("status %d", code)
		}
	}
	if n, err := f.st.CountUsers(context.Background()); err != nil || n != 1 || won != 1 {
		t.Errorf("users = %d (%v), winners = %d", n, err, won)
	}
}

func TestDisabledMethods(t *testing.T) {
	f := newCoreFixture(t) // default: Plex only
	f.call(nil, "POST", "auth/setup", setupBody, http.StatusForbidden)
	f.call(nil, "POST", "auth/local", setupBody, http.StatusNotFound)
	_, admin := f.login(1)
	f.call(admin, "POST", "users", `{"username":"bob","password":"password-bob","permissions":16}`, http.StatusNotFound)
	f.call(admin, "POST", "auth/me/password", `{}`, http.StatusNotFound)

	f.srv.Config.Auth = config.AuthConfig{Method: config.MethodLocal, Methods: []string{config.MethodLocal}}
	f.call(nil, "POST", "auth/plex/pin", "", http.StatusNotFound)
	f.call(nil, "POST", "auth/plex/pin/1/check", "", http.StatusNotFound)
	f.call(admin, "POST", "users/import-from-plex", "", http.StatusNotFound)

	// Local as a secondary method offers no onboarding.
	f.srv.Config.Auth = config.AuthConfig{Method: config.MethodPlex, Methods: []string{config.MethodPlex, config.MethodLocal}}
	f.call(nil, "POST", "auth/setup", setupBody, http.StatusForbidden)
}

func TestClientIP(t *testing.T) {
	for _, tc := range []struct{ remote, forwarded, want string }{
		{"203.0.113.5:1000", "1.2.3.4", "203.0.113.5"},
		{"10.0.0.2:1000", "", "10.0.0.2"},
		{"127.0.0.1:1000", "6.6.6.6, 198.51.100.7", "198.51.100.7"},
		{"[::1]:1000", "garbage", "::1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.remote
		if tc.forwarded != "" {
			r.Header.Set("X-Forwarded-For", tc.forwarded)
		}
		if got := clientIP(r); got != tc.want {
			t.Errorf("clientIP(%s, %q) = %s, want %s", tc.remote, tc.forwarded, got, tc.want)
		}
	}
}
