package api

import (
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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

type mark struct {
	title   string
	seconds float64
}

// m4b writes a file holding only the headers: its chapters are the marks laid
// end to end.
func m4b(t *testing.T, path string, marks ...mark) store.MediaFile {
	t.Helper()
	atom := func(typ string, body []byte) []byte {
		return append(append(binary.BigEndian.AppendUint32(nil, uint32(8+len(body))), typ...), body...)
	}
	chpl := []byte{0, 0, 0, 0, byte(len(marks))}
	at := 0.0
	for _, m := range marks {
		chpl = binary.BigEndian.AppendUint64(chpl, uint64(at*1e7))
		chpl = append(append(chpl, byte(len(m.title))), m.title...)
		at += m.seconds
	}
	mvhd := make([]byte, 20)
	binary.BigEndian.PutUint32(mvhd[12:], 1000)
	binary.BigEndian.PutUint32(mvhd[16:], uint32(at*1000))
	data := atom("moov", append(atom("mvhd", mvhd), atom("udta", atom("chpl", chpl))...))
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return store.MediaFile{Path: path}
}

func TestListenTimelineChapters(t *testing.T) {
	s := &Server{Deps: Deps{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	dir := t.TempDir()
	var files []store.MediaFile
	file := func(name string, marks ...mark) {
		files = append(files, m4b(t, filepath.Join(dir, name), marks...))
	}
	check := func(want ...listenChapter) {
		t.Helper()
		_, got, _ := s.listenTimeline(files, "Book")
		if !slices.Equal(got, want) {
			t.Errorf("chapters = %+v\nwant %+v", got, want)
		}
	}

	// Split files whose markers spill over their boundaries.
	file("01. Opening Credits.m4b", mark{"Opening Credits", 48}, mark{"Epigraph", 0})
	file("02. Epigraph.m4b", mark{"Opening Credits", 0}, mark{"Epigraph", 90})
	// A spill long enough to survive is merged into the chapter before.
	file("03. Part I.m4b", mark{"EPIGRAPH.", 2}, mark{"Part I", 4}, mark{"1", 0})
	file("04. 1.m4b", mark{"Part I", 0}, mark{"1", 2586})
	file("05. 2.m4b", mark{"2", 1475}, mark{"3", 0})
	file("06. 3.m4b", mark{"3", 1431})
	// An untitled chapter is numbered.
	file("07. Part II. 'The Rascal'.m4b", mark{"", 100}, mark{"3", 0.5})
	// Its only marker is a sliver, so it is named after itself.
	file("08 - End Credits.m4b", mark{"3", 0.5})
	check(
		listenChapter{"Opening Credits", 0, 48},
		listenChapter{"Epigraph", 48, 140},
		listenChapter{"Part I", 140, 144},
		listenChapter{"1", 144, 2730},
		listenChapter{"2", 2730, 4205},
		listenChapter{"3", 4205, 5636},
		listenChapter{"Chapter 7", 5636, 5736.5},
		listenChapter{"End Credits", 5736.5, 5737},
	)

	files = nil
	file("09. Part II. 'The Rascal'.m4b")
	file("10. Coda.m4b")
	check(listenChapter{"Part II. 'The Rascal'", 0, 0}, listenChapter{"Coda", 0, 0})

	files = nil
	file("book.m4b", mark{"Intro", 30}, mark{"One", 600}, mark{"Two", 500})
	check(listenChapter{"Intro", 0, 30}, listenChapter{"One", 30, 630}, listenChapter{"Two", 630, 1130})

	// Long chapters sharing a title are all real, within and across files.
	files = nil
	file("1.m4b", mark{"Dune", 600}, mark{"Dune", 500})
	file("2.m4b", mark{"Dune", 400})
	check(listenChapter{"Dune", 0, 600}, listenChapter{"Dune", 600, 1100}, listenChapter{"Dune", 1100, 1500})

	// Files named alike are numbered, not merged.
	files = nil
	file("01 - Dune.mp3")
	file("02 - Dune.mp3")
	check(listenChapter{"Dune 1", 0, 0}, listenChapter{"Dune 2", 0, 0})
}
