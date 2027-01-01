package api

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
	"strconv"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/imagecache"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func writeTestEPUB(t *testing.T, path, text string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range [][2]string{
		{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`},
		{"content.opf", `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata/><manifest><item id="c" href="c.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c"/></spine></package>`},
		{"c.xhtml", `<?xml version="1.0" encoding="utf-8"?><html xmlns="http://www.w3.org/1999/xhtml"><head><title>c</title></head><body><p>` + text + `</p></body></html>`},
	} {
		w, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, e[1])
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// koboAdd puts a book with one file of the given name into the library.
func koboAdd(f *coreFixture, id, title, path string) (bookID int64, file store.MediaFile) {
	f.t.Helper()
	ctx := context.Background()
	w := seriesWork(id, title, "1")
	bookID, err := f.srv.Library.AddBook(ctx, &w, []model.MediaType{model.MediaEbook}, true)
	if err != nil {
		f.t.Fatal(err)
	}
	media, err := f.st.GetBookMedia(ctx, bookID, model.MediaEbook)
	if err != nil {
		f.t.Fatal(err)
	}
	format := strings.TrimPrefix(filepath.Ext(path), ".")
	file = store.MediaFile{MediaID: media.ID, Path: path, Format: format, Size: 1000}
	if err := f.st.UpsertFile(ctx, &file); err != nil {
		f.t.Fatal(err)
	}
	return bookID, file
}

// koboShelve sets the status of a book on the signed-in user's watchlist, or
// takes it off with status "".
func koboShelve(f *coreFixture, cookie *http.Cookie, foreignID string, status model.ShelfStatus) {
	f.t.Helper()
	if status == "" {
		f.call(cookie, "DELETE", "me/shelf/"+foreignID, "", http.StatusNoContent)
		return
	}
	f.call(cookie, "PUT", "me/shelf/"+foreignID, `{"status":"`+string(status)+`"}`, http.StatusOK)
}

// koboDevice adds a device and returns the path of its endpoint.
func koboDevice(f *coreFixture, cookie *http.Cookie) (int64, string) {
	f.t.Helper()
	d := decodeBody[model.KoboDeviceCreatedDTO](f.t, f.call(cookie, "POST", "kobo/devices", `{"name":"Libra"}`, http.StatusCreated))
	_, rest, ok := strings.Cut(d.APIEndpoint, "://example.com")
	if !ok || !strings.HasPrefix(rest, "/kobo/") {
		f.t.Fatalf("apiEndpoint = %q", d.APIEndpoint)
	}
	return d.ID, rest
}

func koboCall(f *coreFixture, method, path, token string, want int) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(method, path, nil)
	if token != "" {
		r.Header.Set(koboSyncHeader, token)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != want {
		f.t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, want)
	}
	return w
}

// koboSync syncs and returns "new:Title", "changed:Title" or "removed:Title"
// per item, with the token to send next.
func koboSync(f *coreFixture, endpoint, token string) (got []string, items []koboItem, next string) {
	f.t.Helper()
	w := koboCall(f, "GET", endpoint+"/v1/library/sync", token, http.StatusOK)
	items = decodeBody[[]koboItem](f.t, w)
	got = []string{}
	for _, i := range items {
		switch {
		case i.NewEntitlement != nil:
			got = append(got, "new:"+i.NewEntitlement.BookMetadata.Title)
		case i.ChangedEntitlement.BookEntitlement.IsRemoved:
			got = append(got, "removed:"+i.ChangedEntitlement.BookMetadata.Title)
		default:
			got = append(got, "changed:"+i.ChangedEntitlement.BookMetadata.Title)
		}
	}
	return got, items, w.Header().Get(koboSyncHeader)
}

func TestKoboSync(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	user, cookie := f.user(1, model.PermDownload)
	dir := t.TempDir()
	dune, duneFile := koboAdd(f, "ol:OL1W", "Dune", filepath.Join(dir, "Dune.epub"))
	koboAdd(f, "ol:OL2W", "Messiah", filepath.Join(dir, "Messiah.mobi"))
	koboShelve(f, cookie, "ol:OL1W", model.ShelfWant)
	koboShelve(f, cookie, "ol:OL2W", model.ShelfWant)
	id, endpoint := koboDevice(f, cookie)

	want := func(got []string, expected ...string) {
		t.Helper()
		if strings.Join(got, ",") != strings.Join(expected, ",") {
			t.Fatalf("synced %v, want %v", got, expected)
		}
	}
	got, items, first := koboSync(f, endpoint, "")
	want(got, "new:Dune") // no EPUB, no Messiah
	m := items[0].NewEntitlement.BookMetadata
	if state := items[0].NewEntitlement.ReadingState; state == nil || state.EntitlementId != m.RevisionId || state.StatusInfo.Status != "ReadyToRead" {
		t.Fatalf("reading state = %+v", state)
	}
	if len(m.Contributors) != 1 || m.Series == nil || m.DownloadUrls[0].Format != "KEPUB" ||
		m.DownloadUrls[0].Url != "http://example.com"+endpoint+"/download/"+m.RevisionId {
		t.Fatalf("metadata = %+v", m)
	}
	// The response was lost: the device still has no token of ours, or an old one.
	got, _, _ = koboSync(f, endpoint, "")
	want(got, "new:Dune")
	got, _, again := koboSync(f, endpoint, first)
	want(got)
	if again != first {
		t.Fatalf("token moved from %q to %q with nothing sent", first, again)
	}

	duneFile.Size = 2000
	if err := f.st.UpsertFile(ctx, &duneFile); err != nil {
		t.Fatal(err)
	}
	got, _, second := koboSync(f, endpoint, first)
	want(got, "changed:Dune")
	// Lost change: the old token brings it again.
	got, _, _ = koboSync(f, endpoint, first)
	want(got, "changed:Dune")

	// Removal from the library, a lost response included.
	if err := f.st.DeleteBook(ctx, dune); err != nil {
		t.Fatal(err)
	}
	got, _, _ = koboSync(f, endpoint, second)
	want(got, "removed:Dune")
	got, _, third := koboSync(f, endpoint, second)
	want(got, "removed:Dune")
	got, _, _ = koboSync(f, endpoint, third)
	want(got)

	// Added again it is the same book; deleted on the device it stays away.
	koboAdd(f, "ol:OL1W", "Dune", filepath.Join(dir, "Dune2.epub"))
	got, items, fourth := koboSync(f, endpoint, third)
	want(got, "new:Dune")
	if items[0].NewEntitlement.BookEntitlement.Id != m.RevisionId {
		t.Fatal("identity changed")
	}
	koboCall(f, "DELETE", endpoint+"/v1/library/"+m.RevisionId, "", http.StatusNoContent)
	got, _, _ = koboSync(f, endpoint, fourth)
	want(got)
	// A reset device gets everything again.
	got, _, _ = koboSync(f, endpoint, "")
	want(got, "new:Dune")

	devices := decodeBody[[]model.KoboDeviceDTO](t, f.call(cookie, "GET", "kobo/devices", "", http.StatusOK))
	if len(devices) != 1 || devices[0].LastSyncAt == nil {
		t.Fatalf("devices = %+v", devices)
	}

	// Downloads by the device are not statistics.
	writeTestEPUB(t, filepath.Join(dir, "Dune2.epub"), "Spice.")
	koboCall(f, "GET", endpoint+"/download/"+m.RevisionId, "", http.StatusOK)
	var events int
	if err := f.st.DB.QueryRow(`SELECT COUNT(*) FROM download_events`).Scan(&events); err != nil || events != 0 {
		t.Fatalf("download events = %d, %v", events, err)
	}

	// Another user cannot remove the device; the owner can, and it stops working.
	_, other := f.user(2, model.PermDownload)
	path := "kobo/devices/" + strconv.FormatInt(id, 10)
	f.call(other, "DELETE", path, "", http.StatusNotFound)
	user.Permissions = model.PermRequest
	if err := f.st.UpdateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	koboCall(f, "GET", endpoint+"/v1/library/sync", "", http.StatusForbidden)
	f.call(cookie, "DELETE", path, "", http.StatusNoContent)
	koboCall(f, "GET", endpoint+"/v1/library/sync", "", http.StatusUnauthorized)
}

func TestKoboSyncFollowsReadingList(t *testing.T) {
	f := newCoreFixture(t)
	_, cookie := f.user(1, model.PermDownload)
	_, other := f.user(2, model.PermDownload)
	dir := t.TempDir()
	koboAdd(f, "ol:OL1W", "Dune", filepath.Join(dir, "Dune.epub"))
	koboAdd(f, "ol:OL2W", "Messiah", filepath.Join(dir, "Messiah.epub"))
	deviceID, endpoint := koboDevice(f, cookie)
	sync := func(token string, expected ...string) ([]koboItem, string) {
		t.Helper()
		got, items, next := koboSync(f, endpoint, token)
		if strings.Join(got, ",") != strings.Join(expected, ",") {
			t.Fatalf("synced %v, want %v", got, expected)
		}
		return items, next
	}

	// Only the owner's list counts.
	koboShelve(f, other, "ol:OL1W", model.ShelfWant)
	_, token := sync("")
	koboShelve(f, cookie, "ol:OL1W", model.ShelfWant)
	koboShelve(f, cookie, "ol:OL2W", model.ShelfFinished)
	items, token := sync(token, "new:Dune")
	duneID := items[0].NewEntitlement.BookMetadata.RevisionId
	download := endpoint + "/download/" + duneID

	koboShelve(f, cookie, "ol:OL1W", model.ShelfReading)
	_, token = sync(token)
	koboShelve(f, cookie, "ol:OL2W", model.ShelfReading)
	_, token = sync(token, "new:Messiah")

	// Finished or taken off the list, a book leaves the device and cannot be
	// fetched; back on the list it returns.
	koboShelve(f, cookie, "ol:OL1W", model.ShelfFinished)
	koboShelve(f, cookie, "ol:OL2W", "")
	_, token = sync(token, "removed:Dune", "removed:Messiah")
	koboCall(f, "GET", download, "", http.StatusNotFound)
	koboShelve(f, cookie, "ol:OL1W", model.ShelfWant)
	_, token = sync(token, "new:Dune")

	// A device that keeps finished books gets them back; only its owner can
	// change that.
	path := "kobo/devices/" + strconv.FormatInt(deviceID, 10)
	f.call(other, "PUT", path, `{"keepFinished":true}`, http.StatusNotFound)
	koboShelve(f, cookie, "ol:OL1W", model.ShelfFinished)
	koboShelve(f, cookie, "ol:OL2W", model.ShelfFinished)
	_, token = sync(token, "removed:Dune")
	d := decodeBody[model.KoboDeviceDTO](t, f.call(cookie, "PUT", path, `{"keepFinished":true}`, http.StatusOK))
	if !d.KeepFinished {
		t.Fatalf("device = %+v", d)
	}
	_, token = sync(token, "new:Dune", "new:Messiah")
	koboCall(f, "GET", endpoint+"/v1/library/"+duneID+"/metadata", "", http.StatusOK)
	f.call(cookie, "PUT", path, `{"keepFinished":false}`, http.StatusOK)
	sync(token, "removed:Dune", "removed:Messiah")
}

func TestKoboPaging(t *testing.T) {
	var lib []store.KoboLibraryBook
	for i := range 2*koboBatch + 5 {
		lib = append(lib, store.KoboLibraryBook{MediaID: int64(i + 1), ForeignID: strconv.Itoa(i), Title: strconv.Itoa(i)})
	}
	sent := map[string]store.KoboBook{}
	have := map[string]bool{}
	ack := int64(0)
	sync := func(lib []store.KoboLibraryBook, lost bool) (n int, more bool) {
		var rows []store.KoboBook
		for _, r := range sent {
			rows = append(rows, r)
		}
		items, changed, more := koboPlan("http://h/kobo/t", ack, lib, rows)
		for _, r := range changed {
			sent[r.UUID] = r
		}
		if !lost && len(items) > 0 {
			ack++
			for _, r := range changed {
				have[r.UUID] = true
			}
		}
		return len(items), more
	}
	if n, more := sync(lib, false); n != koboBatch || !more {
		t.Fatalf("first batch = %d, %v", n, more)
	}
	sync(lib, true)
	// New books before the lost batch must not push lost books out of the next one.
	var front []store.KoboLibraryBook
	for i := range koboBatch {
		front = append(front, store.KoboLibraryBook{MediaID: int64(1000 + i), ForeignID: "f" + strconv.Itoa(i)})
	}
	grown := append(front, lib...)
	for {
		if _, more := sync(grown, false); !more {
			break
		}
	}
	if len(have) != len(grown) {
		t.Fatalf("device has %d of %d books", len(have), len(grown))
	}
}

func TestKoboDownload(t *testing.T) {
	f := newCoreFixture(t)
	_, cookie := f.user(1, model.PermDownload)
	dir := t.TempDir()
	epub, kepubFile, broken := filepath.Join(dir, "Dune.epub"), filepath.Join(dir, "Messiah.kepub.epub"), filepath.Join(dir, "Children.epub")
	writeTestEPUB(t, epub, "A beginning is a delicate time.")
	writeTestEPUB(t, kepubFile, "Already converted.")
	if err := os.WriteFile(broken, []byte("not a zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	koboAdd(f, "ol:OL1W", "Dune", epub)
	koboAdd(f, "ol:OL2W", "Messiah", kepubFile)
	koboAdd(f, "ol:OL3W", "Children", broken)
	for _, id := range []string{"ol:OL1W", "ol:OL2W", "ol:OL3W"} {
		koboShelve(f, cookie, id, model.ShelfWant)
	}
	_, endpoint := koboDevice(f, cookie)
	_, items, _ := koboSync(f, endpoint, "")
	// Only the conversions write temporary files; shelving may start calibre,
	// which keeps its own folder there.
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	urls := map[string]string{}
	for _, i := range items {
		urls[i.NewEntitlement.BookMetadata.Title] = endpoint + "/download/" + i.NewEntitlement.BookMetadata.RevisionId
	}

	w := koboCall(f, "GET", urls["Dune"], "", http.StatusOK)
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	chapter, err := zr.Open("c.xhtml")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(chapter)
	if !strings.Contains(string(body), "koboSpan") || !strings.Contains(w.Header().Get("Content-Disposition"), "Dune.kepub.epub") {
		t.Errorf("not a KEPUB: %v %s", w.Header(), body)
	}
	original, err := os.ReadFile(kepubFile)
	if err != nil {
		t.Fatal(err)
	}
	if got := koboCall(f, "GET", urls["Messiah"], "", http.StatusOK).Body.Bytes(); !bytes.Equal(got, original) {
		t.Error("a KEPUB was changed")
	}
	koboCall(f, "GET", urls["Children"], "", http.StatusInternalServerError)
	koboCall(f, "GET", endpoint+"/download/unknown", "", http.StatusNotFound)
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Errorf("temporary files left: %v %v", left, err)
	}
}

func TestKoboProtocol(t *testing.T) {
	f := newCoreFixture(t)
	ctx := context.Background()
	images := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("\xff\xd8\xff\xe0cover"))
	}))
	t.Cleanup(images.Close)
	f.srv.Images = imagecache.New(f.st, nil, imagecache.Options{
		Dir: t.TempDir(), Origins: func() []string { return []string{images.URL} },
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	var logs bytes.Buffer
	f.srv.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	f.srv.Config.URLBase = "/books"
	f.handler = f.srv.Handler()

	_, cookie := f.user(1, model.PermDownload)
	bookID, _ := koboAdd(f, "ol:OL1W", "Dune", filepath.Join(t.TempDir(), "Dune.epub"))
	if _, err := f.st.DB.ExecContext(ctx, `UPDATE books SET cover_url = ? WHERE id = ?`, images.URL+"/c.jpg", bookID); err != nil {
		t.Fatal(err)
	}
	general, err := f.st.General(ctx)
	if err != nil {
		t.Fatal(err)
	}
	general.ApplicationURL = "https://example.com/books/"
	if err := f.st.SetGeneral(ctx, general); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest("POST", "/books/api/v1/kobo/devices", strings.NewReader(`{"name":"Libra"}`))
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	d := decodeBody[model.KoboDeviceCreatedDTO](t, w)
	token, ok := strings.CutPrefix(d.APIEndpoint, "https://example.com/books/kobo/")
	if !ok || token == "" {
		t.Fatalf("apiEndpoint = %q", d.APIEndpoint)
	}
	endpoint := "/books/kobo/" + token
	shelve := httptest.NewRequest("PUT", "/books/api/v1/me/shelf/ol:OL1W", strings.NewReader(`{"status":"want"}`))
	shelve.AddCookie(cookie)
	shelved := httptest.NewRecorder()
	if f.handler.ServeHTTP(shelved, shelve); shelved.Code != http.StatusOK {
		t.Fatalf("shelving = %d %s", shelved.Code, shelved.Body)
	}

	init := koboCall(f, "GET", endpoint+"/v1/initialization", "", http.StatusOK)
	res := decodeBody[struct{ Resources map[string]any }](t, init)
	if res.Resources["library_sync"] != d.APIEndpoint+"/v1/library/sync" || init.Header().Get("x-kobo-apitoken") == "" ||
		res.Resources["user_wishlist"] == nil {
		t.Errorf("resources = %v", res.Resources)
	}
	_, items, _ := koboSync(f, endpoint, "not-ours")
	id := items[0].NewEntitlement.BookMetadata.CoverImageId
	cover := koboCall(f, "GET", endpoint+"/images/"+id+"/600/800/false/image.jpg", "", http.StatusOK)
	if !strings.HasSuffix(cover.Body.String(), "cover") {
		t.Errorf("cover = %q", cover.Body)
	}
	koboCall(f, "GET", endpoint+"/v1/library/"+id+"/metadata", "", http.StatusOK)
	koboCall(f, "PUT", endpoint+"/v1/library/"+id+"/state", "", http.StatusOK)
	koboCall(f, "POST", endpoint+"/v1/auth/device", "", http.StatusOK)
	koboCall(f, "POST", endpoint+"/v1/analytics/event", "", http.StatusOK)
	koboCall(f, "GET", "/books/kobo/wrong/v1/library/sync", "", http.StatusUnauthorized)
	if strings.Contains(logs.String(), token) || !strings.Contains(logs.String(), "/books/kobo/…/v1/library/sync") {
		t.Errorf("token in log, or request not logged:\n%s", logs.String())
	}
}
