package library

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

type env struct {
	t         *testing.T
	ctx       context.Context
	st        *store.Store
	s         *Service
	ebooks    string
	audio     string
	downloads string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	base := t.TempDir()
	conn, err := db.Open(filepath.Join(base, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	e := &env{
		t: t, ctx: context.Background(), st: st, s: New(st, nil, slog.New(slog.DiscardHandler)),
		ebooks: filepath.Join(base, "ebooks"), audio: filepath.Join(base, "audio"), downloads: filepath.Join(base, "downloads"),
	}
	for dir, mt := range map[string]model.MediaType{e.ebooks: model.MediaEbook, e.audio: model.MediaAudiobook} {
		e.must(os.MkdirAll(dir, 0o755))
		e.must(st.CreateRootFolder(e.ctx, &store.RootFolder{Path: dir, MediaType: mt, IsDefault: true}))
	}
	return e
}

func (e *env) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) write(path, content string) string {
	e.t.Helper()
	e.must(os.MkdirAll(filepath.Dir(path), 0o755))
	e.must(os.WriteFile(path, []byte(content), 0o644))
	return path
}

func (e *env) add(title string, mt model.MediaType) (bookID, mediaID int64) {
	e.t.Helper()
	bookID, err := e.s.AddBook(e.ctx, &model.Work{
		ForeignID: "ol:" + title, Title: title, PublishedDate: "1937-09-21",
		Authors: []model.AuthorRef{{Name: "J.R.R. Tolkien"}},
	}, []model.MediaType{mt}, true)
	e.must(err)
	m, err := e.st.GetBookMedia(e.ctx, bookID, mt)
	e.must(err)
	return bookID, m.ID
}

func (e *env) mode(mode string) {
	e.t.Helper()
	mm, err := e.st.MediaManagement(e.ctx)
	e.must(err)
	mm.ImportMode = mode
	e.must(e.st.SetMediaManagement(e.ctx, mm))
}

func (e *env) relFiles(mediaID int64) []string {
	e.t.Helper()
	m, err := e.st.GetMedia(e.ctx, mediaID)
	e.must(err)
	files, err := e.st.ListFiles(e.ctx, mediaID)
	e.must(err)
	out := []string{}
	for _, f := range files {
		rel, err := filepath.Rel(m.Path, f.Path)
		e.must(err)
		out = append(out, filepath.ToSlash(rel))
	}
	return out
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestNaming(t *testing.T) {
	book := &store.Book{
		Title: "The Hobbit", PublishedDate: "1937", Authors: []model.AuthorRef{{Name: "J.R.R. Tolkien"}},
	}
	for _, tc := range []struct {
		template, want string
		part           string
	}{
		{"{Author Name}/{Book Title} ({Release Year})", "J.R.R. Tolkien/The Hobbit (1937)", ""},
		{"{Author SortName}/{Book TitleThe}", "Tolkien, J.R.R/Hobbit, The", ""},
		{"{Series}/{Book Title} ({Series Position})", "The Hobbit", ""},
		{"{Book Title} - {Series} - {Author Name}", "The Hobbit - J.R.R. Tolkien", ""},
		{"{Series} - {Book Title} [{Narrator}]", "The Hobbit", ""},
		{"{Book Title} ({Series} #{Series Position})", "The Hobbit", ""},
		{"{Book Title}{ - Part 00}", "The Hobbit - Part 03", " - Part 03"},
		{"../{Series}", "The Hobbit", ""},
	} {
		if got := (nameVars{book: book, part: tc.part}).folder(tc.template); got != tc.want {
			t.Errorf("%q = %q, want %q", tc.template, got, tc.want)
		}
	}
}

func TestSanitize(t *testing.T) {
	for in, want := range map[string]string{
		`a<b>c:d"e/f\g|h?i*j`:    "abcdefghij",
		"  lots \t of\n space ":  "lots of space",
		"tab\x00\x07le":          "table",
		"trailing... ":           "trailing",
		"..":                     "",
		".hidden":                "hidden",
		strings.Repeat("é", 100): strings.Repeat("é", 90),
	} {
		if got := sanitize(in); got != want {
			t.Errorf("sanitize(%q) = %q, want %q", in, got, want)
		}
	}
	long := nameVars{book: &store.Book{Title: strings.Repeat("x", 300)}, part: " - Part 07"}
	got := long.file("{Book Title}{ - Part 00}", ".mp3")
	if len(got) != maxComponentBytes || !strings.HasSuffix(got, " - Part 07.mp3") {
		t.Errorf("long name = %d bytes %q", len(got), got)
	}
}

func TestImportEbookModes(t *testing.T) {
	for _, mode := range []string{"hardlink", "copy", "move"} {
		t.Run(mode, func(t *testing.T) {
			e := newEnv(t)
			e.mode(mode)
			bookID, mediaID := e.add("The Hobbit", model.MediaEbook)
			user := store.User{PlexID: 1}
			e.must(e.st.CreateUser(e.ctx, &user))
			for _, status := range []model.RequestStatus{model.RequestApproved, model.RequestDeclined} {
				e.must(e.st.CreateRequest(e.ctx, &store.Request{BookID: bookID, MediaType: model.MediaEbook, Status: status, RequestedBy: user.ID}))
			}
			dl := filepath.Join(e.downloads, "release")
			small := e.write(filepath.Join(dl, "sample.epub"), "s")
			big := e.write(filepath.Join(dl, "book.epub"), "full epub")
			e.write(filepath.Join(dl, "book.mobi"), "mobi")
			e.write(filepath.Join(dl, "notes.nfo"), "nfo")
			srcInfo, err := os.Stat(big)
			e.must(err)

			n, err := e.s.ImportDownload(e.ctx, mediaID, dl)
			e.must(err)
			dir := filepath.Join(e.ebooks, "J.R.R. Tolkien", "The Hobbit (1937)")
			dst := filepath.Join(dir, "The Hobbit - J.R.R. Tolkien.epub")
			data, err := os.ReadFile(dst)
			e.must(err)
			if n != 2 || string(data) != "full epub" || !exists(filepath.Join(dir, "The Hobbit - J.R.R. Tolkien.mobi")) {
				t.Fatalf("imported %d, epub %q", n, data)
			}
			dstInfo, err := os.Stat(dst)
			e.must(err)
			if linked := os.SameFile(srcInfo, dstInfo); mode != "move" && linked != (mode == "hardlink") {
				t.Errorf("linked = %v", linked)
			}
			if exists(big) == (mode == "move") || !exists(small) {
				t.Errorf("source exists = %v, sample exists = %v", exists(big), exists(small))
			}
			m, err := e.st.GetMedia(e.ctx, mediaID)
			e.must(err)
			if m.Status != store.MediaAvailable || m.Path != dir {
				t.Errorf("media = %+v", m)
			}
			reqs, _, err := e.st.ListRequests(e.ctx, store.RequestFilter{BookID: bookID})
			e.must(err)
			got := []model.RequestStatus{reqs[0].Status, reqs[1].Status}
			slices.Sort(got)
			if !slices.Equal(got, []model.RequestStatus{model.RequestAvailable, model.RequestDeclined}) {
				t.Errorf("requests = %v", got)
			}
		})
	}
}

func TestImportAudiobookPartsAndReplace(t *testing.T) {
	e := newEnv(t)
	_, mediaID := e.add("The Hobbit", model.MediaAudiobook)
	dl := filepath.Join(e.downloads, "audio")
	for disc, content := range map[string]string{"Disc 1/2.mp3": "b", "Disc 1/10.mp3": "c", "Disc 2/1.mp3": "d", "Disc 1/1.mp3": "a"} {
		e.write(filepath.Join(dl, disc), content)
	}
	for _, f := range []string{"e", "f", "g", "h", "i", "j"} {
		e.write(filepath.Join(dl, "Disc 3", f+".mp3"), f)
	}
	n, err := e.s.ImportDownload(e.ctx, mediaID, dl)
	e.must(err)
	files := e.relFiles(mediaID)
	if n != 10 || len(files) != 10 || files[0] != "The Hobbit - J.R.R. Tolkien - Part 01.mp3" {
		t.Fatalf("n=%d files=%v", n, files)
	}
	m, err := e.st.GetMedia(e.ctx, mediaID)
	e.must(err)
	var order strings.Builder
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(m.Path, f))
		e.must(err)
		order.Write(data)
	}
	if order.String() != "abcdefghij" {
		t.Errorf("part order = %q", order.String())
	}

	// A single-file upgrade replaces every part and drops the part suffix.
	upgrade := e.write(filepath.Join(e.downloads, "one.m4b"), "m4b")
	_, err = e.s.ImportDownload(e.ctx, mediaID, upgrade)
	e.must(err)
	if got := e.relFiles(mediaID); !slices.Equal(got, []string{"The Hobbit - J.R.R. Tolkien.m4b"}) {
		t.Fatalf("after upgrade: %v", got)
	}
	if left, _ := os.ReadDir(m.Path); len(left) != 1 {
		t.Errorf("replaced files remain: %v", left)
	}

	_, err = e.s.ImportDownload(e.ctx, mediaID, e.write(filepath.Join(e.downloads, "x", "a.epub"), "x"))
	if err == nil || !strings.Contains(err.Error(), "no audiobook files found in") {
		t.Errorf("err = %v", err)
	}
}

