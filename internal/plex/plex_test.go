package plex

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func newTestClient(t *testing.T) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Client-Identifier") != "cid" || r.Header.Get("X-Plex-Product") != "Bookarr" ||
			r.Header.Get("Accept") != "application/json" || r.Header.Get("X-Plex-Device-Name") != "Bookarr" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		authed := r.Header.Get("X-Plex-Token") == "tok"
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v2/pins":
			if r.URL.Query().Get("strong") != "true" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"id":7,"code":"abc","authToken":null}`)
		case "GET /api/v2/pins/7":
			io.WriteString(w, `{"id":7,"code":"abc","authToken":"tok"}`)
		case "GET /api/v2/pins/8":
			io.WriteString(w, `{"id":8,"code":"def","authToken":null}`)
		case "GET /api/v2/user", "GET /api/v2/resources", "GET /api/users":
			if !authed {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			switch r.URL.Path {
			case "/api/v2/user":
				io.WriteString(w, `{"id":42,"uuid":"u-1","username":"ann","title":"Ann","email":"a@x","thumb":"t"}`)
			case "/api/v2/resources":
				io.WriteString(w, `[{"name":"Home","clientIdentifier":"m1","provides":"server","owned":true},
					{"name":"TV","clientIdentifier":"p1","provides":"player,controller","owned":true},
					{"name":"Friend","clientIdentifier":"m2","provides":"client,server","owned":false}]`)
			default:
				io.WriteString(w, `<?xml version="1.0"?><MediaContainer>
					<User id="5" title="Bo" username="bo" email="b@x" thumb="th"><Server id="1" machineIdentifier="m1"/><Server id="2" machineIdentifier="m3"/></User>
					<User id="6" title="Cy" username="" email="" thumb=""/></MediaContainer>`)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return &Client{ClientID: "cid", Product: "Bookarr", Version: "1", HTTP: srv.Client(), BaseURL: srv.URL}
}

func TestPinFlow(t *testing.T) {
	c, ctx := newTestClient(t), context.Background()
	pin, err := c.CreatePin(ctx)
	if err != nil || pin != (Pin{ID: 7, Code: "abc"}) {
		t.Fatalf("CreatePin = %+v, %v", pin, err)
	}
	if token, err := c.CheckPin(ctx, 8); err != nil || token != "" {
		t.Fatalf("unclaimed CheckPin = %q, %v", token, err)
	}
	if token, err := c.CheckPin(ctx, 7); err != nil || token != "tok" {
		t.Fatalf("claimed CheckPin = %q, %v", token, err)
	}
}

func TestAccount(t *testing.T) {
	c, ctx := newTestClient(t), context.Background()

	u, err := c.User(ctx, "tok")
	if err != nil || u != (User{ID: 42, UUID: "u-1", Username: "ann", Title: "Ann", Email: "a@x", Thumb: "t"}) {
		t.Fatalf("User = %+v, %v", u, err)
	}
	if _, err := c.User(ctx, "bad"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("bad token: err = %v", err)
	}

	servers, err := c.Servers(ctx, "tok")
	want := []Server{{Name: "Home", MachineID: "m1", Owned: true}, {Name: "Friend", MachineID: "m2"}}
	if err != nil || !reflect.DeepEqual(servers, want) {
		t.Fatalf("Servers = %+v, %v", servers, err)
	}
	for id, want := range map[string]bool{"m2": true, "p1": false, "": false} {
		if got, err := c.HasServerAccess(ctx, "tok", id); err != nil || got != want {
			t.Errorf("HasServerAccess(%q) = %v, %v", id, got, err)
		}
	}

	shared, err := c.SharedUsers(ctx, "tok")
	wantShared := []SharedUser{
		{User: User{ID: 5, Username: "bo", Title: "Bo", Email: "b@x", Thumb: "th"}, ServerMachineIDs: []string{"m1", "m3"}},
		{User: User{ID: 6, Title: "Cy"}},
	}
	if err != nil || !reflect.DeepEqual(shared, wantShared) {
		t.Fatalf("SharedUsers = %+v, %v", shared, err)
	}
}

func TestAuthURL(t *testing.T) {
	c := &Client{ClientID: "c id&1", Product: "Bookarr"}
	got := c.AuthURL(Pin{Code: "a+b"}, "https://books.example/login?x=1&y=2")
	raw, ok := strings.CutPrefix(got, "https://app.plex.tv/auth#?")
	if !ok || strings.Contains(raw, "+") {
		t.Fatalf("AuthURL = %q", got)
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{
		"clientID":                 {"c id&1"},
		"code":                     {"a+b"},
		"context[device][product]": {"Bookarr"},
		"forwardUrl":               {"https://books.example/login?x=1&y=2"},
	}
	if !reflect.DeepEqual(q, want) {
		t.Fatalf("query = %v", q)
	}
	if strings.Contains(c.AuthURL(Pin{Code: "z"}, ""), "forwardUrl") {
		t.Fatal("forwardUrl present without a forward URL")
	}
}
