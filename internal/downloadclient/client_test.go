package downloadclient

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func configFor(t *testing.T, srv *httptest.Server, kind string) Config {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	return Config{Kind: kind, Host: u.Hostname(), Port: port, Username: "user", Password: "pass"}
}

type rpcCall struct {
	Method string
	Args   map[string]any
}

type fakeTransmission struct {
	mu        sync.Mutex
	calls     []rpcCall
	conflicts int
	duplicate bool
}

func (f *fakeTransmission) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if user, pass, ok := r.BasicAuth(); !ok || user != "user" || pass != "pass" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.URL.Path != "/transmission/rpc" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Header.Get(sessionIDHeader) != "sess" {
		f.conflicts++
		w.Header().Set(sessionIDHeader, "sess")
		w.WriteHeader(http.StatusConflict)
		return
	}
	var req struct {
		Method    string         `json:"method"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.calls = append(f.calls, rpcCall{req.Method, req.Arguments})
	args := map[string]any{}
	switch req.Method {
	case "torrent-add":
		key := "torrent-added"
		if f.duplicate {
			key = "torrent-duplicate"
		}
		args[key] = map[string]any{"hashString": strings.ToUpper(testHash())}
	case "torrent-get":
		if _, one := req.Arguments["ids"]; one {
			args["torrents"] = []any{map[string]any{"hashString": testHash(), "labels": []string{"existing"}}}
		} else {
			args["torrents"] = []any{
				map[string]any{"hashString": "AA", "name": "mine", "status": 0, "percentDone": 1, "eta": -1, "downloadDir": "/dl", "labels": []string{"bookarr"}},
				map[string]any{"hashString": "bb", "name": "theirs", "status": 4, "labels": []string{"sonarr"}},
				map[string]any{"hashString": "cc", "name": "unlabelled", "status": 4},
				map[string]any{"hashString": "dd", "name": "broken", "status": 4, "error": 3, "errorString": "disk full", "labels": []string{"x", "bookarr"}},
				map[string]any{"hashString": "ee", "name": "warned", "status": 4, "error": 1, "errorString": "tracker warning", "labels": []string{"bookarr"}},
				map[string]any{"hashString": "ff", "name": "tracker", "status": 6, "error": 2, "errorString": "tracker down", "labels": []string{"bookarr"}},
			}
		}
	}
	json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": args})
}

func (f *fakeTransmission) find(method string) *rpcCall {
	for i := range f.calls {
		if f.calls[i].Method == method {
			return &f.calls[i]
		}
	}
	return nil
}

func TestTransmissionAddLabels(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		fake := &fakeTransmission{duplicate: duplicate}
		srv := httptest.NewServer(fake)
		c, err := New(configFor(t, srv, KindTransmission), srv.Client())
		if err != nil {
			t.Fatal(err)
		}
		id, err := c.Add(context.Background(), AddRequest{TorrentFile: []byte(testTorrent), DownloadDir: "/books", Paused: true})
		srv.Close()
		if err != nil || id != testHash() {
			t.Fatalf("duplicate=%v: Add = %q, %v", duplicate, id, err)
		}
		if fake.conflicts != 1 {
			t.Errorf("409 handshakes = %d, want 1 (session id must be cached)", fake.conflicts)
		}
		add := fake.find("torrent-add")
		if got := add.Args["labels"]; !equalStrings(got, "bookarr") {
			t.Errorf("torrent-add labels = %v", got)
		}
		if add.Args["metainfo"] != base64.StdEncoding.EncodeToString([]byte(testTorrent)) ||
			add.Args["download-dir"] != "/books" || add.Args["paused"] != true {
			t.Errorf("torrent-add args = %v", add.Args)
		}
		set := fake.find("torrent-set")
		if set == nil {
			t.Fatal("no torrent-set call")
		}
		if !equalStrings(set.Args["labels"], "existing", "bookarr") || !equalStrings(set.Args["ids"], testHash()) {
			t.Errorf("torrent-set args = %v", set.Args)
		}
	}
}

func equalStrings(v any, want ...string) bool {
	list, ok := v.([]any)
	return ok && slices.EqualFunc(list, want, func(a any, b string) bool { return a == b })
}

func TestTransmissionItemsAndRemove(t *testing.T) {
	fake := &fakeTransmission{}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	ctx := context.Background()
	c, _ := New(configFor(t, srv, KindTransmission), srv.Client())

	items, err := c.Items(ctx)
	if err != nil || len(items) != 4 {
		t.Fatalf("Items = %+v, %v; want only the four labelled torrents", items, err)
	}
	if got := items[2]; got.Status != "downloading" || got.Error != "tracker warning" {
		t.Errorf("tracker warning item = %+v", got)
	}
	if got := items[3]; got.Status != "seeding" || got.Error != "tracker down" {
		t.Errorf("tracker error item = %+v", got)
	}
	if got := items[0]; got.ID != "aa" || got.Status != "completed" || got.ContentPath != "/dl/mine" || got.ETASeconds != 0 {
		t.Errorf("completed item = %+v", got)
	}
	if got := items[1]; got.Status != "error" || got.Error != "disk full" {
		t.Errorf("error item = %+v", got)
	}
	if _, err := c.Item(ctx, testHash()); !errors.Is(err, ErrNotFound) {
		t.Errorf("Item without label: err = %v, want ErrNotFound", err)
	}
	if err := c.Remove(ctx, "AA", true); err != nil {
		t.Fatal(err)
	}
	if rm := fake.find("torrent-remove"); !equalStrings(rm.Args["ids"], "aa") || rm.Args["delete-local-data"] != true {
		t.Errorf("torrent-remove args = %v", rm.Args)
	}
}

func TestTransmissionAuthFailure(t *testing.T) {
	srv := httptest.NewServer(&fakeTransmission{})
	defer srv.Close()
	cfg := configFor(t, srv, KindTransmission)
	cfg.Password = "wrong"
	c, _ := New(cfg, srv.Client())
	if err := c.Test(context.Background()); err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("Test = %v", err)
	}
}

type fakeQBit struct {
	mu        sync.Mutex
	logins    int
	session   string
	rejectAdd bool
	add       map[string]string
	file      string
	forms     map[string]url.Values
}

func (f *fakeQBit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	endpoint := strings.TrimPrefix(r.URL.Path, "/api/v2/")
	if endpoint == "auth/login" {
		if r.FormValue("username") != "user" || r.FormValue("password") != "pass" {
			io.WriteString(w, "Fails.")
			return
		}
		f.logins++
		f.session = strconv.Itoa(f.logins)
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: f.session, Path: "/"})
		io.WriteString(w, "Ok.")
		return
	}
	if c, err := r.Cookie("SID"); err != nil || c.Value != f.session {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	switch endpoint {
	case "app/version":
		io.WriteString(w, "v5.0.0")
	case "torrents/createCategory":
		w.WriteHeader(http.StatusConflict)
	case "torrents/add":
		if f.rejectAdd {
			io.WriteString(w, "Fails.")
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.add = map[string]string{}
		for k, v := range r.MultipartForm.Value {
			f.add[k] = v[0]
		}
		if files := r.MultipartForm.File["torrents"]; len(files) == 1 {
			file, _ := files[0].Open()
			b, _ := io.ReadAll(file)
			f.file = string(b)
		}
		io.WriteString(w, "Ok.")
	case "torrents/info":
		json.NewEncoder(w).Encode([]map[string]any{
			{"hash": testHash(), "name": "mine", "state": "stoppedUP", "progress": 1, "eta": qbitInfiniteETA, "category": r.URL.Query().Get("category"), "tags": "a, bookarr"},
		})
	default:
		r.ParseForm()
		if f.forms == nil {
			f.forms = map[string]url.Values{}
		}
		f.forms[endpoint] = r.PostForm
	}
}

func TestQBittorrent(t *testing.T) {
	fake := &fakeQBit{}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	ctx := context.Background()
	c, err := New(configFor(t, srv, KindQBittorrent), srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Test(ctx); err != nil {
		t.Fatal(err)
	}

	fake.session = "expired" // forces a re-login
	id, err := c.Add(ctx, AddRequest{TorrentFile: []byte(testTorrent), DownloadDir: "/books"})
	if err != nil || id != testHash() {
		t.Fatalf("Add = %q, %v", id, err)
	}
	if fake.logins != 2 {
		t.Errorf("logins = %d, want 2", fake.logins)
	}
	if fake.add["category"] != "bookarr" || fake.add["tags"] != "bookarr" || fake.add["savepath"] != "/books" ||
		fake.add["paused"] != "false" || fake.file != testTorrent {
		t.Errorf("add fields = %v, file = %q", fake.add, fake.file)
	}

	magnet := "magnet:?xt=urn:btih:" + testHash()
	if id, err := c.Add(ctx, AddRequest{URL: magnet}); err != nil || id != testHash() || fake.add["urls"] != magnet {
		t.Fatalf("magnet Add = %q, %v, fields %v", id, err, fake.add)
	}

	items, err := c.Items(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("Items = %+v, %v", items, err)
	}
	if got := items[0]; got.Status != "completed" || got.ETASeconds != 0 || !slices.Equal(got.Labels, []string{"bookarr", "a"}) {
		t.Errorf("item = %+v", got)
	}

	// An already-present torrent is rejected by qBittorrent but succeeds here
	// and gains the label.
	fake.rejectAdd = true
	if id, err := c.Add(ctx, AddRequest{URL: magnet}); err != nil || id != testHash() {
		t.Fatalf("duplicate Add = %q, %v", id, err)
	}
	if fake.forms["torrents/setCategory"].Get("category") != "bookarr" || fake.forms["torrents/addTags"].Get("tags") != "bookarr" {
		t.Errorf("duplicate not labelled: %v", fake.forms)
	}

	if err := c.Remove(ctx, testHash(), true); err != nil {
		t.Fatal(err)
	}
	if del := fake.forms["torrents/delete"]; del.Get("hashes") != testHash() || del.Get("deleteFiles") != "true" {
		t.Errorf("delete form = %v", del)
	}
}

func TestQBittorrentAuthFailure(t *testing.T) {
	srv := httptest.NewServer(&fakeQBit{})
	defer srv.Close()
	cfg := configFor(t, srv, KindQBittorrent)
	cfg.Password = "wrong"
	c, _ := New(cfg, srv.Client())
	if err := c.Test(context.Background()); err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("Test = %v", err)
	}
}