func TestScanMedia(t *testing.T) {
	e := newEnv(t)
	_, mediaID := e.add("The Hobbit", model.MediaEbook)
	_, err := e.s.ImportDownload(e.ctx, mediaID, e.write(filepath.Join(e.downloads, "a.epub"), "a"))
	e.must(err)
	m, err := e.st.GetMedia(e.ctx, mediaID)
	e.must(err)
	added := e.write(filepath.Join(m.Path, "extra.pdf"), "pdf")
	e.must(os.Remove(filepath.Join(m.Path, "The Hobbit - J.R.R. Tolkien.epub")))
	e.must(e.s.ScanMedia(e.ctx, mediaID))
	if got := e.relFiles(mediaID); !slices.Equal(got, []string{"extra.pdf"}) {
		t.Fatalf("files = %v", got)
	}

	status := func() store.MediaState {
		m, err := e.st.GetMedia(e.ctx, mediaID)
		e.must(err)
		return m.Status
	}
	e.must(os.Remove(added))
	e.must(e.s.ScanMedia(e.ctx, mediaID))
	if status() != store.MediaMissing {
		t.Errorf("status = %s", status())
	}
	e.must(e.st.SetMediaStatus(e.ctx, mediaID, store.MediaDownloading))
	e.must(e.s.ScanMedia(e.ctx, mediaID))
	if status() != store.MediaDownloading {
		t.Errorf("downloading overridden: %s", status())
	}

	// A vanished root folder must not wipe the records.
	e.write(filepath.Join(m.Path, "back.epub"), "b")
	e.must(e.s.ScanMedia(e.ctx, mediaID))
	e.must(os.RemoveAll(e.ebooks))
	if err := e.s.ScanMedia(e.ctx, mediaID); err == nil || len(e.relFiles(mediaID)) != 1 {
		t.Errorf("scan of missing root: err=%v files=%v", err, e.relFiles(mediaID))
	}
}

