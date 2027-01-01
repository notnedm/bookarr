package irc

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/downloadclient"
	"github.com/notnedm/bookarr/internal/irc/irctest"
	"github.com/notnedm/bookarr/internal/model"
)

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	m := NewManager(slog.New(slog.DiscardHandler), "1.2.3")
	m.SearchSettle = 0
	m.sendEvery, m.retryMin = time.Millisecond, 10*time.Millisecond
	m.searchTimeout, m.nickServTimeout = 2*time.Second, 2*time.Second
	t.Cleanup(m.Close)
	return m
}

func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func source(srv *irctest.Server) Source {
	return Source{IndexerID: 7, Name: "Example", IRCSource: srv.Source()}
}

func TestLoginAndJoin(t *testing.T) {
	creds := func(auth, password string) func(*model.IRCSource) {
		return func(s *model.IRCSource) { s.Auth, s.Account, s.Password = auth, "reader", password }
	}
	server := irctest.Config{Account: "reader", Password: "s3cret"}
	tests := []struct {
		name string
		cfg  irctest.Config
		set  func(*model.IRCSource)
		want string // error substring; "" for success
	}{
		{name: "plain", cfg: irctest.Config{}},
		{name: "self-signed TLS", cfg: irctest.Config{TLS: true}, want: "failed to verify certificate"},
		{name: "self-signed TLS, check skipped", cfg: irctest.Config{TLS: true}, set: func(s *model.IRCSource) { s.TLSSkipVerify = true }},
		{name: "server password", cfg: irctest.Config{ServerPassword: "open sesame"}},
		{name: "wrong server password", cfg: irctest.Config{ServerPassword: "x"}, set: func(s *model.IRCSource) { s.ServerPassword = "y" }, want: "server password"},
		{name: "sasl", cfg: server, set: creds(model.IRCAuthSASL, "s3cret")},
		{name: "sasl wrong password", cfg: server, set: creds(model.IRCAuthSASL, "no"), want: "SASL login failed"},
		{name: "sasl not offered", cfg: irctest.Config{NoSASL: true}, set: creds(model.IRCAuthSASL, "no"), want: "SASL login failed"},
		{name: "nickserv", cfg: server, set: creds(model.IRCAuthNickServ, "s3cret")},
		{name: "nickserv wrong password", cfg: server, set: creds(model.IRCAuthNickServ, "no"), want: "NickServ rejected"},
		{name: "nick in use", cfg: irctest.Config{TakenNicks: []string{"tester", "tester_"}}},
		{name: "nick always in use", cfg: irctest.Config{TakenNicks: []string{"tester", "tester_", "tester__", "tester___"}}, want: "in use"},
		{name: "channel key", cfg: irctest.Config{ChannelKey: "k"}},
		{name: "missing key", cfg: irctest.Config{ChannelKey: "k"}, set: func(s *model.IRCSource) { s.ChannelKey = "" }, want: "needs a key"},
		{name: "invite only", cfg: irctest.Config{JoinError: "473"}, want: "invite-only"},
		{name: "banned", cfg: irctest.Config{JoinError: "474"}, want: "banned"},
		{name: "registered only", cfg: irctest.Config{JoinError: "477"}, want: "registered nick"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := irctest.Start(t, tt.cfg)
			src := source(srv)
			if tt.set != nil {
				tt.set(&src.IRCSource)
			}
			err := newTestManager(t).Test(testContext(t), src)
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("Test: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("Test = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestParseResults(t *testing.T) {
	const input = "Search results\r\n" +
		"!Alpha Jane Doe - A Book (retail).epub  ::INFO:: 712.3KB\r\n" +
		"!Alpha Jane Doe - Other.mobi ::INFO:: 1.5 MiB ::HASH:: 0a1b\r\n" +
		"!Alpha Hashed.epub ::HASH:: 0a1b\n" +
		`!Beta "Quoted Name".epub ::INFO:: 1.0GB` + "\n" +
		"!Beta No Info.pdf\n" +
		"!Gone Offline.epub ::INFO:: 1MB\n" +
		"!Beta\n" +
		"!Alpha Jane Doe - A Book (retail).epub ::INFO:: 712.3KB\n" + // duplicate
		"!Beta \x02Caf\xe9.epub\x0f ::INFO:: 10B"
	got, err := parseResults(strings.NewReader(input), Source{IndexerID: 3, Name: "Ex"},
		func(bot string) bool { return bot != "Gone" })
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		title, bot, line string
		size             int64
	}
	want := []row{
		{"Jane Doe - A Book (retail).epub", "Alpha", "!Alpha Jane Doe - A Book (retail).epub", 729395},
		{"Jane Doe - Other.mobi", "Alpha", "!Alpha Jane Doe - Other.mobi", 3 << 19},
		{"Hashed.epub", "Alpha", "!Alpha Hashed.epub ::HASH:: 0a1b", 0},
		{`"Quoted Name".epub`, "Beta", `!Beta "Quoted Name".epub`, 1 << 30},
		{"No Info.pdf", "Beta", "!Beta No Info.pdf", 0},
		{"Café.epub", "Beta", "!Beta Caf\xe9.epub", 10},
	}
	rows := make([]row, len(got))
	for i, r := range got {
		rows[i] = row{r.Title, r.Bot, r.DownloadURL, r.Size}
		if r.Protocol != "irc" || r.Indexer != "Ex" || r.IndexerID != 3 || len(r.GUID) != 36 || !strings.HasPrefix(r.GUID, "irc:") {
			t.Errorf("release %d: %+v", i, r)
		}
	}
	if !slices.Equal(rows, want) {
		t.Fatalf("got %+v\nwant %+v", rows, want)
	}
}

func TestParseResultsCap(t *testing.T) {
	var b strings.Builder
	for i := range maxResults + 10 {
		b.WriteString("!a " + strings.Repeat("x", i%100) + string(rune('a'+i/100%26)) + string(rune('a'+i/2600)) + ".epub\n")
	}
	got, err := parseResults(strings.NewReader(b.String()), Source{}, func(string) bool { return true })
	if err != nil || len(got) != maxResults {
		t.Fatalf("got %d releases, %v", len(got), err)
	}
}

func TestParseOffer(t *testing.T) {
	v4 := netip.MustParseAddr("203.0.113.5")
	tests := []struct {
		in   string
		want offer
		ok   bool
	}{
		{"book.epub 3405803781 5000 12", offer{"book.epub", v4, 5000, 12}, true},
		{`"a book.epub" 203.0.113.5 5000 12`, offer{"a book.epub", v4, 5000, 12}, true},
		{`"a book.epub" 2001:db8::1 5000 12 77`, offer{"a book.epub", netip.MustParseAddr("2001:db8::1"), 5000, 12}, true},
		{"book.epub ::ffff:203.0.113.5 0 12 9", offer{"book.epub", v4, 0, 12}, true},
		{"book.epub 3405803781 70000 12", offer{}, false},
		{"book.epub 3405803781 5000 -1", offer{}, false},
		{"book.epub 4294967296 5000 12", offer{}, false},
		{"book.epub host.example 5000 12", offer{}, false},
		{`"unterminated 1 2 3`, offer{}, false},
		{"book.epub 1 2", offer{}, false},
		{"a book.epub 3405803781 5000 12 7", offer{}, false},
	}
	for _, tt := range tests {
		got, err := parseOffer(tt.in)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("parseOffer(%q) = %+v, %v", tt.in, got, err)
		}
	}
}

func TestAllowedAddr(t *testing.T) {
	tests := []struct {
		ip            string
		remote, local bool
	}{
		{"203.0.113.5", true, true},
		{"2001:db8::1", true, true},
		{"127.0.0.1", false, true},
		{"10.1.2.3", false, true},
		{"192.168.1.1", false, true},
		{"::1", false, true},
		{"fd00::1", false, true},
		{"::ffff:127.0.0.1", false, true},
		{"169.254.169.254", false, false},
		{"0.0.0.0", false, false},
		{"224.0.0.1", false, false},
		{"255.255.255.255", false, false},
		{"100.64.0.1", false, false},
		{"fe80::1", false, false},
	}
	for _, tt := range tests {
		ip := netip.MustParseAddr(tt.ip)
		if got := allowedAddr(ip, false); got != tt.remote {
			t.Errorf("allowedAddr(%s, remote server) = %v", tt.ip, got)
		}
		if got := allowedAddr(ip, true); got != tt.local {
			t.Errorf("allowedAddr(%s, local server) = %v", tt.ip, got)
		}
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"../../etc/passwd": "passwd",
		`..\..\a.epub`:     "a.epub",
		"..":               "download",
		"/":                "download",
		"a\x00\n.epub":     "a.epub",
	} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := safeName(strings.Repeat("é", 300) + ".epub"); len(got) > maxNameBytes || !strings.HasSuffix(got, ".epub") {
		t.Errorf("long name = %d bytes %q", len(got), got)
	}
}

func TestSearch(t *testing.T) {
	srv := irctest.Start(t, irctest.Config{
		Files: []irctest.File{
			{Bot: "Alpha", Name: "Jane Doe - Tides.epub", Data: []byte("abc")},
			{Bot: "Gone", Name: "Jane Doe - Tides.mobi", Data: []byte("abc")},
		},
		Offline: []string{"Gone"},
	})
	m, src := newTestManager(t), source(srv)
	got, err := m.Search(testContext(t), src, "tides\r\nQUIT :x")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 { // the injected text is part of the query, so nothing matches
		t.Fatalf("got %+v", got)
	}
	if slices.Contains(srv.Received(), "QUIT :x") {
		t.Fatal("the query injected a command")
	}

	started := time.Now()
	got, err = m.Search(testContext(t), src, "jane tides")
	if err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(started); waited < 800*time.Millisecond {
		t.Errorf("second search ran after %v, want the search delay", waited)
	}
	if len(got) != 1 || got[0].Bot != "Alpha" || got[0].Size != 3 {
		t.Fatalf("got %+v", got)
	}
	if srv.Joins() != 1 {
		t.Errorf("joins = %d, want the connection reused", srv.Joins())
	}
}

func TestSearchUnanswered(t *testing.T) {
	srv := irctest.Start(t, irctest.Config{MuteSearch: true})
	m := newTestManager(t)
	m.searchTimeout = 50 * time.Millisecond
	_, err := m.Search(testContext(t), source(srv), "x")
	if err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("Search = %v", err)
	}
}

func TestFirstSearchWaitsAfterJoining(t *testing.T) {
	srv := irctest.Start(t, irctest.Config{})
	m, src := newTestManager(t), source(srv)
	m.SearchSettle = time.Second
	src.SearchDelay = 0 // only the wait after joining is timed
	search := func() time.Duration {
		start := time.Now()
		if _, err := m.Search(testContext(t), src, "x"); err != nil {
			t.Fatal(err)
		}
		return time.Since(start)
	}
	if d := search(); d < m.SearchSettle {
		t.Errorf("first search took %v, want at least %v", d, m.SearchSettle)
	}
	if d := search(); d >= m.SearchSettle {
		t.Errorf("settled connection took %v", d)
	}
	s := m.slot(src.IndexerID).session
	srv.Kick()
	waitFor(t, "the kick", func() bool { return !s.isJoined() })
	if d := search(); d < m.SearchSettle {
		t.Errorf("search after rejoining took %v, want at least %v", d, m.SearchSettle)
	}

	// Giving up while waiting sends nothing.
	m.SearchSettle = time.Hour
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	sent := len(srv.Received())
	if _, err := m.Search(ctx, src, "x"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("cancelled: %v", err)
	}
	if got := srv.Received()[sent:]; slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, "PRIVMSG") }) {
		t.Errorf("sent after giving up: %q", got)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestKeepAliveCTCPRejoinAndIdle(t *testing.T) {
	srv := irctest.Start(t, irctest.Config{})
	m, src := newTestManager(t), source(srv)
	if _, err := m.Search(testContext(t), src, "x"); err != nil {
		t.Fatal(err)
	}
	srv.Message("PRIVMSG", "op", "\x01VERSION\x01")
	srv.Message("PRIVMSG", "op", "\x01PING 123\x01")
	waitFor(t, "replies", func() bool {
		got := srv.Received()
		return slices.Contains(got, "PONG :irctest") &&
			slices.Contains(got, "NOTICE op :\x01VERSION Bookarr 1.2.3\x01") &&
			slices.Contains(got, "NOTICE op :\x01PING 123\x01")
	})

	s := m.slot(src.IndexerID).session
	srv.Kick()
	waitFor(t, "the kick", func() bool { return !s.isJoined() })
	if _, err := m.Search(testContext(t), src, "x"); err != nil {
		t.Fatal(err)
	}
	if srv.Joins() != 2 || m.slot(src.IndexerID).session != s {
		t.Fatalf("joins = %d, want a rejoin on the same connection", srv.Joins())
	}

	src.Nick = "renamed"
	if _, err := m.Search(testContext(t), src, "x"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "reconnection", func() bool { return slices.Equal(srv.Clients(), []string{"renamed"}) })

	idle := newTestManager(t)
	idle.idleTimeout = 20 * time.Millisecond
	src.Nick = "idler"
	if _, err := idle.Search(testContext(t), src, "x"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle disconnect", func() bool { return !slices.Contains(srv.Clients(), "idler") })
}

func testClient(m *Manager, dir string, src Source) downloadclient.Client {
	return m.Client(ClientConfig{DownloadDir: dir, Source: func(context.Context, int64) (Source, error) {
		return src, nil
	}})
}

func add(t *testing.T, c downloadclient.Client, f irctest.File) string {
	t.Helper()
	id, err := c.Add(testContext(t), downloadclient.AddRequest{IRC: &downloadclient.IRCRequest{
		IndexerID: 7, Bot: f.Bot, Line: "!" + f.Bot + " " + f.Name, File: f.Name, Size: int64(len(f.Data)),
	}})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	return id
}

func await(t *testing.T, c downloadclient.Client, id, status string) downloadclient.Item {
	t.Helper()
	var item downloadclient.Item
	waitFor(t, status, func() bool {
		got, err := c.Item(t.Context(), id)
		if err != nil {
			t.Fatalf("Item: %v", err)
		}
		item = *got
		return item.Status == status
	})
	return item
}

func TestDownload(t *testing.T) {
	big := bytes.Repeat([]byte("0123456789abcdef"), 40_000)
	files := map[string]irctest.File{
		"plain": {Bot: "Alpha", Name: "A Tale.epub", OfferName: "a_tale.epub", Data: big},
		"zip":   {Bot: "Alpha", Name: "Packed.zip", Data: irctest.Zip(map[string][]byte{"sub/Packed.epub": big})},
		"slip":  {Bot: "Alpha", Name: "Evil.zip", Data: irctest.Zip(map[string][]byte{"../../escape.epub": big})},
		"short": {Bot: "Alpha", Name: "Short.epub", Data: big, Behavior: irctest.Short},
		"pass":  {Bot: "Alpha", Name: "Passive.epub", Data: big, Behavior: irctest.Passive},
		"busy":  {Bot: "Alpha", Name: "Busy.epub", Data: big, Notice: "\x0304Please try another server\x03", Behavior: irctest.Silent},
		"queue": {Bot: "Alpha", Name: "Queued.epub", Data: big, Notice: "\x02You are in\x02 position 3", Behavior: irctest.Silent},
	}
	cfg := irctest.Config{}
	for _, f := range files {
		cfg.Files = append(cfg.Files, f)
	}
	srv := irctest.Start(t, cfg)
	m, root := newTestManager(t), t.TempDir()
	dir := filepath.Join(root, "downloads")
	c := testClient(m, dir, source(srv))
	if err := c.Test(testContext(t)); err != nil {
		t.Fatal(err)
	}

	for key, path := range map[string]string{"plain": "a_tale.epub", "zip": "sub/Packed.epub"} {
		item := await(t, c, add(t, c, files[key]), "completed")
		got, err := os.ReadFile(filepath.Join(item.ContentPath, path))
		if err != nil || !bytes.Equal(got, big) {
			t.Fatalf("%s: %d bytes, %v", key, len(got), err)
		}
		if entries, _ := os.ReadDir(item.ContentPath); len(entries) != 1 || item.Progress != 1 {
			t.Errorf("%s: %d entries, progress %v", key, len(entries), item.Progress)
		}
	}

	for key, want := range map[string]string{
		"slip": "points outside", "short": "transfer stopped", "pass": "passive DCC", "busy": "Please try another server",
	} {
		item := await(t, c, add(t, c, files[key]), "error")
		if !strings.Contains(item.Error, want) || item.Progress >= 1 {
			t.Errorf("%s: %+v", key, item)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.epub")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the archive escaped its folder")
	}

	id := add(t, c, files["queue"])
	waitFor(t, "the queue notice", func() bool {
		item, err := c.Item(t.Context(), id)
		return err == nil && item.Status == "queued" && item.Message == "You are in position 3" && item.Error == ""
	})

	if _, err := c.Add(testContext(t), downloadclient.AddRequest{IRC: &downloadclient.IRCRequest{Bot: "Nobody", Line: "!Nobody a", File: "a"}}); err == nil || !strings.Contains(err.Error(), "Nobody is offline") {
		t.Errorf("Add for an offline bot = %v", err)
	}
	items, err := c.Items(testContext(t))
	if err != nil || len(items) != 7 {
		t.Fatalf("Items = %d, %v", len(items), err)
	}
}

func TestResumeAfterRestart(t *testing.T) {
	file := irctest.File{Bot: "Alpha", Name: "Resume.epub", Data: bytes.Repeat([]byte("x"), 4096), Behavior: irctest.Stall}
	stalled := irctest.Start(t, irctest.Config{Files: []irctest.File{file}})
	dir := t.TempDir()

	m := newTestManager(t)
	c := testClient(m, dir, source(stalled))
	id := add(t, c, file)
	item := await(t, c, id, "downloading")
	if item.Progress >= 1 || item.Size != 4096 {
		t.Fatalf("%+v", item)
	}
	m.Close()

	file.Behavior = irctest.Send
	healthy := irctest.Start(t, irctest.Config{Files: []irctest.File{file}})
	c = testClient(newTestManager(t), dir, source(healthy))
	items, err := c.Items(testContext(t))
	if err != nil || len(items) != 1 || items[0].ID != id {
		t.Fatalf("Items = %+v, %v", items, err)
	}
	done := await(t, c, id, "completed")
	got, err := os.ReadFile(filepath.Join(done.ContentPath, file.Name))
	if err != nil || !bytes.Equal(got, file.Data) {
		t.Fatalf("%d bytes, %v", len(got), err)
	}
}

// A file name that is not UTF-8 must reach the bot byte for byte, also after a
// restart, while still matching the offer.
func TestLatin1RequestLine(t *testing.T) {
	file := irctest.File{
		Bot: "Alpha", Name: "Andr\xe9 Gide - Les Faux-monnayeurs.epub", Data: []byte("abc"), Behavior: irctest.Silent,
	}
	line := "!Alpha " + file.Name
	requested := func(srv *irctest.Server) func() bool {
		return func() bool { return slices.Contains(srv.Received(), "PRIVMSG #books :"+line) }
	}
	first := irctest.Start(t, irctest.Config{Files: []irctest.File{file}})
	m, dir := newTestManager(t), t.TempDir()
	found, err := m.Search(testContext(t), source(first), "gide")
	if err != nil || len(found) != 1 || found[0].DownloadURL != line || found[0].Title != "André Gide - Les Faux-monnayeurs.epub" {
		t.Fatalf("Search = %+v, %v", found, err)
	}
	id, err := testClient(m, dir, source(first)).Add(testContext(t), downloadclient.AddRequest{IRC: &downloadclient.IRCRequest{
		IndexerID: 7, Bot: found[0].Bot, Line: found[0].DownloadURL, File: found[0].Title, Size: found[0].Size,
	}})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	waitFor(t, "the request", requested(first))
	m.Close()

	file.Behavior = irctest.Send
	second := irctest.Start(t, irctest.Config{Files: []irctest.File{file}})
	c := testClient(newTestManager(t), dir, source(second))
	await(t, c, id, "completed")
	if !requested(second)() {
		t.Fatalf("requests after restart: %q", second.Received())
	}
}

func TestRequestAgainAfterDisconnect(t *testing.T) {
	file := irctest.File{Bot: "Alpha", Name: "Later.epub", Data: []byte("abc"), Behavior: irctest.Silent}
	srv := irctest.Start(t, irctest.Config{Files: []irctest.File{file}})
	m := newTestManager(t)
	c := testClient(m, t.TempDir(), source(srv))
	add(t, c, file)
	requests := func() (n int) {
		for _, line := range srv.Received() {
			if line == "PRIVMSG #books :!Alpha Later.epub" {
				n++
			}
		}
		return n
	}
	waitFor(t, "the request", func() bool { return requests() == 1 })
	srv.Drop()
	waitFor(t, "a second request", func() bool { return requests() == 2 })
}

func TestOfferTimeout(t *testing.T) {
	file := irctest.File{Bot: "Alpha", Name: "Never.epub", Behavior: irctest.Silent}
	srv := irctest.Start(t, irctest.Config{Files: []irctest.File{file}})
	m := newTestManager(t)
	m.offerTimeout = 50 * time.Millisecond
	c := testClient(m, t.TempDir(), source(srv))
	item := await(t, c, add(t, c, file), "error")
	if item.Error != "Alpha didn't send the file within 3 hours" {
		t.Fatalf("%+v", item)
	}
}

func TestRemove(t *testing.T) {
	done := irctest.File{Bot: "Alpha", Name: "Done.epub", Data: []byte("abc")}
	stall := irctest.File{Bot: "Alpha", Name: "Stall.epub", Data: []byte("abcdef"), Behavior: irctest.Stall}
	srv := irctest.Start(t, irctest.Config{Files: []irctest.File{done, stall}})
	dir := t.TempDir()
	c := testClient(newTestManager(t), dir, source(srv))

	kept := add(t, c, done)
	content := await(t, c, kept, "completed").ContentPath
	if err := c.Remove(testContext(t), kept, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(content, "Done.epub")); err != nil {
		t.Fatalf("data gone: %v", err)
	}

	running := add(t, c, stall)
	await(t, c, running, "downloading")
	if err := c.Remove(testContext(t), running, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, running)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("folder left: %v", err)
	}
	for _, id := range []string{kept, running, "..", "nope"} {
		if _, err := c.Item(t.Context(), id); !errors.Is(err, downloadclient.ErrNotFound) {
			t.Errorf("Item(%q) = %v", id, err)
		}
	}
	if items, err := c.Items(t.Context()); err != nil || len(items) != 0 {
		t.Fatalf("Items = %+v, %v", items, err)
	}
}

func TestUnzipLimits(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(archive, irctest.Zip(map[string][]byte{"a": []byte("12345"), "b": []byte("12345")}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unzip(t.Context(), archive, t.TempDir(), 1, 100); err == nil {
		t.Error("too many entries accepted")
	}
	if err := unzip(t.Context(), archive, t.TempDir(), 10, 9); err == nil {
		t.Error("too much data accepted")
	}
	if err := unzip(t.Context(), archive, t.TempDir(), 10, 10); err != nil {
		t.Errorf("within limits: %v", err)
	}
}

// requestsFor counts how often the file was asked of the channel.
func requestsFor(srv *irctest.Server, f irctest.File) (n int) {
	for _, line := range srv.Received() {
		if line == "PRIVMSG #books :!"+f.Bot+" "+f.Name {
			n++
		}
	}
	return n
}

// A refusal naming no file cannot fail a download when several wait on the bot.
func TestRefusalFailsOnlyTheMeantDownload(t *testing.T) {
	one := irctest.File{Bot: "Alpha", Name: "One.epub", Behavior: irctest.Silent}
	two := irctest.File{Bot: "Alpha", Name: "Two.epub", Behavior: irctest.Silent}
	srv := irctest.Start(t, irctest.Config{Files: []irctest.File{one, two}})
	c := testClient(newTestManager(t), t.TempDir(), source(srv))
	first, second := add(t, c, one), add(t, c, two)
	message := func(id, want string) func() bool {
		return func() bool {
			item, err := c.Item(t.Context(), id)
			return err == nil && item.Status == "queued" && item.Message == want
		}
	}
	waitFor(t, "both requests", func() bool { return requestsFor(srv, one) == 1 && requestsFor(srv, two) == 1 })

	srv.Message("NOTICE", "Alpha", "Too busy, try another server")
	waitFor(t, "the notice on the newest request", message(second, "Too busy, try another server"))
	if !message(first, "")() {
		t.Error("the older request took a notice meant for one download")
	}

	srv.Message("NOTICE", "Alpha", "One.epub: try another server")
	await(t, c, first, "error")
	if !message(second, "Too busy, try another server")() {
		t.Error("a refusal naming another file reached this one")
	}

	srv.Message("NOTICE", "Alpha", "Please try another server")
	await(t, c, second, "error")
}

func TestIdenticalRequestsTakeTurns(t *testing.T) {
	sent := irctest.File{Bot: "Alpha", Name: "Twice.epub", Data: []byte("abc")}
	silent := irctest.File{Bot: "Alpha", Name: "Held.epub", Behavior: irctest.Silent}
	srv := irctest.Start(t, irctest.Config{Files: []irctest.File{sent, silent}})
	c := testClient(newTestManager(t), t.TempDir(), source(srv))

	first, second := add(t, c, sent), add(t, c, sent)
	await(t, c, first, "completed")
	await(t, c, second, "completed")
	if n := requestsFor(srv, sent); n != 2 {
		t.Errorf("requests = %d", n)
	}

	first = add(t, c, silent)
	add(t, c, silent)
	waitFor(t, "the request", func() bool { return requestsFor(srv, silent) == 1 })
	time.Sleep(50 * time.Millisecond)
	if n := requestsFor(srv, silent); n != 1 {
		t.Fatalf("requests while one is pending = %d", n)
	}
	// Dropping the pending one gives the held one its turn.
	if err := c.Remove(testContext(t), first, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the held request", func() bool { return requestsFor(srv, silent) == 2 })
}

func TestLateReplyIsNotTheNextSearchs(t *testing.T) {
	srv := irctest.Start(t, irctest.Config{MuteSearch: true})
	m, src := newTestManager(t), source(srv)
	m.searchTimeout = 50 * time.Millisecond
	if _, err := m.Search(testContext(t), src, "alpha tales"); err == nil {
		t.Fatal("answered")
	}
	m.searchTimeout = 5 * time.Second

	done := make(chan error, 1)
	go func() {
		_, err := m.Search(testContext(t), src, "beta")
		done <- err
	}()
	waitFor(t, "the second search", func() bool {
		return strings.Contains(strings.Join(srv.Received(), "\n"), "@search beta")
	})
	srv.Message("NOTICE", "search", "Sorry, your search for \x02alpha tales\x02 returned no matches.")
	select {
	case err := <-done:
		t.Fatalf("the late reply ended the search: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	srv.Message("NOTICE", "search", "Sorry, your search for \x02beta\x02 returned no matches.")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStaleReply(t *testing.T) {
	tests := []struct {
		query, abandoned, reply string
		stale                   bool
	}{
		{"dune", "emma", "SearchBot_results_for_ emma.txt.zip", true},
		{"dune", "duneherbert", "_results_for dune herbert.txt.zip", true},
		{"duneherbert", "dune", "_results_for dune_herbert.txt.zip", false},
		{"duneherbert", "dune", "_results_for dune.txt.zip", true},
		{"dune", "dune", "_results_for dune.txt.zip", false},
		{"dune", "emma", "Sorry, no matches", false},
	}
	for _, tt := range tests {
		w := &searchWait{query: tt.query, abandoned: []string{tt.abandoned}}
		if got := w.stale(tt.reply); got != tt.stale {
			t.Errorf("stale(%q) after %q, searching %q = %v", tt.reply, tt.abandoned, tt.query, got)
		}
	}
}

// logins counts the connections that started registering.
func logins(srv *irctest.Server) (n int) {
	for _, line := range srv.Received() {
		if line == "CAP LS 302" {
			n++
		}
	}
	return n
}

func TestRefusedLoginIsNotRepeated(t *testing.T) {
	for name, cfg := range map[string]irctest.Config{
		"sasl":   {Account: "reader", Password: "right"},
		"banned": {Account: "reader", Password: "wrong", JoinError: "474"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := irctest.Start(t, cfg)
			m, src := newTestManager(t), source(srv)
			src.Auth, src.Account, src.Password = model.IRCAuthSASL, "reader", "wrong"
			for i := range 3 {
				time.Sleep(20 * time.Millisecond) // past retryMin, which bounds transient failures
				if _, err := m.Search(testContext(t), src, "q"+strconv.Itoa(i)); err == nil {
					t.Fatal("searched")
				}
			}
			if n := logins(srv); n != 1 {
				t.Errorf("logins = %d", n)
			}
			// New settings are tried at once.
			src.Nick = "other"
			_, _ = m.Search(testContext(t), src, "q")
			if n := logins(srv); n != 2 {
				t.Errorf("logins after a change = %d", n)
			}
			// A test always connects, and its success ends the hold.
			fixed := irctest.Start(t, irctest.Config{})
			src.IRCSource = fixed.Source()
			src.Nick = "third"
			if err := m.Test(testContext(t), src); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTransientFailureSharesBackoff(t *testing.T) {
	srv := irctest.Start(t, irctest.Config{JoinError: "471"})
	m, src := newTestManager(t), source(srv)
	m.retryMin = time.Hour
	for range 3 {
		if _, err := m.Search(testContext(t), src, "q"); err == nil {
			t.Fatal("searched")
		}
	}
	if n := logins(srv); n != 1 {
		t.Errorf("logins = %d", n)
	}
}

func TestUnzipBoundsTheFileList(t *testing.T) {
	// A thousand entries, so within the entry limit, with a 10 MB file list.
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i := range 1000 {
		if _, err := w.CreateHeader(&zip.FileHeader{Name: strconv.Itoa(i) + strings.Repeat("x", 10_000)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(archive, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	err := unzip(t.Context(), archive, t.TempDir(), maxZipEntries, 100)
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("unzip = %v", err)
	}
}

// cancelAfter is done from its second check on: inside an entry's copy.
type cancelAfter struct {
	context.Context
	checks int
}

func (c *cancelAfter) Err() error {
	if c.checks++; c.checks > 1 {
		return context.Canceled
	}
	return nil
}

func TestUnzipStopsInsideAnEntry(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(archive, irctest.Zip(map[string][]byte{"a": make([]byte, 1<<20)}), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	err := unzip(&cancelAfter{Context: t.Context()}, archive, dir, 10, 1<<30)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unzip = %v", err)
	}
	if info, err := os.Stat(filepath.Join(dir, "a")); err != nil || info.Size() != 0 {
		t.Fatalf("copied %v, %v", info, err)
	}
}
