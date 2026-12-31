package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/downloadclient"
	"github.com/notnedm/bookarr/internal/irc"
	"github.com/notnedm/bookarr/internal/model"
)

type fakeIRCService struct {
	tested []irc.Source
	dirs   []string
	err    error
}

func (f *fakeIRCService) Test(_ context.Context, src irc.Source) error {
	f.tested = append(f.tested, src)
	return f.err
}

func (f *fakeIRCService) Client(cfg irc.ClientConfig) downloadclient.Client {
	f.dirs = append(f.dirs, cfg.DownloadDir)
	return fakeDCCClient{err: f.err}
}

type fakeDCCClient struct {
	downloadclient.Client
	err error
}

func (c fakeDCCClient) Test(context.Context) error { return c.err }

func TestIRCIndexerSettings(t *testing.T) {
	f := newCoreFixture(t)
	bot := &fakeIRCService{}
	f.srv.IRC = bot
	_, admin := f.user(1, model.PermAdmin)
	f.call(admin, "POST", "settings/indexers", `{"name":"i","kind":"irc"}`, http.StatusBadRequest)

	created := decodeBody[indexerDTO](t, f.call(admin, "POST", "settings/indexers", `{"name":"books","kind":"irc",
		"baseUrl":"https://ignored.example","apiKey":"ignored","irc":{"server":"irc.example.net","tls":true,
		"channel":"#books","auth":"sasl","password":"pw","serverPassword":"spw","channelKey":"key"}}`, http.StatusCreated))
	src := created.IRC
	if created.BaseURL != "ircs://irc.example.net:6697/#books" || created.APIKey != "" ||
		len(created.Categories) != 2 || src == nil {
		t.Fatalf("created = %+v", created)
	}
	if src.Port != 6697 || src.SearchBot != "search" || src.SearchDelay != 15 ||
		!regexp.MustCompile(`^bookarr\d{4}$`).MatchString(src.Nick) ||
		src.Password != secretMask || src.ServerPassword != secretMask || src.ChannelKey != secretMask {
		t.Fatalf("irc = %+v", src)
	}

	// Masked secrets sent back keep their values; other fields change.
	path := "settings/indexers/" + strconv.FormatInt(created.ID, 10)
	f.call(admin, "PUT", path, `{"irc":{"password":"********","serverPassword":"********","channelKey":"new","tls":false,"port":0}}`,
		http.StatusOK)
	row, err := f.st.GetIndexer(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.IRC.Password != "pw" || row.IRC.ServerPassword != "spw" || row.IRC.ChannelKey != "new" ||
		row.BaseURL != "irc://irc.example.net:6667/#books" || row.IRC.Nick != src.Nick {
		t.Fatalf("row = %+v %+v", row, row.IRC)
	}

	for _, body := range []string{
		`{"irc":{"server":"irc.example.net:6667"}}`,
		`{"irc":{"server":"ircs://irc.example.net"}}`,
		`{"irc":{"port":70000}}`,
		`{"irc":{"nick":"1abc"}}`,
		`{"irc":{"searchBot":"two words"}}`,
		`{"irc":{"channel":"books"}}`,
		`{"irc":{"channel":"#a,#b"}}`,
		`{"irc":{"auth":"oauth"}}`,
		`{"irc":{"password":""}}`,
		`{"irc":{"password":"a\r\nQUIT"}}`,
		`{"irc":{"searchDelay":5}}`,
		`{"downloadClientId":99}`,
	} {
		f.call(admin, "PUT", path, body, http.StatusBadRequest)
	}

	// Testing an edited indexer uses the stored secrets.
	test := `{"id":` + strconv.FormatInt(created.ID, 10) + `,"kind":"irc","irc":{"server":"irc.example.net","nick":"reader",
		"channel":"#books","auth":"nickserv","password":"********"}}`
	f.call(admin, "POST", "settings/indexers/test", test, http.StatusNoContent)
	if len(bot.tested) != 1 || bot.tested[0].Password != "pw" || bot.tested[0].IndexerID != created.ID {
		t.Fatalf("tested = %+v", bot.tested)
	}
	bot.err = errors.New("channel needs a key")
	if w := f.call(admin, "POST", "settings/indexers/test", test, http.StatusBadRequest); !strings.Contains(w.Body.String(), "channel needs a key") {
		t.Errorf("body = %s", w.Body)
	}
}

func TestIRCDownloadClientAndRequiredClient(t *testing.T) {
	f := newCoreFixture(t)
	bot := &fakeIRCService{}
	f.srv.IRC = bot
	_, admin := f.user(1, model.PermAdmin)

	f.call(admin, "POST", "settings/download-clients", `{"name":"dcc","kind":"irc"}`, http.StatusBadRequest)
	f.call(admin, "POST", "settings/download-clients", `{"name":"dcc","kind":"irc","downloadDir":"data"}`, http.StatusBadRequest)
	dcc := decodeBody[clientDTO](t, f.call(admin, "POST", "settings/download-clients",
		`{"name":"dcc","kind":"irc","downloadDir":"/data/irc/","host":"h","port":6667,"password":"p","removeOnImport":true}`,
		http.StatusCreated))
	if dcc.Host != "" || dcc.Port != 0 || dcc.Password != "" || dcc.DownloadDir != "/data/irc" || !dcc.RemoveOnImport {
		t.Fatalf("client = %+v", dcc)
	}
	f.call(admin, "POST", "settings/download-clients/test", `{"name":"dcc","kind":"irc","downloadDir":"/data/irc"}`,
		http.StatusNoContent)
	if got := bot.dirs[len(bot.dirs)-1]; got != "/data/irc" {
		t.Errorf("tested dir %q", got)
	}

	torrent := decodeBody[clientDTO](t, f.call(admin, "POST", "settings/download-clients",
		`{"name":"tr","kind":"transmission","host":"h","port":9091}`, http.StatusCreated))
	dccID, torrentID := strconv.FormatInt(dcc.ID, 10), strconv.FormatInt(torrent.ID, 10)
	torznab := `{"name":"t","kind":"torznab","baseUrl":"http://indexer.example.com/api","downloadClientId":`
	f.call(admin, "POST", "settings/indexers", torznab+dccID+`}`, http.StatusBadRequest)
	created := decodeBody[indexerDTO](t, f.call(admin, "POST", "settings/indexers", torznab+torrentID+`}`, http.StatusCreated))
	if created.DownloadClientID != torrent.ID || created.IRC != nil {
		t.Fatalf("indexer = %+v", created)
	}

	// Prowlarr-managed indexers may choose a client too.
	row, err := f.st.GetIndexer(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	row.ManagedBy, row.ProwlarrID, row.DownloadClientID = "prowlarr", 1, 0
	if err := f.st.UpdateIndexer(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	path := "settings/indexers/" + strconv.FormatInt(created.ID, 10)
	got := decodeBody[indexerDTO](t, f.call(admin, "PUT", path, `{"downloadClientId":`+torrentID+`}`, http.StatusOK))
	if got.DownloadClientID != torrent.ID {
		t.Fatalf("managed = %+v", got)
	}
	f.call(admin, "PUT", path, `{"downloadClientId":`+dccID+`}`, http.StatusBadRequest)
}
