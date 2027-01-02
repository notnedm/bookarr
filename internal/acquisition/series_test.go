package acquisition

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// hungerGames is the trilogy in the library; books[0] is the fixture's media.
type hungerGames struct {
	*fixture
	series store.Series
	media  []store.BookMedia
}

func newHungerGames(t *testing.T) *hungerGames {
	t.Helper()
	h := &hungerGames{fixture: newFixture(t), series: store.Series{ForeignID: "name:hunger games|collins", Name: "The Hunger Games", AuthorName: "Suzanne Collins"}}
	for i, title := range []string{"The Hunger Games", "Catching Fire", "Mockingjay"} {
		book := store.Book{ForeignID: "ol:hg" + title, Title: title, Authors: []model.AuthorRef{{Name: "Suzanne Collins"}}}
		h.must(h.st.UpsertBook(h.ctx, &book))
		media := store.BookMedia{BookID: book.ID, MediaType: model.MediaEbook, Monitored: true}
		h.must(h.st.CreateMedia(h.ctx, &media))
		h.must(h.st.LinkBookSeries(h.ctx, book.ID, &h.series, []string{"1", "2", "3"}[i]))
		h.media = append(h.media, media)
	}
	return h
}

func (h *hungerGames) indexer(titles ...string) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		var out []any
		for _, title := range titles {
			out = append(out, map[string]any{
				"guid": title, "title": title, "protocol": "torrent", "seeders": 9, "size": 3 << 20,
				"magnetUrl": "magnet:?xt=urn:btih:" + hash + "&dn=x",
			})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	h.t.Cleanup(srv.Close)
	h.must(h.st.CreateIndexer(h.ctx, &store.Indexer{Name: "ok", Kind: "prowlarr", BaseURL: srv.URL, Enabled: true}))
}

func (h *hungerGames) statuses() []store.MediaState {
	out := make([]store.MediaState, len(h.media))
	for i, m := range h.media {
		got, err := h.st.GetMedia(h.ctx, m.ID)
		h.must(err)
		out[i] = got.Status
	}
	return out
}

func TestSearchSeriesCoverage(t *testing.T) {
	h := newHungerGames(t)
	h.transmission(store.DownloadClient{})
	const (
		trilogy = "Suzanne Collins - The Hunger Games Trilogy EPUB"
		span    = "The Hunger Games Books 2-3 EPUB"
		listed  = "Suzanne Collins - Catching Fire, Mockingjay, The Hunger Games EPUB"
		single  = "Suzanne Collins - Mockingjay EPUB"
		other   = "Suzanne Collins - Gregor the Overlander EPUB"
	)
	h.indexer(trilogy, span, listed, single, other)

	got, err := h.s.SearchSeries(h.ctx, h.series.ID, model.MediaEbook, nil)
	h.must(err)
	covered := map[string][]string{}
	for _, r := range got {
		var positions []string
		for _, b := range r.Books {
			positions = append(positions, b.Position)
		}
		covered[r.Title] = positions
		if r.Accepted != (r.Title != other) {
			t.Errorf("%s: accepted = %v %v", r.Title, r.Accepted, r.Rejections)
		}
		if r.IsPack != (r.Title != single && r.Title != other) {
			t.Errorf("%s: isPack = %v", r.Title, r.IsPack)
		}
	}
	want := map[string][]string{
		trilogy: {"1", "2", "3"}, span: {"2", "3"}, listed: {"1", "2", "3"}, single: {"3"}, other: nil,
	}
	if !maps.EqualFunc(covered, want, slices.Equal[[]string]) {
		t.Errorf("covered = %v", covered)
	}
}

