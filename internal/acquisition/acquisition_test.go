package acquisition

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const hash = "0123456789abcdef0123456789abcdef01234567"

type fixture struct {
	t     *testing.T
	ctx   context.Context
	st    *store.Store
	s     *Service
	media store.BookMedia
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	f := &fixture{t: t, ctx: context.Background(), st: store.New(conn)}
	f.s = New(f.st, nil, &http.Client{}, slog.New(slog.DiscardHandler))
	book := store.Book{ForeignID: "ol:1", Title: "Project Hail Mary", Authors: []model.AuthorRef{{Name: "Andy Weir"}}}
	f.must(f.st.UpsertBook(f.ctx, &book))
	f.media = store.BookMedia{BookID: book.ID, MediaType: model.MediaEbook, Monitored: true}
	f.must(f.st.CreateMedia(f.ctx, &f.media))
	return f
}

func (f *fixture) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) status() store.MediaState {
	f.t.Helper()
	m, err := f.st.GetMedia(f.ctx, f.media.ID)
	f.must(err)
	return m.Status
}

// transmission is a fake Transmission RPC server holding the added torrents.
type transmission struct {
	mu       sync.Mutex
	torrents []map[string]any
	added    []map[string]any // torrent-add arguments
}

func (f *fixture) transmission(row store.DownloadClient) *transmission {
	f.t.Helper()
	tr := &transmission{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method    string         `json:"method"`
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		tr.mu.Lock()
		defer tr.mu.Unlock()
		args := map[string]any{}
		switch req.Method {
		case "torrent-add":
			tr.added = append(tr.added, req.Arguments)
			args["torrent-added"] = map[string]any{"hashString": hash}
		case "torrent-get":
			args["torrents"] = tr.torrents
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": args})
	}))
	f.t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	f.must(err)
	row.Name, row.Kind, row.Host, row.Enabled = "tr", "transmission", u.Hostname(), true
	row.Port, err = strconv.Atoi(u.Port())
	f.must(err)
	f.must(f.st.CreateDownloadClient(f.ctx, &row))
	return tr
}

func TestSearchRejectsAndSorts(t *testing.T) {
	f := newFixture(t)
	release := func(guid, title, protocol string, seeders int) map[string]any {
		return map[string]any{
			"guid": guid, "title": title, "protocol": protocol, "seeders": seeders,
			"size": 2 << 20, "magnetUrl": "magnet:?xt=urn:btih:" + hash + "&dn=" + guid,
		}
	}
	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]any{
			release("german", "Andy Weir - Project Hail Mary GERMAN EPUB", "torrent", 500),
			release("pdf", "Andy Weir - Project Hail Mary PDF", "torrent", 90),
			release("few", "Andy Weir - Project Hail Mary (2021) EPUB", "torrent", 5),
			release("many", "Andy Weir - Project Hail Mary EPUB", "torrent", 80),
			release("blocked", "Andy Weir - Project Hail Mary retail EPUB", "torrent", 100),
			release("nzb", "Andy Weir - Project Hail Mary EPUB NZB", "usenet", 0),
			release("many", "Andy Weir - Project Hail Mary EPUB", "torrent", 80),
		})
	}))
	defer prowlarr.Close()
	broken := httptest.NewServer(http.NotFoundHandler())
	defer broken.Close()
	f.must(f.st.CreateIndexer(f.ctx, &store.Indexer{Name: "ok", Kind: "prowlarr", BaseURL: prowlarr.URL, Enabled: true}))
	f.must(f.st.CreateIndexer(f.ctx, &store.Indexer{Name: "broken", Kind: "prowlarr", BaseURL: broken.URL, Enabled: true}))
	f.must(f.st.AddBlocklist(f.ctx, &store.BlocklistEntry{MediaID: f.media.ID, GUID: "blocked"}))

	got, err := f.s.Search(f.ctx, f.media.ID)
	f.must(err)
	var order []string
	var accepted []string
	for _, r := range got {
		order = append(order, r.GUID)
		if r.Accepted {
			accepted = append(accepted, r.GUID)
		}
	}
	// EPUB outranks PDF; within EPUB more seeders win.
	if want := []string{"many", "few", "pdf"}; !slices.Equal(accepted, want) || !slices.Equal(order[:3], want) {
		t.Fatalf("accepted %v, order %v", accepted, order)
	}
	if len(got) != 6 {
		t.Errorf("duplicate not removed: %v", order)
	}
}