func TestUnmappedAndManualImport(t *testing.T) {
	e := newEnv(t)
	e.write(filepath.Join(e.ebooks, "Frank Herbert", "Dune (1965)", "dune.epub"), "d")
	e.write(filepath.Join(e.ebooks, "Ann Leckie - Ancillary Justice [epub]", "a.epub"), "a")
	e.write(filepath.Join(e.ebooks, ".trash", "x.epub"), "x")
	e.write(filepath.Join(e.ebooks, "Audio Only", "x.mp3"), "x")
	e.write(filepath.Join(e.audio, "Frank Herbert", "Dune", "CD1", "1.mp3"), "1")
	e.write(filepath.Join(e.audio, "Frank Herbert", "Dune", "CD2", "1.mp3"), "22")

	got, err := e.s.Unmapped(e.ctx)
	e.must(err)
	var lines []string
	for _, u := range got {
		lines = append(lines, string(u.MediaType)+"|"+u.GuessAuthor+"|"+u.GuessTitle)
	}
	slices.Sort(lines)
	want := []string{"audiobook|Frank Herbert|Dune", "ebook|Ann Leckie|Ancillary Justice", "ebook|Frank Herbert|Dune"}
	if !slices.Equal(lines, want) {
		t.Fatalf("unmapped = %v", lines)
	}

	_, mediaID := e.add("Dune", model.MediaAudiobook)
	dir := filepath.Join(e.audio, "Frank Herbert", "Dune")
	n, err := e.s.ManualImport(e.ctx, dir, mediaID)
	e.must(err)
	if files := e.relFiles(mediaID); n != 2 || !slices.Equal(files, []string{"CD1/1.mp3", "CD2/1.mp3"}) {
		t.Fatalf("in place: n=%d files=%v", n, files)
	}
	got, err = e.s.Unmapped(e.ctx)
	e.must(err)
	if len(got) != 2 {
		t.Errorf("tracked folder still unmapped: %+v", got)
	}
}