func TestPackGrabAndRemove(t *testing.T) {
	h := newHungerGames(t)
	h.transmission(store.DownloadClient{})
	h.indexer("The Hunger Games Trilogy EPUB")
	got, err := h.s.SearchSeries(h.ctx, h.series.ID, model.MediaEbook, nil)
	h.must(err)
	id, err := h.s.GrabSeriesCached(h.ctx, h.series.ID, model.MediaEbook, got[0].IndexerID, got[0].GUID)
	h.must(err)

	d := h.download(id)
	all := []int64{h.media[0].ID, h.media[1].ID, h.media[2].ID}
	covered, err := h.st.DownloadMedia(h.ctx, []store.Download{*d})
	h.must(err)
	if d.MediaID != all[0] || !slices.Equal(covered[id], all) {
		t.Fatalf("download = %+v covers %v", d, covered[id])
	}
	downloading := []store.MediaState{store.MediaDownloading, store.MediaDownloading, store.MediaDownloading}
	if s := h.statuses(); !slices.Equal(s, downloading) {
		t.Errorf("statuses = %v", s)
	}
	// Every covered media counts as being downloaded.
	active, err := h.st.ActiveDownloadsByMediaIDs(h.ctx, all[2:])
	h.must(err)
	if active[all[2]].ID != id {
		t.Errorf("active = %v", active)
	}

	h.must(h.s.DetachMedia(h.ctx, id, all[0]))
	covered, err = h.st.DownloadMedia(h.ctx, []store.Download{*h.download(id)})
	h.must(err)
	if h.download(id).MediaID != all[1] || !slices.Equal(covered[id], all[1:]) || h.statuses()[0] != store.MediaMissing {
		t.Fatalf("after detach: %v, statuses %v", covered[id], h.statuses())
	}

	h.must(h.s.RemoveDownload(h.ctx, id, false, true))
	if s := h.statuses(); !slices.Equal(s, []store.MediaState{store.MediaMissing, store.MediaMissing, store.MediaMissing}) {
		t.Errorf("statuses after removal = %v", s)
	}
	for _, mediaID := range all[1:] {
		blocked, err := h.st.MediaBlocklist(h.ctx, mediaID)
		h.must(err)
		if len(blocked) != 1 {
			t.Errorf("media %d blocklist = %v", mediaID, blocked)
		}
	}
}

func TestDownloadEvents(t *testing.T) {
	f := newFixture(t)
	tr := f.transmission(store.DownloadClient{})
	hub := events.New()
	f.s.Events = hub
	ch, cancel := hub.Subscribe(1, model.PermManageLibrary)
	defer cancel()
	now := time.Now()
	f.s.now = func() time.Time { return now }

	next := func() string {
		select {
		case e := <-ch:
			b, err := json.Marshal(e.Data)
			f.must(err)
			return e.Type + " " + string(b)
		default:
			return ""
		}
	}
	var id int64
	expect := func(status string, progress float64) {
		t.Helper()
		want := ""
		if status != "" {
			want = fmt.Sprintf(`download.updated {"id":%d,"status":%q,"progress":%v,"mediaIds":[%d]}`, id, status, progress, f.media.ID)
		}
		if got := next(); got != want {
			t.Errorf("event = %q, want %q", got, want)
		}
	}
	poll := func(progress float64, after time.Duration) {
		now = now.Add(after)
		tr.torrents = []map[string]any{{"hashString": hash, "status": 4, "percentDone": progress, "labels": []string{"bookarr"}}}
		f.must(f.s.PollQueue(f.ctx))
	}

	id = f.grab()
	expect("queued", 0)
	poll(0.5, 0)
	expect("downloading", 0.5) // a new status is not throttled
	poll(0.6, time.Second)
	expect("", 0) // too soon
	poll(0.6, time.Second)
	expect("", 0) // unchanged rows are not saved
	poll(0.605, time.Second)
	expect("downloading", 0.605)
	poll(0.609, time.Minute)
	expect("", 0) // under one percent
	f.must(f.s.RemoveDownload(f.ctx, id, false, false))
	expect("removed", 0.609)
}

// A pack without a file for every book imports what it can and waits.
func TestPollQueuePartialPackBlocks(t *testing.T) {
	h := newHungerGames(t)
	dir := t.TempDir()
	books, content := filepath.Join(dir, "books"), filepath.Join(dir, "downloads", "Trilogy")
	for _, name := range []string{"The Hunger Games.epub", "Catching Fire.epub"} {
		h.must(os.MkdirAll(content, 0o755))
		h.must(os.WriteFile(filepath.Join(content, name), []byte(name), 0o644))
	}
	h.must(os.MkdirAll(books, 0o755))
	h.must(h.st.CreateRootFolder(h.ctx, &store.RootFolder{Path: books, MediaType: model.MediaEbook, IsDefault: true}))
	h.s.lib = library.New(h.st, nil, slog.New(slog.DiscardHandler))
	tr := h.transmission(store.DownloadClient{})
	id, err := h.s.grab(h.ctx, []int64{h.media[0].ID, h.media[1].ID, h.media[2].ID}, true,
		model.Release{Title: "r", Protocol: "torrent", MagnetURL: "magnet:?xt=urn:btih:" + hash})
	h.must(err)
	tr.torrents = []map[string]any{{
		"hashString": hash, "name": "Trilogy", "status": 6, "percentDone": 1,
		"downloadDir": filepath.Dir(content), "labels": []string{"bookarr"},
	}}

	h.must(h.s.PollQueue(h.ctx))

	d := h.download(id)
	if d.Status != model.DownloadImportBlocked || !strings.Contains(d.Error, "Manual import") {
		t.Errorf("download = %s %q", d.Status, d.Error)
	}
	want := []store.MediaState{store.MediaAvailable, store.MediaAvailable, store.MediaDownloading}
	if s := h.statuses(); !slices.Equal(s, want) {
		t.Errorf("statuses = %v", s)
	}
}

