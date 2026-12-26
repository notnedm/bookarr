package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestListen(t *testing.T) {
	ctx := context.Background()
	f := newCoreFixture(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	book := store.Book{ForeignID: "ol:1", Title: "Book"}
	must(f.st.UpsertBook(ctx, &book))
	media := store.BookMedia{BookID: book.ID, MediaType: model.MediaAudiobook, Status: store.MediaAvailable}
	must(f.st.CreateMedia(ctx, &media))
	// Lexical order would put part 10 first.
	for _, name := range []string{"Part 10.mp3", "Part 2.mp3"} {
		path := filepath.Join(dir, name)
		must(os.WriteFile(path, []byte("audio of "+name), 0o644))
		must(f.st.UpsertFile(ctx, &store.MediaFile{MediaID: media.ID, Path: path, Format: "mp3"}))
	}
	session := func(plexID int64, perms model.Permission) *http.Cookie {
		u := store.User{PlexID: plexID, Permissions: perms}
		must(f.st.CreateUser(ctx, &u))
		token, _, err := auth.NewSession(ctx, f.st, u.ID)
		must(err)
		return &http.Cookie{Name: auth.SessionCookie, Value: token}
	}
	user := session(1, model.PermDownload)
	base := "listen/" + strconv.FormatInt(media.ID, 10)

	f.call(session(2, model.PermRequest), "GET", base, "", http.StatusForbidden)

	got := decodeBody[listenResponse](t, f.call(user, "GET", base, "", http.StatusOK))
	if len(got.Tracks) != 2 || got.Tracks[0].Name != "Part 2.mp3" || len(got.Chapters) != 2 || got.Progress != nil {
		t.Fatalf("listen = %+v", got)
	}

	r := httptest.NewRequest(http.MethodGet, "/api/v1/"+base+"/tracks/0", nil)
	r.AddCookie(user)
	r.Header.Set("Range", "bytes=6-7")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != http.StatusPartialContent || w.Body.String() != "of" || w.Header().Get("Content-Type") != "audio/mpeg" ||
		w.Header().Get("Cache-Control") != "private, max-age=3600" || w.Header().Get("Content-Disposition") != "" {
		t.Fatalf("range = %d %q %v", w.Code, w.Body, w.Header())
	}
	f.call(user, "GET", base+"/tracks/2", "", http.StatusNotFound)

	f.call(user, "PUT", base+"/progress", `{"positionSeconds":-1}`, http.StatusBadRequest)
	f.call(user, "PUT", base+"/progress", `{"positionSeconds":42.5,"finished":false}`, http.StatusOK)
	// Replayed offline progress from long ago does not rewind.
	f.call(user, "PUT", base+"/progress", `{"positionSeconds":3,"updatedAt":"2020-01-01T00:00:00Z"}`, http.StatusOK)

	got = decodeBody[listenResponse](t, f.call(user, "GET", base, "", http.StatusOK))
	if got.Progress == nil || got.Progress.Position != 42.5 {
		t.Fatalf("progress = %+v", got.Progress)
	}
	list := f.call(user, "GET", "me/listening", "", http.StatusOK).Body.String()
	if !strings.Contains(list, `"positionSeconds":42.5`) || !strings.Contains(list, `"title":"Book"`) {
		t.Fatalf("listening = %s", list)
	}
}
