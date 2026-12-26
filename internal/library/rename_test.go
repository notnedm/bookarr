package library

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
)

// retitle imports files for a book called "Percy Jackson" and then changes its
// stored title to "Sea of Monsters".
func (e *env) retitle(files ...string) (bookID, mediaID int64) {
	e.t.Helper()
	bookID, mediaID = e.add("Percy Jackson", model.MediaAudiobook)
	for _, f := range files {
		e.write(filepath.Join(e.downloads, "release", f), f)
	}
	_, err := e.s.ImportDownload(e.ctx, mediaID, filepath.Join(e.downloads, "release"))
	e.must(err)
	book, err := e.st.GetBook(e.ctx, bookID)
	e.must(err)
	book.Title = "Sea of Monsters"
	e.must(e.st.UpsertBook(e.ctx, book))
	return bookID, mediaID
}

const (
	oldFolder = "J.R.R. Tolkien/Percy Jackson (1937)"
	newFolder = "J.R.R. Tolkien/Sea of Monsters (1937)"
)

func TestRename(t *testing.T) {
	e := newEnv(t)
	bookID, mediaID := e.retitle("1.mp3", "2.mp3")

	plan, err := e.s.RenamePlan(e.ctx, bookID)
	e.must(err)
	want := RenameItem{
		FileID: plan[0].FileID, MediaType: model.MediaAudiobook,
		From: oldFolder + "/Percy Jackson - J.R.R. Tolkien - Part 1.mp3",
		To:   newFolder + "/Sea of Monsters - J.R.R. Tolkien - Part 1.mp3",
	}
	if len(plan) != 2 || plan[0] != want {
		t.Fatalf("plan = %+v", plan)
	}
	moved, err := e.s.Rename(e.ctx, bookID)
	e.must(err)
	if len(moved) != 2 || moved[0] != want {
		t.Fatalf("moved = %+v", moved)
	}

	m, err := e.st.GetMedia(e.ctx, mediaID)
	e.must(err)
	if m.Path != filepath.Join(e.audio, newFolder) {
		t.Errorf("media path = %s", m.Path)
	}
	files, err := e.st.ListFiles(e.ctx, mediaID)
	e.must(err)
	for _, f := range files {
		if filepath.Dir(f.Path) != m.Path || !exists(f.Path) {
			t.Errorf("file record %s is not in the new folder", f.Path)
		}
	}
	if exists(filepath.Join(e.audio, oldFolder)) {
		t.Error("the emptied folder is still there")
	}
	if !exists(e.audio) {
		t.Error("the root folder was removed")
	}

	again, err := e.s.RenamePlan(e.ctx, bookID)
	e.must(err)
	if len(again) != 0 {
		t.Errorf("plan after rename = %+v", again)
	}
}

func TestRenameRollback(t *testing.T) {
	e := newEnv(t)
	bookID, mediaID := e.retitle("1.mp3", "2.mp3")
	before := e.relFiles(mediaID)
	// The second destination is taken, after the first file has moved.
	blocker := e.write(filepath.Join(e.audio, newFolder, "Sea of Monsters - J.R.R. Tolkien - Part 2.mp3"), "other")

	if _, err := e.s.Rename(e.ctx, bookID); !errors.Is(err, ErrRenameConflict) {
		t.Fatalf("err = %v, want ErrRenameConflict", err)
	}
	for _, name := range before {
		if !exists(filepath.Join(e.audio, oldFolder, name)) {
			t.Errorf("%s was not moved back", name)
		}
	}
	if exists(filepath.Join(e.audio, newFolder, "Sea of Monsters - J.R.R. Tolkien - Part 1.mp3")) {
		t.Error("the first file stayed at its destination")
	}
	if !exists(blocker) {
		t.Error("the file in the way was removed")
	}
	if got := e.relFiles(mediaID); len(got) != 2 || got[0] != before[0] || got[1] != before[1] {
		t.Errorf("records = %v, want %v", got, before)
	}
}

func TestRenameRefusedDuringConversion(t *testing.T) {
	e := newEnv(t)
	bookID, mediaID := e.retitle("1.mp3")
	_, err := e.st.DB.ExecContext(e.ctx,
		`INSERT INTO conversions(media_id, format, created_at) VALUES(?, 'azw3', '2026-01-01T00:00:00Z')`, mediaID)
	e.must(err)
	if _, err := e.s.Rename(e.ctx, bookID); !errors.Is(err, ErrRenameBusy) {
		t.Fatalf("err = %v, want ErrRenameBusy", err)
	}
}
