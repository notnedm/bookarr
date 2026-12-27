package api

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestHiddenAndSensitiveBooks(t *testing.T) {
	f := newCoreFixture(t)
	const docs = `[{"key":"/works/OL1W","title":"Maus","author_name":["Art Spiegelman"],"subject":["Comics","Holocaust"],"language":["eng"]},
		{"key":"/works/OL2W","title":"Emma","author_name":["Jane Austen"],"subject":["Fiction"],"language":["eng"]}]`
	f.srv.Metadata = metadata.New(metadata.Config{EnableOpenLibrary: true}, &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		status, body := http.StatusOK, `{"docs":`+docs+`}`
		if r.URL.Path != "/search.json" {
			status, body = http.StatusNotFound, ""
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}, nil)
	_, alice := f.user(1, model.DefaultUserPermissions)
	_, bob := f.user(2, model.DefaultUserPermissions)
	_, admin := f.user(3, model.PermAdmin)

	const home, browse, search = "discover/subject/history?home=1", "discover/subject/history", "search?q=history"
	expect := func(user *http.Cookie, path string, want ...string) {
		t.Helper()
		var got []string
		for _, b := range decodeBody[model.Page[model.BookDTO]](t, f.call(user, "GET", path, "", http.StatusOK)).Results {
			got = append(got, b.Title)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", path, got, want)
		}
	}

	// Sensitive books leave the home page only.
	expect(alice, home, "Emma")
	expect(alice, browse, "Emma", "Maus")
	expect(alice, search, "Emma", "Maus")

	general, err := f.st.General(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	general.HideSensitive = false
	if err := f.st.SetGeneral(context.Background(), general); err != nil {
		t.Fatal(err)
	}
	expect(alice, home, "Emma", "Maus")
	general.HideSensitive = true
	if err := f.st.SetGeneral(context.Background(), general); err != nil {
		t.Fatal(err)
	}

	// Admin marks override the detection, under any record of the book.
	mark := func(scope, foreignID, title, author string) {
		t.Helper()
		f.call(admin, "POST", "hidden/everyone", `{"scope":"`+scope+`","foreignId":"`+foreignID+`","title":"`+title+
			`","authors":[{"name":"`+author+`"}]}`, http.StatusOK)
	}
	f.call(alice, "POST", "hidden/everyone", `{"scope":"allowed","foreignId":"x","title":"x"}`, http.StatusForbidden)
	mark("allowed", "hc:1", "Maus", "Art Spiegelman")
	mark("sensitive", "ol:OL2W", "Emma", "Jane Austen")
	expect(alice, home, "Maus")
	mark("allowed", "ol:OL2W", "Emma", "Jane Austen")

	// Hidden by a user: gone from their home and browse rows, not their search.
	entry := decodeBody[store.HiddenBook](t, f.call(alice, "POST", "hidden",
		`{"foreignId":"hc:2","title":"Emma","authors":[{"name":"Jane Austen"}]}`, http.StatusOK))
	expect(alice, home, "Maus")
	expect(alice, browse, "Maus")
	expect(alice, search, "Emma", "Maus")
	expect(bob, browse, "Emma", "Maus")

	id := "hidden/" + strconv.FormatInt(entry.ID, 10)
	f.call(bob, "DELETE", id, "", http.StatusNotFound)
	f.call(alice, "DELETE", id, "", http.StatusNoContent)
	expect(alice, browse, "Emma", "Maus")

	// Hidden for everyone.
	mark("hidden", "ol:OL2W", "Emma", "Jane Austen")
	expect(alice, browse, "Maus")
	expect(bob, home, "Maus")
	expect(bob, search, "Emma", "Maus")
}