func TestDeleteBookKeepsSharedAndOutsideFiles(t *testing.T) {
	e := newEnv(t)
	bookID, mediaID := e.add("The Hobbit", model.MediaEbook)
	_, otherID := e.add("Silmarillion", model.MediaEbook)
	_, err := e.s.ImportDownload(e.ctx, mediaID, e.write(filepath.Join(e.downloads, "a.epub"), "a"))
	e.must(err)
	m, err := e.st.GetMedia(e.ctx, mediaID)
	e.must(err)
	neighbour := e.write(filepath.Join(m.Path, "other.epub"), "o")
	e.must(e.st.UpsertFile(e.ctx, &store.MediaFile{MediaID: otherID, Path: neighbour, Format: "epub"}))

	e.must(e.s.DeleteBook(e.ctx, bookID, true))
	if !exists(neighbour) || exists(filepath.Join(m.Path, "The Hobbit - J.R.R. Tolkien.epub")) {
		t.Errorf("wrong files deleted")
	}
}

func TestManualImportRejectsUnsafePaths(t *testing.T) {
	e := newEnv(t)
	e.mode("move")
	_, mediaID := e.add("The Hobbit", model.MediaEbook)
	book := e.write(filepath.Join(e.ebooks, "Someone", "Else", "else.epub"), "e")
	e.s.DataDir = filepath.Join(filepath.Dir(e.ebooks), "data")
	private := e.write(filepath.Join(e.s.DataDir, "x", "x.epub"), "x")
	link := filepath.Join(filepath.Dir(e.ebooks), "link")
	e.must(os.Symlink(filepath.Dir(e.ebooks), link))

	for _, path := range []string{"/", filepath.Dir(e.ebooks), e.ebooks, e.audio, link, filepath.Dir(private)} {
		if n, err := e.s.ManualImport(e.ctx, path, mediaID); err == nil {
			t.Errorf("import of %s accepted (%d files)", path, n)
		}
	}
	if !exists(book) || !exists(private) {
		t.Error("files were moved")
	}
}

func TestImportRejectsFilesOfAnotherMedia(t *testing.T) {
	e := newEnv(t)
	e.mode("move")
	_, ownerID := e.add("The Hobbit", model.MediaEbook)
	_, otherID := e.add("Silmarillion", model.MediaEbook)
	_, err := e.s.ImportDownload(e.ctx, ownerID, e.write(filepath.Join(e.downloads, "a.epub"), "a"))
	e.must(err)
	m, err := e.st.GetMedia(e.ctx, ownerID)
	e.must(err)
	owned := filepath.Join(m.Path, "The Hobbit - J.R.R. Tolkien.epub")
	link := filepath.Join(filepath.Dir(e.ebooks), "link")
	e.must(os.Symlink(m.Path, link))

	for _, path := range []string{owned, m.Path, link} {
		if _, err := e.s.ManualImport(e.ctx, path, otherID); err == nil {
			t.Errorf("manual import of %s accepted", path)
		}
		if _, err := e.s.ImportDownload(e.ctx, otherID, path); err == nil {
			t.Errorf("download import of %s accepted", path)
		}
	}
	if !exists(owned) || len(e.relFiles(ownerID)) != 1 {
		t.Error("the owner lost its file")
	}
}

