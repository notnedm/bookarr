package acquisition

import (
	"testing"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

func TestSafeReleaseLinks(t *testing.T) {
	const page = "https://idx.example/details/9"
	for name, tc := range map[string]struct {
		release    model.Release
		info, guid string
	}{
		"details page":         {model.Release{InfoURL: page, GUID: "abc"}, page, "abc"},
		"guid as page":         {model.Release{GUID: page}, page, page},
		"apikey query":         {model.Release{InfoURL: "https://idx.example/get?id=1&apikey=k", GUID: "https://idx.example/get?API_KEY=k"}, "", ""},
		"newznab api":          {model.Release{InfoURL: "https://idx.example/api?t=get&id=1"}, "", ""},
		"encoded apikey":       {model.Release{InfoURL: "https://idx.example/d?u=x%3Fapikey%3Dk"}, "", ""},
		"prowlarr download":    {model.Release{InfoURL: "http://prowlarr:9696/api/v1/indexer/1/download?link=x"}, "", ""},
		"prowlarr proxy link":  {model.Release{GUID: "http://prowlarr:9696/1/download?link=x&file=y"}, "", ""},
		"unsafe info, ok guid": {model.Release{InfoURL: "https://idx.example/x?apikey=k", GUID: page}, page, page},
		"magnet":               {model.Release{GUID: "magnet:?xt=urn:btih:" + hash, InfoURL: "magnet:?xt=urn:btih:" + hash}, "", ""},
		"download link":        {model.Release{GUID: "https://idx.example/f/1.torrent", DownloadURL: "https://idx.example/f/1.torrent"}, "", ""},
		"non-http guid":        {model.Release{GUID: "urn:release:9", InfoURL: "ftp://idx.example/9"}, "", "urn:release:9"},
		"userinfo":             {model.Release{InfoURL: "https://me:secret@idx.example/9"}, "", ""},
	} {
		if info, guid := infoURL(tc.release), publicGUID(tc.release); info != tc.info || guid != tc.guid {
			t.Errorf("%s: info %q guid %q", name, info, guid)
		}
	}
}

func TestGrabRecordsSource(t *testing.T) {
	f := newFixture(t)
	f.transmission(store.DownloadClient{})
	const page = "https://idx.example/details/9"
	magnet := "magnet:?xt=urn:btih:" + hash
	id, err := f.s.Grab(f.ctx, f.media.ID, model.Release{
		GUID: magnet, Title: "Release", Indexer: "idx", IndexerID: 3, Protocol: "torrent", Size: 42, InfoURL: page, MagnetURL: magnet,
	})
	f.must(err)
	if d := f.download(id); d.InfoURL != page {
		t.Errorf("info URL = %q", d.InfoURL)
	}
	events, _, err := f.st.ListHistory(f.ctx, store.HistoryFilter{Event: "grabbed"})
	f.must(err)
	data := events[0].Data
	if _, leaked := data["guid"]; leaked || data["infoUrl"] != page || data["indexerId"] != float64(3) ||
		data["protocol"] != "torrent" || data["size"] != float64(42) || data["downloadId"] != float64(id) {
		t.Errorf("data = %v", data)
	}
}