// A pack grabbed for its only library book must not give that book every file.
func TestPackWithOneWantedBookIsSplit(t *testing.T) {
	h := newHungerGames(t)
	dir := t.TempDir()
	books, content := filepath.Join(dir, "books"), filepath.Join(dir, "downloads", "Trilogy")
	h.must(os.MkdirAll(books, 0o755))
	h.must(os.MkdirAll(content, 0o755))
	for _, name := range []string{"The Hunger Games.epub", "Catching Fire.epub"} {
		h.must(os.WriteFile(filepath.Join(content, name), []byte(name), 0o644))
	}
	// The other books stay known, without an ebook of them being wanted.
	h.must(h.st.DeleteMedia(h.ctx, h.media[1].ID))
	h.must(h.st.DeleteMedia(h.ctx, h.media[2].ID))
	h.must(h.st.CreateRootFolder(h.ctx, &store.RootFolder{Path: books, MediaType: model.MediaEbook, IsDefault: true}))
	h.s.lib = library.New(h.st, nil, slog.New(slog.DiscardHandler))
	tr := h.transmission(store.DownloadClient{})
	h.indexer("The Hunger Games Trilogy EPUB")
	got, err := h.s.SearchSeries(h.ctx, h.series.ID, model.MediaEbook, nil)
	h.must(err)
	id, err := h.s.GrabSeriesCached(h.ctx, h.series.ID, model.MediaEbook, got[0].IndexerID, got[0].GUID)
	h.must(err)
	tr.torrents = []map[string]any{{
		"hashString": hash, "name": "Trilogy", "status": 6, "percentDone": 1,
		"downloadDir": filepath.Dir(content), "labels": []string{"bookarr"},
	}}

	h.must(h.s.PollQueue(h.ctx))

	files, err := h.st.ListFiles(h.ctx, h.media[0].ID)
	h.must(err)
	if d := h.download(id); d.Status != model.DownloadImported || len(files) != 1 {
		t.Errorf("download %s %q, files %+v", d.Status, d.Error, files)
	}
}

func TestSearchSeriesSkipsExcludedBooks(t *testing.T) {
	h := newHungerGames(t)
	h.transmission(store.DownloadClient{})
	const (
		trilogy = "Suzanne Collins - The Hunger Games Trilogy EPUB"
		single  = "Suzanne Collins - Catching Fire EPUB"
	)
	h.indexer(trilogy, single)
	h.must(h.st.SetSeriesExclusions(h.ctx, h.series.ID, []string{"ol:hgCatching Fire"}, true))

	got, err := h.s.SearchSeries(h.ctx, h.series.ID, model.MediaEbook, nil)
	h.must(err)
	for _, r := range got {
		var positions []string
		for _, b := range r.Books {
			positions = append(positions, b.Position)
		}
		// The pack is still accepted, for the other two books only.
		var want []string
		if r.Title == trilogy {
			want = []string{"1", "3"}
		}
		if r.Accepted != (r.Title == trilogy) || !slices.Equal(positions, want) {
			t.Errorf("%s: accepted = %v, books = %v %v", r.Title, r.Accepted, positions, r.Rejections)
		}
	}
}

func TestSearchMissingKeepsRequestedExcludedBook(t *testing.T) {
	f := newFixture(t)
	h := &hungerGames{fixture: f}
	h.transmission(store.DownloadClient{})
	h.indexer("Andy Weir - Project Hail Mary EPUB")
	series := store.Series{ForeignID: "name:hail mary|weir", Name: "Hail Mary", AuthorName: "Andy Weir"}
	h.must(h.st.LinkBookSeries(h.ctx, f.media.BookID, &series, "1"))
	h.must(h.st.SetSeriesExclusions(h.ctx, series.ID, []string{"ol:1"}, true))

	h.must(h.s.SearchMissing(h.ctx))
	if got := h.status(); got != store.MediaMissing {
		t.Fatalf("excluded book searched: %s", got)
	}
	user := store.User{PlexID: 1}
	h.must(h.st.CreateUser(h.ctx, &user))
	h.must(h.st.CreateRequest(h.ctx, &store.Request{
		BookID: f.media.BookID, MediaType: model.MediaEbook, Status: model.RequestApproved, RequestedBy: user.ID,
	}))
	h.must(h.s.SearchMissing(h.ctx))
	if got := h.status(); got != store.MediaDownloading {
		t.Errorf("requested book = %s", got)
	}
}