func TestGrabLabelsDownload(t *testing.T) {
	f := newFixture(t)
	tr := f.transmission(store.DownloadClient{})
	id, err := f.s.Grab(f.ctx, f.media.ID, model.Release{
		GUID: "g", Title: "Release", Indexer: "idx", Protocol: "torrent", Size: 42,
		MagnetURL: "magnet:?xt=urn:btih:" + hash,
	})
	f.must(err)

	if labels, _ := tr.added[0]["labels"].([]any); len(labels) != 1 || labels[0] != "bookarr" {
		t.Errorf("labels = %v", tr.added[0]["labels"])
	}
	d, err := f.st.GetDownload(f.ctx, id)
	f.must(err)
	if d.ClientItemID != hash || d.Status != model.DownloadQueued || d.MediaID != f.media.ID || d.GUID != "g" || d.Size != 42 {
		t.Errorf("download = %+v", d)
	}
	if got := f.status(); got != store.MediaDownloading {
		t.Errorf("media status = %s", got)
	}
}

type fakeImporter struct {
	importer
	paths []string
}

func (i *fakeImporter) ImportDownload(_ context.Context, _ int64, path string) (int, error) {
	i.paths = append(i.paths, path)
	return 1, nil
}

func TestPollQueueImportsCompleted(t *testing.T) {
	f := newFixture(t)
	importer := &fakeImporter{}
	f.s.lib = importer
	tr := f.transmission(store.DownloadClient{RemotePath: "/downloads/", LocalPath: "/mnt/data"})
	id, err := f.s.Grab(f.ctx, f.media.ID, model.Release{Title: "r", Protocol: "torrent", MagnetURL: "magnet:?xt=urn:btih:" + hash})
	f.must(err)
	user := store.User{PlexID: 1}
	f.must(f.st.CreateUser(f.ctx, &user))
	request := store.Request{BookID: f.media.BookID, MediaType: model.MediaEbook, Status: model.RequestApproved, RequestedBy: user.ID}
	f.must(f.st.CreateRequest(f.ctx, &request))
	tr.torrents = []map[string]any{{
		"hashString": hash, "name": "Book", "status": 6, "percentDone": 1,
		"downloadDir": "/downloads/books", "labels": []string{"bookarr"},
	}}

	f.must(f.s.PollQueue(f.ctx))
	f.must(f.s.PollQueue(f.ctx)) // an imported download is not imported again

	if want := []string{filepath.Join("/mnt/data", "books", "Book")}; !slices.Equal(importer.paths, want) {
		t.Errorf("imported %v, want %v", importer.paths, want)
	}
	d, err := f.st.GetDownload(f.ctx, id)
	f.must(err)
	if d.Status != model.DownloadImported || d.ImportedAt == nil {
		t.Errorf("download = %+v", d)
	}
	got, err := f.st.GetRequest(f.ctx, request.ID)
	f.must(err)
	if got.Status != model.RequestApproved {
		t.Errorf("request status = %s; the library owns that transition", got.Status)
	}
}

// grab starts one download of the fixture's media.
func (f *fixture) grab() int64 {
	f.t.Helper()
	id, err := f.s.Grab(f.ctx, f.media.ID, model.Release{
		GUID: "g", Title: "r", Protocol: "torrent", MagnetURL: "magnet:?xt=urn:btih:" + hash,
	})
	f.must(err)
	return id
}

