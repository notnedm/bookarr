package library

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestMatchFiles(t *testing.T) {
	games := []matchBook{{"The Hunger Games", "1"}, {"Catching Fire", "2"}, {"Mockingjay", "3"}}
	for name, tc := range map[string]struct {
		files []string
		want  []int
	}{
		"titled epubs": {
			[]string{"Suzanne Collins - Catching Fire.epub", "Mockingjay.epub", "The Hunger Games.epub", "cover notes.txt"},
			[]int{1, 2, 0, -1},
		},
		"series name before the title": {
			[]string{"The Hunger Games 02 - Catching Fire.epub", "The Hunger Games 03.epub"},
			[]int{1, 2},
		},
		"per-book folders in a set folder": {
			[]string{"The Hunger Games Trilogy/Catching Fire/01.mp3", "The Hunger Games Trilogy/Book 3/01.mp3"},
			[]int{1, 2},
		},
		"numbered files": {
			[]string{"1 - Part one of the story.m4b", "02.m4b", "Book 3.m4b"},
			[]int{0, 1, 2},
		},
		"tracks are not books": {
			[]string{"01.mp3", "02.mp3", "03.mp3", "04.mp3", "05.mp3"},
			[]int{-1, -1, -1, -1, -1},
		},
	} {
		files := make([]diskFile, len(tc.files))
		for i, f := range tc.files {
			files[i] = diskFile{rel: f}
		}
		var got []int
		for _, m := range matchFiles(files, games) {
			got = append(got, m.book)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// games has the first two books of the trilogy in the library; Open Library
// knows the third as OL3W.
type games struct {
	*env
	media []int64
}

func newGames(t *testing.T, mt model.MediaType) *games {
	t.Helper()
	e := newEnv(t)
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		body := `{"docs":[],"entries":[]}`
		switch r.URL.Path {
		case "/works/OL3W.json":
			body = `{"key":"/works/OL3W","title":"Mockingjay"}`
		case "/works/OL9W.json":
			body = `{"key":"/works/OL9W","title":"Catching Fire / Mockingjay","authors":[{"author":{"key":"/authors/OL1A"}}]}`
		case "/authors/OL1A.json":
			body = `{"name":"Suzanne Collins"}`
		case "/search.json": // every title searched for exists
			if title := r.URL.Query().Get("title"); title != "" {
				body = `{"docs":[{"key":"/works/OL` + strconv.Itoa(len(title)) + `W","title":"` + title +
					`","author_name":["Suzanne Collins"],"author_key":["OL1A"]}]}`
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	logger := slog.New(slog.DiscardHandler)
	e.s = New(e.st, metadata.New(metadata.Config{EnableOpenLibrary: true}, hc, logger), logger)
	g := &games{env: e}
	series := store.Series{ForeignID: "name:hunger games|collins", Name: "The Hunger Games"}
	for i, title := range []string{"The Hunger Games", "Catching Fire"} {
		bookID, mediaID := e.add(title, mt)
		e.must(e.st.LinkBookSeries(e.ctx, bookID, &series, strconv.Itoa(i+1)))
		g.media = append(g.media, mediaID)
	}
	return g
}

func TestImportPackPartial(t *testing.T) {
	g := newGames(t, model.MediaEbook)
	g.write(filepath.Join(g.downloads, "The Hunger Games.epub"), "one")
	n, err := g.s.ImportPack(g.ctx, 1, g.downloads, g.media)
	if !errors.Is(err, ErrPackIncomplete) || n != 1 {
		t.Fatalf("imported %d, err %v", n, err)
	}
	if len(g.relFiles(g.media[0])) != 1 || len(g.relFiles(g.media[1])) != 0 {
		t.Errorf("files = %v %v", g.relFiles(g.media[0]), g.relFiles(g.media[1]))
	}
}

// Three EPUBs, one for a book not in the library: assigning it by work adds it.
func TestReviewAndImportAddsMissingBook(t *testing.T) {
	g := newGames(t, model.MediaEbook)
	for _, name := range []string{"The Hunger Games.epub", "Catching Fire.epub", "Mockingjay.epub", "Extras.epub"} {
		g.write(filepath.Join(g.downloads, name), name)
	}

	review, err := g.s.ReviewDownload(g.ctx, g.downloads, g.media)
	g.must(err)
	if len(review.Files) != 4 || review.SeriesID == 0 || len(review.Candidates) != 2 {
		t.Fatalf("review = %+v", review)
	}
	for _, f := range review.Files {
		want := map[string]string{
			"The Hunger Games.epub": "media:" + strconv.FormatInt(g.media[0], 10),
			"Catching Fire.epub":    "media:" + strconv.FormatInt(g.media[1], 10),
		}[f.Path]
		got := ""
		if f.Suggestion != nil {
			got = f.Suggestion.Key
		}
		if got != want {
			t.Errorf("%s suggested %q, want %q", f.Path, got, want)
		}
	}

	assignments := []Assignment{
		{Path: "The Hunger Games.epub", MediaType: model.MediaEbook, MediaID: g.media[0]},
		{Path: "Catching Fire.epub", MediaType: model.MediaEbook, MediaID: g.media[1]},
		{Path: "Mockingjay.epub", MediaType: model.MediaEbook, ForeignID: "ol:OL3W"},
	}
	// Extras.epub is neither assigned nor skipped yet.
	complete, err := g.s.ImportAssignments(g.ctx, g.downloads, g.media, assignments, nil)
	g.must(err)
	if complete {
		t.Error("complete with an unhandled file")
	}
	book, err := g.st.GetBookByForeignID(g.ctx, "ol:OL3W")
	g.must(err)
	m, err := g.st.GetBookMedia(g.ctx, book.ID, model.MediaEbook)
	g.must(err)
	if !m.Monitored || m.Status != store.MediaAvailable || len(g.relFiles(m.ID)) != 1 {
		t.Errorf("added media = %+v %v", m, g.relFiles(m.ID))
	}

	complete, err = g.s.ImportAssignments(g.ctx, g.downloads, g.media, assignments, []string{"Extras.epub"})
	g.must(err)
	if !complete {
		t.Error("not complete after skipping the rest")
	}
}

func TestReviewGroupsAudiobookFolders(t *testing.T) {
	g := newGames(t, model.MediaAudiobook)
	for _, name := range []string{"Set/The Hunger Games/01.mp3", "Set/The Hunger Games/02.mp3", "Set/Catching Fire/01.mp3", "Set/Catching Fire/02.mp3"} {
		g.write(filepath.Join(g.downloads, filepath.FromSlash(name)), name)
	}
	review, err := g.s.ReviewDownload(g.ctx, g.downloads, g.media)
	g.must(err)
	for _, f := range review.Files {
		want := g.media[0]
		if strings.Contains(f.Path, "Catching") {
			want = g.media[1]
		}
		if f.Group != f.Path[:strings.LastIndex(f.Path, "/")] || f.Suggestion == nil ||
			f.Suggestion.Key != "media:"+strconv.FormatInt(want, 10) {
			t.Errorf("file = %+v %+v", f, f.Suggestion)
		}
	}

	// Two folders into one book is flagged, and nothing is written.
	var assignments []Assignment
	for _, f := range review.Files {
		assignments = append(assignments, Assignment{Path: f.Path, MediaType: model.MediaAudiobook, MediaID: g.media[0]})
	}
	preview, err := g.s.PreviewAssignments(g.ctx, g.downloads, g.media, assignments, nil)
	g.must(err)
	if len(preview.Items) != 4 || preview.Items[0].Conflict == "" || preview.Items[0].Destination == "" {
		t.Errorf("preview = %+v", preview)
	}
	if entries, err := os.ReadDir(g.audio); err != nil || len(entries) != 0 {
		t.Errorf("preview wrote %v %v", entries, err)
	}
}

func TestPreviewConflicts(t *testing.T) {
	g := newGames(t, model.MediaEbook)
	g.write(filepath.Join(g.downloads, "a.epub"), "a")
	assignment := []Assignment{{Path: "a.epub", MediaType: model.MediaEbook, MediaID: g.media[0]}}
	preview, err := g.s.PreviewAssignments(g.ctx, g.downloads, g.media, assignment, nil)
	g.must(err)
	if len(preview.Items) != 1 || preview.Items[0].Conflict != "" {
		t.Fatalf("preview = %+v", preview)
	}
	// The destination is taken by another book.
	g.must(g.st.UpsertFile(g.ctx, &store.MediaFile{MediaID: g.media[1], Path: preview.Items[0].Destination, Format: "epub"}))
	assignment = append(assignment, Assignment{Path: "missing.epub", MediaType: model.MediaEbook, MediaID: g.media[0]})
	preview, err = g.s.PreviewAssignments(g.ctx, g.downloads, g.media, assignment, nil)
	g.must(err)
	if len(preview.Items) != 1 || preview.Items[0].Conflict == "" || len(preview.Errors) != 1 {
		t.Errorf("preview = %+v", preview)
	}
}

func TestImportAssignmentsExpandsAudiobookGroup(t *testing.T) {
	g := newGames(t, model.MediaAudiobook)
	for _, name := range []string{"The Hunger Games/01.mp3", "The Hunger Games/02.mp3", "The Hunger Games/03.mp3"} {
		g.write(filepath.Join(g.downloads, filepath.FromSlash(name)), name)
	}
	one := []Assignment{{Path: "The Hunger Games/02.mp3", MediaType: model.MediaAudiobook, MediaID: g.media[0]}}
	complete, err := g.s.ImportAssignments(g.ctx, g.downloads, g.media, one, []string{"The Hunger Games/03.mp3"})
	g.must(err)
	if files := g.relFiles(g.media[0]); !complete || len(files) != 2 {
		t.Errorf("complete %v, files %v", complete, files)
	}
}

func TestImportAssignmentsRejectsOmnibus(t *testing.T) {
	g := newGames(t, model.MediaEbook)
	g.write(filepath.Join(g.downloads, "both.epub"), "x")
	omnibus := []Assignment{{Path: "both.epub", MediaType: model.MediaEbook, ForeignID: "ol:OL9W"}}
	_, err := g.s.ImportAssignments(g.ctx, g.downloads, g.media, omnibus, nil)
	if !errors.Is(err, ErrAssignment) || !strings.Contains(err.Error(), "omnibus edition") {
		t.Fatalf("err = %v", err)
	}
	if _, err := g.st.GetBookByForeignID(g.ctx, "ol:OL9W"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("omnibus was added: %v", err)
	}
	preview, err := g.s.PreviewAssignments(g.ctx, g.downloads, g.media, omnibus, nil)
	g.must(err)
	if len(preview.Errors) != 1 {
		t.Errorf("preview = %+v", preview)
	}
}

// Running an interrupted pack import again must not report the books it already
// moved as unmatched.
func TestImportPackRetryAfterMove(t *testing.T) {
	g := newGames(t, model.MediaEbook)
	g.mode("move")
	g.write(filepath.Join(g.downloads, "The Hunger Games.epub"), "one")
	g.write(filepath.Join(g.downloads, "Catching Fire.epub"), "two")
	for range 2 {
		_, err := g.s.ImportPack(g.ctx, 1, g.downloads, g.media)
		g.must(err)
	}
}
