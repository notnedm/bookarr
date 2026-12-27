package library

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestUploadName(t *testing.T) {
	for name, want := range map[string]string{
		"../x.epub":        "x.epub",
		`..\..\x.EPUB`:     "x.EPUB",
		"/etc/x.azw":       "x.azw",
		".hidden.epub":     "hidden.epub",
		"a:b?.pdf":         "ab.pdf",
		"Dune.kepub":       "Dune.kepub.epub",
		".hidden":          "",
		".epub":            "",
		"..":               "",
		"run.sh":           "",
		"cover.jpg":        "",
		"book.epub.exe":    "",
		"track.mp3":        "",
		"Dune.fr.fb2":      "Dune.fr.fb2",
		"nested/dir/a.txt": "a.txt",
	} {
		got, ok := uploadName(model.MediaEbook, name)
		if got != want || ok != (want != "") {
			t.Errorf("uploadName(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
	long, ok := uploadName(model.MediaAudiobook, strings.Repeat("é", 300)+".m4b")
	if !ok || len(long) > maxUploadName+4 || !strings.HasSuffix(long, "é.m4b") {
		t.Errorf("long name = %d bytes, %v", len(long), ok)
	}
}

func TestStaging(t *testing.T) {
	staged, err := NewStaging(filepath.Join(t.TempDir(), "uploads"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.epub", "../A.epub"} {
		if err := staged.Add(model.MediaEbook, name, strings.NewReader("12345"), 12); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(staged.Names, []string{"a.epub", "A (2).epub"}) {
		t.Errorf("names = %q", staged.Names)
	}
	if err := staged.Add(model.MediaEbook, "c.epub", strings.NewReader("123"), 12); !errors.Is(err, ErrUploadTooLarge) {
		t.Errorf("over the total limit: %v", err)
	}
	if err := staged.Add(model.MediaEbook, "c.exe", strings.NewReader("1"), 12); !errors.Is(err, ErrUploadType) || exists(filepath.Join(staged.Dir, "c.exe")) {
		t.Errorf("bad type: %v", err)
	}
	if err := staged.Remove(); err != nil || exists(staged.Dir) {
		t.Errorf("remove: %v", err)
	}
}

func TestCleanStaging(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-25 * time.Hour)
	mk := func(name string, at time.Time) string {
		p := filepath.Join(dir, name)
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	stale, fresh, other := mk(stagingPrefix+"1", old), mk(stagingPrefix+"2", time.Now()), mk("Some Author", old)
	if err := CleanStaging(dir); err != nil {
		t.Fatal(err)
	}
	if exists(stale) || !exists(fresh) || !exists(other) {
		t.Errorf("stale %v fresh %v other %v", exists(stale), exists(fresh), exists(other))
	}
}

func TestImportUpload(t *testing.T) {
	e := newEnv(t)
	e.mode("hardlink")
	_, mediaID := e.add("The Hobbit", model.MediaEbook)
	staged, err := NewStaging(e.downloads)
	e.must(err)
	e.must(staged.Add(model.MediaEbook, "hobbit.epub", strings.NewReader("epub"), 100))
	source := filepath.Join(staged.Dir, "hobbit.epub")

	e.must(e.s.ImportUpload(e.ctx, mediaID, staged, "frodo"))
	if files := e.relFiles(mediaID); len(files) != 1 || !strings.HasSuffix(files[0], ".epub") {
		t.Fatalf("files = %q", files)
	}
	if exists(source) {
		t.Error("the staged file was copied or linked, not moved")
	}
	history, _, err := e.st.ListHistory(e.ctx, store.HistoryFilter{Limit: 10})
	e.must(err)
	var events []string
	for _, h := range history {
		events = append(events, h.Event)
		if h.Event == "uploaded" && h.SourceTitle != "hobbit.epub" {
			t.Errorf("source title = %q", h.SourceTitle)
		}
	}
	if !slices.Contains(events, "uploaded") || slices.Contains(events, "imported") {
		t.Errorf("events = %q", events)
	}
}

func TestDeleteUnmappedKeepsBookFolders(t *testing.T) {
	e := newEnv(t)
	// A book folder recorded without any file rows, below a listed folder.
	parent := filepath.Join(e.ebooks, "Author")
	listed := filepath.Join(parent, "Omnibus")
	e.write(filepath.Join(listed, "a.epub"), "a")
	own := filepath.Join(listed, "Book")
	e.must(os.MkdirAll(own, 0o755))
	_, mediaID := e.add("The Hobbit", model.MediaEbook)
	m, err := e.st.GetMedia(e.ctx, mediaID)
	e.must(err)
	e.must(e.st.SetMediaLocation(e.ctx, mediaID, m.RootFolderID, own, store.MediaMissing))

	if _, _, err := e.s.DeleteUnmapped(e.ctx, listed); !errors.Is(err, ErrNotDeletable) || !exists(own) {
		t.Errorf("delete of a folder holding a book folder: %v", err)
	}
}

func TestDeleteUnmapped(t *testing.T) {
	e := newEnv(t)
	loose := filepath.Join(e.ebooks, "Author", "Loose")
	e.write(filepath.Join(loose, "a.epub"), "1234")
	e.write(filepath.Join(loose, ".DS_Store"), "12")

	// A listed folder with a tracked file further down.
	parent := filepath.Join(e.ebooks, "Author", "Parent")
	e.write(filepath.Join(parent, "b.epub"), "b")
	_, mediaID := e.add("The Hobbit", model.MediaEbook)
	tracked := e.write(filepath.Join(parent, "extras", "t.epub"), "t")
	e.must(e.st.UpsertFile(e.ctx, &store.MediaFile{MediaID: mediaID, Path: tracked, Size: 1, Format: "epub"}))

	outside := filepath.Dir(e.write(filepath.Join(e.downloads, "x", "c.epub"), "c"))
	for _, path := range []string{
		e.ebooks, e.ebooks + "/", e.downloads, outside, parent, filepath.Join(e.ebooks, "Author"),
		loose + "/", loose + "/../Loose", e.ebooks + "/Author/Loose/../../../downloads/x", "",
	} {
		if _, _, err := e.s.DeleteUnmapped(e.ctx, path); !errors.Is(err, ErrNotDeletable) {
			t.Errorf("delete %q: %v", path, err)
		}
	}
	if !exists(tracked) || !exists(loose) || !exists(outside) {
		t.Fatal("a refused delete removed files")
	}

	files, size, err := e.s.DeleteUnmapped(e.ctx, loose)
	e.must(err)
	if files != 2 || size != 6 || exists(loose) {
		t.Errorf("deleted %d files, %d bytes, still there %v", files, size, exists(loose))
	}

	// Emptied parents go with the folder, the root folder never.
	lone := filepath.Join(e.ebooks, "Unknown Author", "Scanned Pamphlet")
	e.write(filepath.Join(lone, "p.pdf"), "p")
	_, _, err = e.s.DeleteUnmapped(e.ctx, lone)
	e.must(err)
	if exists(filepath.Dir(lone)) || !exists(e.ebooks) {
		t.Errorf("empty parent left %v, root kept %v", exists(filepath.Dir(lone)), exists(e.ebooks))
	}
}