func (f *fixture) download(id int64) *store.Download {
	f.t.Helper()
	d, err := f.st.GetDownload(f.ctx, id)
	f.must(err)
	return d
}

func (f *fixture) approvedRequest() int64 {
	f.t.Helper()
	user := store.User{PlexID: 1}
	f.must(f.st.CreateUser(f.ctx, &user))
	r := store.Request{BookID: f.media.BookID, MediaType: model.MediaEbook, Status: model.RequestApproved, RequestedBy: user.ID}
	f.must(f.st.CreateRequest(f.ctx, &r))
	return r.ID
}

func TestSearchHidesLinksAndGrabCached(t *testing.T) {
	f := newFixture(t)
	f.transmission(store.DownloadClient{})
	magnet := "magnet:?xt=urn:btih:" + hash
	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]any{map[string]any{
			"title": "Andy Weir - Project Hail Mary EPUB", "protocol": "torrent", "seeders": 5, "size": 2 << 20,
			"magnetUrl": magnet, // no guid: the indexer package falls back to the link
		}})
	}))
	defer prowlarr.Close()
	f.must(f.st.CreateIndexer(f.ctx, &store.Indexer{Name: "ok", Kind: "prowlarr", BaseURL: prowlarr.URL, Enabled: true}))
	now := time.Now()
	f.s.now = func() time.Time { return now }

	got, err := f.s.Search(f.ctx, f.media.ID)
	f.must(err)
	if len(got) != 1 {
		t.Fatalf("results = %+v", got)
	}
	r := got[0]
	if r.DownloadURL != "" || r.MagnetURL != "" || r.GUID == "" || strings.Contains(r.GUID+r.InfoURL, "magnet:") {
		t.Fatalf("release leaks its link: %+v", r.Release)
	}
	if _, err := f.s.GrabCached(f.ctx, f.media.ID+1, r.IndexerID, r.GUID); !errors.Is(err, ErrReleaseExpired) {
		t.Errorf("other media: err = %v", err)
	}
	id, err := f.s.GrabCached(f.ctx, f.media.ID, r.IndexerID, r.GUID)
	f.must(err)
	if d := f.download(id); d.ClientItemID != hash {
		t.Errorf("download = %+v", d)
	}
	now = now.Add(releaseTTL + time.Second)
	if _, err := f.s.GrabCached(f.ctx, f.media.ID, r.IndexerID, r.GUID); !errors.Is(err, ErrReleaseExpired) {
		t.Errorf("expired: err = %v", err)
	}
}

func TestPollQueueFailsVanished(t *testing.T) {
	f := newFixture(t)
	f.transmission(store.DownloadClient{}) // reports no torrents
	id := f.grab()
	request := f.approvedRequest()

	for poll := 1; poll < vanishPolls; poll++ {
		f.must(f.s.PollQueue(f.ctx))
		if d := f.download(id); d.Status != model.DownloadQueued {
			t.Fatalf("status = %s after %d polls", d.Status, poll)
		}
	}
	f.must(f.s.PollQueue(f.ctx))

	d := f.download(id)
	if d.Status != model.DownloadFailed {
		t.Errorf("status = %s", d.Status)
	}
	blocked, err := f.st.MediaBlocklist(f.ctx, f.media.ID)
	f.must(err)
	if len(blocked) != 1 || blocked[0].GUID != "g" {
		t.Errorf("blocklist = %+v", blocked)
	}
	if got := f.status(); got != store.MediaMissing {
		t.Errorf("media status = %s", got)
	}
	// No indexer offers anything else, so the request fails with the reason.
	r, err := f.st.GetRequest(f.ctx, request)
	f.must(err)
	if r.Status != model.RequestFailed || r.Note != d.Error {
		t.Errorf("request = %s %q", r.Status, r.Note)
	}
}

