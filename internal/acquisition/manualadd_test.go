package acquisition

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/notnedm/bookarr/internal/store"
)

const (
	manualTorrent = "d4:infod6:lengthi1e4:name9:Hail Mary12:piece lengthi16384e6:pieces20:01234567890123456789ee"
	manualNZB     = `<?xml version="1.0"?><nzb><file subject="s"/></nzb>`
)

func TestResolveManual(t *testing.T) {
	f := newFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/get.torrent":
			_, _ = w.Write([]byte(manualTorrent))
		case "/api":
			w.Header().Set("Content-Disposition", `attachment; filename="Some Release.nzb"`)
			_, _ = w.Write([]byte(manualNZB))
		case "/to-magnet":
			w.Header().Set("Location", "magnet:?xt=urn:btih:"+hash+"&dn=Redirected")
			w.WriteHeader(http.StatusFound)
		default:
			_, _ = w.Write([]byte("<html>login</html>"))
		}
	}))
	defer srv.Close()
	for name, tc := range map[string]struct {
		in             ManualDownload
		protocol, want string // want is the name; protocol "" expects a rejection
	}{
		"hex magnet":         {ManualDownload{Magnet: "magnet:?xt=urn:btih:" + hash + "&dn=A+Book"}, "torrent", "A Book"},
		"base32 magnet":      {ManualDownload{URL: "magnet:?xt=urn:btih:AAAQEAYEAUDAOCAJBIFQYDIOB4IBCEQT"}, "torrent", ""},
		"short hash":         {ManualDownload{Magnet: "magnet:?xt=urn:btih:abc"}, "", ""},
		"not a magnet":       {ManualDownload{Magnet: srv.URL + "/get.torrent"}, "", ""},
		"torrent link":       {ManualDownload{URL: srv.URL + "/get.torrent"}, "torrent", "Hail Mary"},
		"nzb link":           {ManualDownload{URL: srv.URL + "/api?apikey=k"}, "usenet", "Some Release"},
		"redirect to magnet": {ManualDownload{URL: srv.URL + "/to-magnet"}, "torrent", "Redirected"},
		"web page":           {ManualDownload{URL: srv.URL + "/login"}, "", ""},
		"file url":           {ManualDownload{URL: "file:///etc/passwd"}, "", ""},
		"torrent file":       {ManualDownload{File: []byte(manualTorrent), FileName: "x.torrent"}, "torrent", "Hail Mary"},
		"nzb file":           {ManualDownload{File: []byte(manualNZB), FileName: "My.Book.NZB"}, "usenet", "My.Book"},
		"truncated torrent":  {ManualDownload{File: []byte(manualTorrent[:20])}, "", ""},
		"other file":         {ManualDownload{File: []byte("PK\x03\x04"), FileName: "book.epub"}, "", ""},
		"nothing":            {ManualDownload{}, "", ""},
		"two inputs":         {ManualDownload{Magnet: "magnet:?xt=urn:btih:" + hash, URL: srv.URL}, "", ""},
	} {
		got, err := f.s.resolveManual(f.ctx, tc.in)
		switch {
		case tc.protocol == "":
			if !errors.Is(err, ErrManualInput) {
				t.Errorf("%s: err = %v, payload %+v", name, err, got)
			}
		case err != nil || got.protocol != tc.protocol || got.name != tc.want:
			t.Errorf("%s: %s %q, %v", name, got.protocol, got.name, err)
		}
	}
}

func TestAddManual(t *testing.T) {
	f := newFixture(t)
	tr := f.transmission(store.DownloadClient{})

	if _, err := f.s.AddManual(f.ctx, f.media.ID, ManualDownload{File: []byte(manualNZB)}); !errors.Is(err, ErrNoClient) {
		t.Errorf("NZB without a usenet client: %v", err)
	}
	sab := f.sabnzbd(store.DownloadClient{})
	clients, err := f.st.ListDownloadClients(f.ctx)
	f.must(err)
	sabID := clients[slices.IndexFunc(clients, func(c store.DownloadClient) bool { return c.Kind == "sabnzbd" })].ID
	magnet := "magnet:?xt=urn:btih:" + hash + "&dn=Manual+Release"
	if _, err := f.s.AddManual(f.ctx, f.media.ID, ManualDownload{Magnet: magnet, ClientID: sabID}); !errors.Is(err, ErrManualInput) {
		t.Errorf("magnet to a usenet client: %v", err)
	}

	id, err := f.s.AddManual(f.ctx, f.media.ID, ManualDownload{Magnet: magnet})
	f.must(err)
	d := f.download(id)
	if d.Source != "manual" || d.ReleaseTitle != "Manual Release" || d.Indexer != "" || d.Protocol != "torrent" || d.ClientItemID != hash {
		t.Errorf("download = %+v", d)
	}
	if len(tr.added) != 1 || f.status() != store.MediaDownloading {
		t.Errorf("added %d, status %s", len(tr.added), f.status())
	}
	events, _, err := f.st.ListHistory(f.ctx, store.HistoryFilter{Event: "grabbed"})
	f.must(err)
	if len(events) != 1 || events[0].Data["source"] != "manual" {
		t.Errorf("history = %+v", events)
	}

	_, err = f.s.AddManual(f.ctx, f.media.ID, ManualDownload{File: []byte(manualNZB), FileName: "file.nzb", Title: "Chosen"})
	f.must(err)
	if !slices.Equal(sab.added, []string{"Chosen"}) {
		t.Errorf("sabnzbd got %v", sab.added)
	}
}

func TestAddManualSeriesCoversMissingBooks(t *testing.T) {
	h := newHungerGames(t)
	h.transmission(store.DownloadClient{})
	h.must(h.st.SetMediaStatus(h.ctx, h.media[0].ID, store.MediaAvailable))

	id, err := h.s.AddManualSeries(h.ctx, h.series.ID, "ebook", ManualDownload{Magnet: "magnet:?xt=urn:btih:" + hash})
	h.must(err)
	d := h.download(id)
	if d.ReleaseTitle != "The Hunger Games" || d.MediaID != h.media[1].ID {
		t.Errorf("download = %+v", d)
	}
	covered, err := h.st.DownloadMedia(h.ctx, []store.Download{*d})
	h.must(err)
	if !slices.Equal(covered[id], []int64{h.media[1].ID, h.media[2].ID}) {
		t.Errorf("covered = %v", covered[id])
	}
	if pack, err := h.st.IsPackDownload(h.ctx, id); err != nil || !pack {
		t.Errorf("pack = %v, %v", pack, err)
	}
	_, err = h.s.AddManualSeries(h.ctx, h.series.ID, "ebook", ManualDownload{Magnet: "magnet:?xt=urn:btih:" + hash})
	if !errors.Is(err, ErrNothingMissing) {
		t.Errorf("again: %v", err)
	}
}
