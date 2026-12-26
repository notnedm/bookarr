package downloadclient

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type nzbgetFake struct {
	config  []map[string]string
	queue   []map[string]any
	history []map[string]any
	params  map[string][]any // last parameters per method
	edits   []string
	known   map[string]bool // editqueue commands that find the id
}

func newNZBGetFake(t *testing.T) (*nzbgetFake, Client) {
	t.Helper()
	f := &nzbgetFake{params: map[string][]any{}, known: map[string]bool{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); user != "nzb" || pass != "secret" || r.URL.Path != "/jsonrpc" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Method string `json:"method"`
			Params []any  `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("request is not JSON: %v", err)
		}
		f.params[req.Method] = req.Params
		var result any
		switch req.Method {
		case "version":
			result = "24.3"
		case "config":
			result = f.config
		case "append":
			result = 7
		case "listgroups":
			result = f.queue
		case "history":
			result = f.history
		case "status":
			result = map[string]any{"DownloadRate": 1 << 20}
		case "editqueue":
			command := req.Params[0].(string)
			f.edits = append(f.edits, command)
			result = f.known[command]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.1", "result": result})
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Config{Kind: KindNZBGet, Host: u.Hostname(), Port: port, Username: "nzb", Password: "secret"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func TestNZBGetTest(t *testing.T) {
	f, c := newNZBGetFake(t)
	f.config = []map[string]string{{"Name": "Category1.Name", "Value": "Movies"}}
	if err := c.Test(context.Background()); err == nil || !strings.Contains(err.Error(), `no category "bookarr"`) {
		t.Errorf("missing category: %v", err)
	}
	f.config = append(f.config, map[string]string{"Name": "Category2.Name", "Value": "Bookarr"})
	if err := c.Test(context.Background()); err != nil {
		t.Errorf("with category: %v", err)
	}
	c.(*nzbget).cfg.Password = "wrong"
	if err := c.Test(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid NZBGet username or password") {
		t.Errorf("wrong password: %v", err)
	}
}

func TestNZBGetAdd(t *testing.T) {
	f, c := newNZBGetFake(t)
	nzb := []byte(`<nzb><file subject="s"/></nzb>`)
	id, err := c.Add(context.Background(), AddRequest{NZB: nzb, Name: `A "quoted" / name`})
	if err != nil || id != "7" {
		t.Fatalf("Add = %q, %v", id, err)
	}
	want := []any{`A "quoted" _ name.nzb`, base64.StdEncoding.EncodeToString(nzb), "bookarr", 0.0, false, false, "", 0.0, "SCORE", []any{}}
	got, _ := json.Marshal(f.params["append"])
	expected, _ := json.Marshal(want)
	if string(got) != string(expected) {
		t.Errorf("append params = %s, want %s", got, expected)
	}
}

func TestNZBGetItems(t *testing.T) {
	f, c := newNZBGetFake(t)
	group := func(id int, status, category string, remaining int) map[string]any {
		return map[string]any{"NZBID": id, "NZBName": status, "Status": status, "Category": category, "FileSizeMB": 100, "RemainingSizeMB": remaining}
	}
	done := func(id int, status, dest, final string) map[string]any {
		return map[string]any{"NZBID": id, "Name": status, "Status": status, "Category": "bookarr", "FileSizeMB": 100, "DestDir": dest, "FinalDir": final}
	}
	f.queue = []map[string]any{
		group(1, "DOWNLOADING", "bookarr", 25),
		group(2, "PAUSED", "Bookarr", 100),
		group(3, "UNPACKING", "bookarr", 0),
		group(4, "QUEUED", "movies", 100),
		group(5, "PP_FINISHED", "bookarr", 0), // already in the history
	}
	f.history = []map[string]any{
		done(5, "SUCCESS/ALL", "/dest/5", ""),
		done(6, "WARNING/SCRIPT", "/dest/6", "/final/6"),
		done(8, "FAILURE/PAR", "/dest/8", ""),
		done(9, "DELETED/MANUAL", "/dest/9", ""),
		done(10, "WARNING/PASSWORD", "/dest/10", ""),
	}
	items, err := c.Items(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Item{}
	for _, it := range items {
		got[it.ID] = it
	}
	check := func(id, status string, progress float64, path string) {
		t.Helper()
		it := got[id]
		if it.Status != status || it.Progress != progress || it.ContentPath != path {
			t.Errorf("item %s = %+v, want %s %v %q", id, it, status, progress, path)
		}
	}
	if len(got) != 8 || len(items) != 8 {
		t.Errorf("items = %+v", items)
	}
	check("1", "downloading", 0.75, "")
	check("2", "paused", 0, "")
	check("3", "downloading", 1, "")
	check("5", "completed", 1, "/dest/5")
	check("6", "completed", 1, "/final/6")
	check("8", "error", 0, "")
	check("9", "error", 0, "")
	check("10", "error", 0, "")
	if got["1"].ETASeconds != 25 {
		t.Errorf("ETA = %d", got["1"].ETASeconds)
	}
	// Lookup ignores the category; Item does not.
	if it, err := c.Lookup(context.Background(), "4"); err != nil || it.Status != "queued" {
		t.Errorf("Lookup = %+v, %v", it, err)
	}
	if _, err := c.Item(context.Background(), "4"); err != ErrNotFound {
		t.Errorf("Item of another category: %v", err)
	}
}

func TestNZBGetRemove(t *testing.T) {
	f, c := newNZBGetFake(t)
	f.known["GroupFinalDelete"] = true
	if err := c.Remove(context.Background(), "3", true); err != nil || !slices.Equal(f.edits, []string{"GroupFinalDelete"}) {
		t.Errorf("queued: %v, %v", f.edits, err)
	}
	f.known["GroupFinalDelete"] = false
	for _, tc := range []struct {
		deleteData bool
		command    string
	}{{true, "HistoryFinalDelete"}, {false, "HistoryDelete"}} {
		f.edits = nil
		if err := c.Remove(context.Background(), "3", tc.deleteData); err != nil || !slices.Equal(f.edits, []string{"GroupFinalDelete", tc.command}) {
			t.Errorf("finished, deleteData=%v: %v, %v", tc.deleteData, f.edits, err)
		}
	}
	if err := c.Remove(context.Background(), "all", true); err == nil {
		t.Error("a non-numeric id was accepted")
	}
}