func TestPollQueueKeepsRelabelled(t *testing.T) {
	f := newFixture(t)
	tr := f.transmission(store.DownloadClient{})
	id := f.grab()
	tr.torrents = []map[string]any{{"hashString": hash, "status": 4, "percentDone": 0.5, "labels": []string{"other"}}}

	for range vanishPolls {
		f.must(f.s.PollQueue(f.ctx))
	}

	if d := f.download(id); d.Status != model.DownloadDownloading {
		t.Errorf("download = %+v", d)
	}
}

func TestPollQueueFailsStalled(t *testing.T) {
	f := newFixture(t)
	tr := f.transmission(store.DownloadClient{})
	id := f.grab()
	tr.torrents = []map[string]any{{"hashString": hash, "status": 4, "percentDone": 0.5, "labels": []string{"bookarr"}}}
	now := time.Now()
	f.s.now = func() time.Time { return now }

	f.must(f.s.PollQueue(f.ctx))
	now = now.Add(stallTimeout - time.Minute)
	f.must(f.s.PollQueue(f.ctx))
	if d := f.download(id); d.Status != model.DownloadDownloading {
		t.Fatalf("status = %s before the timeout", d.Status)
	}
	now = now.Add(time.Minute)
	f.must(f.s.PollQueue(f.ctx))
	if d := f.download(id); d.Status != model.DownloadFailed {
		t.Errorf("status = %s", d.Status)
	}
}

func TestPollQueueClientRemovedOrDisabled(t *testing.T) {
	f := newFixture(t)
	f.transmission(store.DownloadClient{})
	id := f.grab()
	row, err := f.st.GetDownloadClient(f.ctx, f.download(id).DownloadClientID)
	f.must(err)

	row.Enabled = false
	f.must(f.st.UpdateDownloadClient(f.ctx, row))
	f.must(f.s.PollQueue(f.ctx))
	if d := f.download(id); d.Status != model.DownloadQueued || d.Error != clientDisabled {
		t.Errorf("disabled: %s %q", d.Status, d.Error)
	}

	f.must(f.st.DeleteDownloadClient(f.ctx, row.ID))
	f.must(f.s.PollQueue(f.ctx))
	if d := f.download(id); d.Status != model.DownloadImportBlocked || d.Error != clientRemoved {
		t.Errorf("removed: %s %q", d.Status, d.Error)
	}
	blocked, err := f.st.MediaBlocklist(f.ctx, f.media.ID)
	f.must(err)
	if len(blocked) != 0 {
		t.Errorf("blocklist = %+v", blocked)
	}
}

// sabnzbd is a fake SABnzbd holding the uploaded job names and its history.
type sabnzbd struct {
	mu      sync.Mutex
	added   []string
	history []map[string]any
	deletes []string
}