func TestDeleteBookKeepsUntrackedContent(t *testing.T) {
	e := newEnv(t)
	bookID, mediaID := e.add("The Hobbit", model.MediaAudiobook)
	dl := filepath.Join(e.downloads, "a")
	e.write(filepath.Join(dl, "1.mp3"), "1")
	_, err := e.s.ImportDownload(e.ctx, mediaID, dl)
	e.must(err)
	m, err := e.st.GetMedia(e.ctx, mediaID)
	e.must(err)
	sibling := e.write(filepath.Join(m.Path, "Extras", "notes.txt"), "n")

	e.must(e.s.DeleteBook(e.ctx, bookID, true))
	if !exists(sibling) || exists(filepath.Join(m.Path, "The Hobbit - J.R.R. Tolkien.mp3")) {
		t.Error("wrong files deleted")
	}
}

func TestDeleteFileOutsideRootKeepsDiskFile(t *testing.T) {
	e := newEnv(t)
	_, mediaID := e.add("The Hobbit", model.MediaEbook)
	outside := e.write(filepath.Join(e.downloads, "kept", "a.epub"), "a")
	e.must(e.st.SetMediaLocation(e.ctx, mediaID, 0, filepath.Dir(outside), store.MediaAvailable))
	f := store.MediaFile{MediaID: mediaID, Path: outside, Format: "epub"}
	e.must(e.st.UpsertFile(e.ctx, &f))

	e.must(e.s.DeleteFile(e.ctx, f.ID))
	m, err := e.st.GetMedia(e.ctx, mediaID)
	e.must(err)
	if !exists(outside) || len(e.relFiles(mediaID)) != 0 || m.Status != store.MediaMissing {
		t.Errorf("disk=%v files=%v status=%s", exists(outside), e.relFiles(mediaID), m.Status)
	}
}

func TestServe(t *testing.T) {
	e := newEnv(t)
	_, mediaID := e.add("Émile", model.MediaAudiobook)
	dl := filepath.Join(e.downloads, "a")
	e.write(filepath.Join(dl, "1.mp3"), "one")
	_, err := e.s.ImportDownload(e.ctx, mediaID, dl)
	e.must(err)

	get := func(rangeHeader string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if rangeHeader != "" {
			r.Header.Set("Range", rangeHeader)
		}
		w := httptest.NewRecorder()
		e.s.ServeMedia(w, r, mediaID)
		return w
	}
	w := get("bytes=1-")
	cd := w.Header().Get("Content-Disposition")
	want := `attachment; filename="_mile - J.R.R. Tolkien.mp3"; filename*=UTF-8''%C3%89mile%20-%20J.R.R.%20Tolkien.mp3`
	if w.Code != http.StatusPartialContent || w.Body.String() != "ne" || cd != want {
		t.Fatalf("single: %d %q %q", w.Code, w.Body, cd)
	}

	e.write(filepath.Join(dl, "2.mp3"), "two")
	_, err = e.s.ImportDownload(e.ctx, mediaID, dl)
	e.must(err)
	w = get("")
	if w.Code != http.StatusOK || w.Header().Get("Content-Length") != "" ||
		!strings.Contains(w.Header().Get("Content-Disposition"), "%28Audiobook%29.zip") {
		t.Fatalf("zip headers: %d %v", w.Code, w.Header())
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	e.must(err)
	var entries []string
	for _, f := range zr.File {
		rc, err := f.Open()
		e.must(err)
		data, err := io.ReadAll(rc)
		e.must(err)
		rc.Close()
		if f.Method != zip.Store {
			t.Errorf("%s is compressed", f.Name)
		}
		entries = append(entries, f.Name+"="+string(data))
	}
	wantEntries := []string{"Émile - J.R.R. Tolkien - Part 1.mp3=one", "Émile - J.R.R. Tolkien - Part 2.mp3=two"}
	if !slices.Equal(entries, wantEntries) {
		t.Errorf("entries = %q", entries)
	}

	missing := httptest.NewRecorder()
	e.s.ServeFile(missing, httptest.NewRequest(http.MethodGet, "/", nil), 999)
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), `"error"`) {
		t.Errorf("missing: %d %q", missing.Code, missing.Body)
	}
}
