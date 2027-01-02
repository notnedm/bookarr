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
	"github.com/notnedm/bookarr/internal/downloadclient"
	"github.com/notnedm/bookarr/internal/irc"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/parser"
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

	got, err := f.s.Search(f.ctx, f.media.ID, nil)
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

func TestSearchReportsFasterIndexersFirst(t *testing.T) {
	f := newFixture(t)
	serve := func(guid string, wait <-chan struct{}) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-wait:
			case <-r.Context().Done():
				return
			}
			_ = json.NewEncoder(w).Encode([]any{map[string]any{
				"guid": guid, "title": "Andy Weir - Project Hail Mary EPUB " + guid, "protocol": "torrent",
				"seeders": 5, "size": 2 << 20, "magnetUrl": "magnet:?xt=urn:btih:" + hash,
			}})
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	now, release := make(chan struct{}), make(chan struct{})
	close(now)
	// The slow indexer has the higher priority, so it sorts first once it answers.
	f.indexer(store.Indexer{Name: "slow", Kind: "prowlarr", BaseURL: serve("slow", release), Priority: 1})
	f.indexer(store.Indexer{Name: "fast", Kind: "prowlarr", BaseURL: serve("fast", now), Priority: 2})
	ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
	defer cancel()

	guids := func(releases []model.ReleaseDTO) (out []string) {
		for _, r := range releases {
			out = append(out, r.GUID)
		}
		return out
	}
	var partials [][]string
	got, err := f.s.Search(ctx, f.media.ID, func(releases []model.ReleaseDTO) {
		partials = append(partials, guids(releases))
		// Grabbable already, and handed out without its link.
		if c, err := f.s.cached(f.media.ID, releases[0].IndexerID, "fast"); err != nil || c.release.MagnetURL == "" {
			t.Errorf("partial result not cached: %v", err)
		}
		if releases[0].MagnetURL != "" {
			t.Errorf("partial result exposes its link")
		}
		close(release)
	})
	f.must(err)
	if len(partials) != 1 || !slices.Equal(partials[0], []string{"fast"}) {
		t.Errorf("partials = %v", partials)
	}
	if want := []string{"slow", "fast"}; !slices.Equal(guids(got), want) {
		t.Errorf("final = %v", guids(got))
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

// fakeIRC answers searches with fixed releases and records what it is asked.
type fakeIRC struct {
	mu       sync.Mutex
	releases []model.Release
	queries  []string
	added    []downloadclient.AddRequest
	config   irc.ClientConfig
}

func (f *fakeIRC) Search(_ context.Context, src irc.Source, query string) ([]model.Release, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	out := slices.Clone(f.releases)
	for i := range out {
		out[i].IndexerID, out[i].Indexer = src.IndexerID, src.Name
	}
	return out, nil
}

func (f *fakeIRC) Client(cfg irc.ClientConfig) downloadclient.Client {
	f.config = cfg
	return fakeDCC{irc: f}
}

type fakeDCC struct {
	downloadclient.Client
	irc *fakeIRC
}

func (c fakeDCC) Add(_ context.Context, req downloadclient.AddRequest) (string, error) {
	c.irc.added = append(c.irc.added, req)
	return "0123456789abcdef", nil
}

func ircRelease(guid, title string) model.Release {
	return model.Release{
		GUID: guid, Title: title, Protocol: "irc", Size: 2 << 20, Bot: "Bot", DownloadURL: "!Bot " + title,
	}
}

func (f *fixture) indexer(row store.Indexer) store.Indexer {
	f.t.Helper()
	row.Enabled = true
	f.must(f.st.CreateIndexer(f.ctx, &row))
	return row
}

func (f *fixture) ircIndexer(name string, priority int) store.Indexer {
	f.t.Helper()
	return f.indexer(store.Indexer{Name: name, Kind: "irc", Priority: priority, Categories: []int{7000, 7020},
		IRC: &model.IRCSource{Server: "irc.example.net", Channel: "#books"}})
}

func (f *fixture) client(row store.DownloadClient) store.DownloadClient {
	f.t.Helper()
	f.must(f.st.CreateDownloadClient(f.ctx, &row))
	return row
}

func rejections(releases []model.ReleaseDTO, guid string) []string {
	for _, r := range releases {
		if r.GUID == guid {
			return r.Rejections
		}
	}
	return []string{"release " + guid + " not found"}
}

func TestIRCSearchAndGrab(t *testing.T) {
	f := newFixture(t)
	bot := &fakeIRC{releases: []model.Release{
		ircRelease("irc:epub", "Andy Weir - Project Hail Mary.epub"),
		ircRelease("irc:rar", "Andy Weir - Project Hail Mary.epub.rar"),
	}}
	f.s.IRC = bot
	source := f.ircIndexer("channel", 1)
	// Not searched for ebooks.
	f.indexer(store.Indexer{Name: "audio only", Kind: "irc", Categories: []int{3030}})

	got, err := f.s.Search(f.ctx, f.media.ID, nil)
	f.must(err)
	if want := []string{"Project Hail Mary Andy Weir"}; !slices.Equal(bot.queries, want) {
		t.Fatalf("queries = %q", bot.queries)
	}
	if r := rejections(got, "irc:epub"); !slices.Equal(r, []string{"No IRC download client configured"}) {
		t.Errorf("without a client: %q", r)
	}
	if r := rejections(got, "irc:rar"); !slices.Contains(r, "RAR archives can't be unpacked") {
		t.Errorf("archive: %q", r)
	}

	client := f.client(store.DownloadClient{Name: "dcc", Kind: "irc", DownloadDir: "/data/irc", Enabled: true})
	got, err = f.s.Search(f.ctx, f.media.ID, nil)
	f.must(err)
	if r := rejections(got, "irc:epub"); len(r) != 0 {
		t.Fatalf("with a client: %q", r)
	}
	for _, r := range got {
		if r.DownloadURL != "" {
			t.Errorf("request line exposed: %q", r.DownloadURL)
		}
	}

	id, err := f.s.GrabCached(f.ctx, f.media.ID, source.ID, "irc:epub")
	f.must(err)
	want := downloadclient.IRCRequest{IndexerID: source.ID, Bot: "Bot", Line: "!Bot Andy Weir - Project Hail Mary.epub",
		File: "Andy Weir - Project Hail Mary.epub", Size: 2 << 20}
	if len(bot.added) != 1 || bot.added[0].IRC == nil || *bot.added[0].IRC != want {
		t.Fatalf("added = %+v", bot.added)
	}
	d, err := f.st.GetDownload(f.ctx, id)
	f.must(err)
	if d.Protocol != "irc" || d.DownloadClientID != client.ID || d.ClientItemID != "0123456789abcdef" {
		t.Errorf("download = %+v", d)
	}
	if bot.config.DownloadDir != "/data/irc" {
		t.Errorf("client config = %+v", bot.config)
	}
	src, err := bot.config.Source(f.ctx, source.ID)
	f.must(err)
	if src.Name != "channel" || src.Channel != "#books" {
		t.Errorf("source = %+v", src)
	}

	// A magnet added by hand never goes to the IRC client.
	_, err = f.s.AddManual(f.ctx, f.media.ID, ManualDownload{Magnet: "magnet:?xt=urn:btih:" + hash})
	if !errors.Is(err, ErrNoClient) {
		t.Errorf("manual magnet: %v", err)
	}
}

func TestIndexerPriorityBreaksScoreTies(t *testing.T) {
	f := newFixture(t)
	low, high := f.ircIndexer("low", 20), f.ircIndexer("high", 5)
	f.s.IRC = prioritySearch{&fakeIRC{}}
	got, err := f.s.Search(f.ctx, f.media.ID, nil)
	f.must(err)
	var order []int64
	for _, r := range got {
		order = append(order, r.IndexerID)
	}
	if want := []int64{high.ID, low.ID}; !slices.Equal(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
}

// Each bot's copy of a file stays listed, and blocklisting one leaves the others.
func TestIRCBotsAreSeparateSources(t *testing.T) {
	f := newFixture(t)
	a := ircRelease("irc:a", "Andy Weir - Project Hail Mary.epub")
	b := ircRelease("irc:b", a.Title)
	b.Bot = "Other"
	f.s.IRC = &fakeIRC{releases: []model.Release{a, b}}
	f.ircIndexer("channel", 1)
	f.client(store.DownloadClient{Name: "dcc", Kind: "irc", DownloadDir: "/data/irc", Enabled: true})
	f.must(f.st.AddBlocklist(f.ctx, &store.BlocklistEntry{MediaID: f.media.ID, GUID: a.GUID, SourceTitle: a.Title}))

	got, err := f.s.Search(f.ctx, f.media.ID, nil)
	f.must(err)
	if r := rejections(got, "irc:a"); !slices.Equal(r, []string{"Release is blocklisted"}) {
		t.Errorf("blocklisted bot: %q", r)
	}
	if r := rejections(got, "irc:b"); len(r) != 0 {
		t.Errorf("other bot: %q", r)
	}
}

// prioritySearch lists a different, equally good file on every indexer.
type prioritySearch struct{ *fakeIRC }

func (prioritySearch) Search(_ context.Context, src irc.Source, _ string) ([]model.Release, error) {
	r := ircRelease("irc:"+src.Name, "Andy Weir - Project Hail Mary.epub")
	r.IndexerID, r.Size = src.IndexerID, r.Size+src.IndexerID
	return []model.Release{r}, nil
}

func TestRequiredClient(t *testing.T) {
	f := newFixture(t)
	preferred := f.transmission(store.DownloadClient{Priority: 1})
	other := f.client(store.DownloadClient{Name: "nzb", Kind: "sabnzbd", Enabled: true})
	off := f.client(store.DownloadClient{Name: "off", Kind: "transmission"})
	release := model.Release{GUID: "g", Title: "Release", Protocol: "torrent", MagnetURL: "magnet:?xt=urn:btih:" + hash}

	for _, tc := range []struct {
		client int64
		want   string
	}{
		{off.ID, "Needs download client off, which is disabled"},
		{other.ID, "Needs download client nzb, which downloads usenet"},
	} {
		row := f.indexer(store.Indexer{Name: tc.want, Kind: "torznab", DownloadClientID: tc.client})
		release.IndexerID = row.ID
		_, err := f.s.Grab(f.ctx, f.media.ID, release)
		if !errors.Is(err, ErrNoClient) || !strings.HasSuffix(err.Error(), ": "+tc.want) {
			t.Errorf("Grab = %v, want %q", err, tc.want)
		}
		rules, err := f.s.releaseRules(f.ctx)
		f.must(err)
		if dto := rules.dto(release, parser.Decision{}, nil); !slices.Contains(dto.Rejections, tc.want) {
			t.Errorf("rejections = %q, want %q", dto.Rejections, tc.want)
		}
	}
	if len(preferred.added) != 0 {
		t.Fatal("a release went to a client its indexer does not allow")
	}

	// Deleting the required client does not free the releases for any other.
	f.must(f.st.DeleteDownloadClient(f.ctx, other.ID))
	row := f.indexer(store.Indexer{Name: "orphaned", Kind: "torznab", DownloadClientID: other.ID})
	f.must(f.st.DeleteDownloadClient(f.ctx, off.ID))
	stored, err := f.st.GetIndexer(f.ctx, row.ID)
	f.must(err)
	release.IndexerID = row.ID
	_, err = f.s.Grab(f.ctx, f.media.ID, release)
	if stored.DownloadClientID != other.ID || !errors.Is(err, ErrNoClient) || !strings.HasSuffix(err.Error(), "no longer exists") {
		t.Errorf("deleted client: id %d, %v", stored.DownloadClientID, err)
	}

	// The required client wins over a preferred one.
	required := f.transmission(store.DownloadClient{Priority: 50})
	clients, err := f.st.ListDownloadClients(f.ctx)
	f.must(err)
	row = f.indexer(store.Indexer{Name: "pinned", Kind: "torznab", DownloadClientID: clients[len(clients)-1].ID})
	release.IndexerID = row.ID
	_, err = f.s.Grab(f.ctx, f.media.ID, release)
	f.must(err)
	if len(required.added) != 1 || len(preferred.added) != 0 {
		t.Errorf("required got %d, preferred %d", len(required.added), len(preferred.added))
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

	got, err := f.s.Search(f.ctx, f.media.ID, nil)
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

	got, err := f.s.Search(f.ctx, f.media.ID, nil)
	f.must(err)
	if len(got) != 1 || !slices.Equal(got[0].Rejections, []string{noUsenetClient}) {
		t.Fatalf("without client: %+v", got)
	}
	if _, err := f.s.Grab(f.ctx, f.media.ID, got[0].Release); !errors.Is(err, ErrNoClient) {
		t.Errorf("grab: %v", err)
	}
	f.sabnzbd(store.DownloadClient{})
	got, err = f.s.Search(f.ctx, f.media.ID, nil)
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