func (f *fixture) sabnzbd(row store.DownloadClient) *sabnzbd {
	f.t.Helper()
	sab := &sabnzbd{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sab.mu.Lock()
		defer sab.mu.Unlock()
		q := r.URL.Query()
		out := map[string]any{}
		switch mode := q.Get("mode"); {
		case q.Get("name") == "delete":
			sab.deletes = append(sab.deletes, mode+" "+q.Get("value")+" "+q.Get("del_files"))
		case mode == "get_cats":
			out["categories"] = []string{"bookarr"}
		case mode == "addfile":
			sab.added = append(sab.added, r.FormValue("nzbname"))
			out["nzo_ids"] = []string{"SABnzbd_nzo_Ab1"}
		case mode == "history":
			out["history"] = map[string]any{"slots": sab.history}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	f.t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	f.must(err)
	row.Name, row.Kind, row.Host, row.APIKey, row.Enabled = "sab", "sabnzbd", u.Hostname(), "key", true
	row.Port, err = strconv.Atoi(u.Port())
	f.must(err)
	f.must(f.st.CreateDownloadClient(f.ctx, &row))
	return sab
}

// nzbRelease serves an NZB and returns a usenet release pointing at it.
func (f *fixture) nzbRelease() model.Release {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<nzb><file subject="s"/></nzb>`))
	}))
	f.t.Cleanup(srv.Close)
	return model.Release{GUID: "n", Title: "Usenet Release", Protocol: "usenet", DownloadURL: srv.URL}
}

func TestGrabRoutesByProtocol(t *testing.T) {
	f := newFixture(t)
	// The torrent client is preferred by priority, but cannot take NZBs.
	tr := f.transmission(store.DownloadClient{Priority: 1})
	sab := f.sabnzbd(store.DownloadClient{Priority: 2})

	id, err := f.s.Grab(f.ctx, f.media.ID, f.nzbRelease())
	f.must(err)
	if !slices.Equal(sab.added, []string{"Usenet Release"}) || len(tr.added) != 0 {
		t.Fatalf("sabnzbd %v, transmission %v", sab.added, tr.added)
	}
	if d := f.download(id); d.ClientItemID != "SABnzbd_nzo_Ab1" || d.Protocol != "usenet" {
		t.Errorf("download = %+v", d)
	}
	f.grab()
	if len(tr.added) != 1 || len(sab.added) != 1 {
		t.Errorf("torrent: sabnzbd %v, transmission %v", sab.added, tr.added)
	}
}

func TestUsenetRejectedOnlyWithoutClient(t *testing.T) {
	f := newFixture(t)
	f.transmission(store.DownloadClient{})
	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]any{map[string]any{
			"guid": "n", "title": "Andy Weir - Project Hail Mary EPUB", "protocol": "usenet", "size": 2 << 20,
			"downloadUrl": "http://indexer.invalid/n",
		}})
	}))
	defer prowlarr.Close()
	f.must(f.st.CreateIndexer(f.ctx, &store.Indexer{Name: "ok", Kind: "prowlarr", BaseURL: prowlarr.URL, Enabled: true}))

	got, err := f.s.Search(f.ctx, f.media.ID)
	f.must(err)
	if len(got) != 1 || !slices.Equal(got[0].Rejections, []string{noUsenetClient}) {
		t.Fatalf("without client: %+v", got)
	}
	if _, err := f.s.Grab(f.ctx, f.media.ID, got[0].Release); !errors.Is(err, ErrNoClient) {
		t.Errorf("grab: %v", err)
	}
	f.sabnzbd(store.DownloadClient{})
	got, err = f.s.Search(f.ctx, f.media.ID)
	f.must(err)
	if len(got) != 1 || !got[0].Accepted {
		t.Errorf("with client: %+v", got)
	}
}

func TestPollQueueImportsUsenet(t *testing.T) {
	f := newFixture(t)
	importer := &fakeImporter{}
	f.s.lib = importer
	sab := f.sabnzbd(store.DownloadClient{RemotePath: "/downloads", LocalPath: "/mnt/data", RemoveOnImport: true})
	id, err := f.s.Grab(f.ctx, f.media.ID, f.nzbRelease())
	f.must(err)
	slot := map[string]any{
		"nzo_id": "SABnzbd_nzo_Ab1", "status": "Extracting", "category": "bookarr", "storage": "/downloads/books/Book",
	}
	sab.history = []map[string]any{slot}

	f.must(f.s.PollQueue(f.ctx))
	if d := f.download(id); d.Status != model.DownloadDownloading || len(importer.paths) != 0 {
		t.Fatalf("imported while unpacking: %+v", d)
	}
	slot["status"] = "Completed"
	f.must(f.s.PollQueue(f.ctx))

	if want := []string{filepath.Join("/mnt/data", "books", "Book")}; !slices.Equal(importer.paths, want) {
		t.Errorf("imported %v, want %v", importer.paths, want)
	}
	if d := f.download(id); d.Status != model.DownloadImported {
		t.Errorf("download = %+v", d)
	}
	if want := []string{"queue SABnzbd_nzo_Ab1 1", "history SABnzbd_nzo_Ab1 1"}; !slices.Equal(sab.deletes, want) {
		t.Errorf("deletes = %q", sab.deletes)
	}
}
