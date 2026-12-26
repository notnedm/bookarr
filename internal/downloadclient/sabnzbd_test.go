package downloadclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

const testNZB = `<?xml version="1.0" encoding="iso-8859-1"?>
<!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.1//EN" "http://www.newzbin.com/DTD/nzb/nzb-1.1.dtd">
<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file subject="b` + "\xfc" + `cher"><segments/></file></nzb>`

type fakeSAB struct {
	mu            sync.Mutex
	created       []string
	nzb           string
	form          map[string]string
	deletes       []string
	denySetConfig bool
}

func (f *fakeSAB) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.Query()
	if q.Get("mode") == "version" {
		_, _ = io.WriteString(w, `{"version":"4.3.0"}`)
		return
	}
	if r.URL.Path != "/api" || q.Get("apikey") != "key" || q.Get("output") != "json" {
		_, _ = io.WriteString(w, `{"status":false,"error":"API Key Incorrect"}`)
		return
	}
	switch mode := q.Get("mode"); {
	case q.Get("name") == "delete":
		f.deletes = append(f.deletes, mode+" "+q.Get("value")+" "+q.Get("del_files"))
		if mode == "queue" && q.Get("value") == "q1" {
			_, _ = io.WriteString(w, `{"status":true,"nzo_ids":["q1"]}`)
		} else {
			_, _ = io.WriteString(w, `{"status":false,"nzo_ids":[]}`)
		}
	case mode == "get_cats":
		_, _ = io.WriteString(w, `{"categories":["*","movies"]}`)
	case mode == "set_config":
		if f.denySetConfig {
			_, _ = io.WriteString(w, `{"status":false,"error":"nope"}`)
			return
		}
		f.created = append(f.created, q.Get("section")+"/"+q.Get("keyword"))
		_, _ = io.WriteString(w, `{}`)
	case mode == "addfile":
		file, _, err := r.FormFile("name")
		if err != nil || r.ContentLength <= 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		data, _ := io.ReadAll(file)
		f.nzb = string(data)
		f.form = map[string]string{}
		for k, v := range r.MultipartForm.Value {
			f.form[k] = v[0]
		}
		_, _ = io.WriteString(w, `{"status":true,"nzo_ids":["SABnzbd_nzo_new"]}`)
	case mode == "queue":
		_, _ = io.WriteString(w, `{"queue":{"slots":[
			{"nzo_id":"q1","filename":"one","status":"Downloading","cat":"bookarr","percentage":"40","mb":"2.00","timeleft":"1:00:05"},
			{"nzo_id":"q2","filename":"two","status":"Paused","cat":"bookarr","percentage":"0","mb":"1"},
			{"nzo_id":"q3","filename":"three","status":"Grabbing","cat":"bookarr"},
			{"nzo_id":"x","filename":"other","status":"Queued","cat":"movies"}]}}`)
	case mode == "history":
		_, _ = io.WriteString(w, `{"history":{"slots":[
			{"nzo_id":"h1","name":"done","status":"Completed","category":"bookarr","bytes":10,"storage":"/dl/done"},
			{"nzo_id":"h2","name":"bad","status":"Failed","category":"bookarr","fail_message":"missing articles"},
			{"nzo_id":"h3","name":"unpacking","status":"Extracting","category":"bookarr","storage":"/incomplete/x"},
			{"nzo_id":"h4","name":"other","status":"Completed","category":"movies"}]}}`)
	}
}

func newFakeSAB(t *testing.T, key string) (*fakeSAB, Client) {
	t.Helper()
	f := &fakeSAB{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	cfg := configFor(t, srv, KindSABnzbd)
	cfg.APIKey = key
	c, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func TestSABnzbdTest(t *testing.T) {
	_, good := newFakeSAB(t, "key")
	if err := good.Test(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, bad := newFakeSAB(t, "wrong")
	err := bad.Test(context.Background())
	if !errors.Is(err, errSABKey) || !strings.Contains(err.Error(), "invalid SABnzbd API key") {
		t.Errorf("err = %v", err)
	}
}

func TestSABnzbdAdd(t *testing.T) {
	for _, deny := range []bool{false, true} {
		f, c := newFakeSAB(t, "key")
		f.denySetConfig = deny // a category that cannot be created does not stop the add
		id, err := c.Add(context.Background(), AddRequest{NZB: []byte(testNZB), Name: "A/B"})
		if err != nil || id != "SABnzbd_nzo_new" {
			t.Fatalf("id %q, err %v", id, err)
		}
		if !deny && !slices.Equal(f.created, []string{"categories/bookarr"}) {
			t.Errorf("created %v", f.created)
		}
		if f.nzb != testNZB {
			t.Errorf("uploaded %q", f.nzb)
		}
		for k, want := range map[string]string{"cat": "bookarr", "nzbname": "A/B", "priority": "-100", "pp": "3"} {
			if f.form[k] != want {
				t.Errorf("%s = %q, want %q", k, f.form[k], want)
			}
		}
	}
}

func TestSABnzbdItemsAndRemove(t *testing.T) {
	f, c := newFakeSAB(t, "key")
	ctx := context.Background()
	items, err := c.Items(ctx)
	if err != nil {
		t.Fatal(err)
	}
	type state struct {
		status   string
		progress float64
	}
	got := map[string]state{}
	for _, it := range items {
		got[it.ID] = state{it.Status, it.Progress}
		switch it.ID {
		case "q1":
			if it.Size != 2<<20 || it.ETASeconds != 3605 {
				t.Errorf("q1 = %+v", it)
			}
		case "h1":
			if it.ContentPath != "/dl/done" {
				t.Errorf("h1 = %+v", it)
			}
		case "h2":
			if it.Error != "missing articles" {
				t.Errorf("h2 = %+v", it)
			}
		case "h3":
			if it.ContentPath != "" {
				t.Errorf("unfinished job has a content path: %+v", it)
			}
		}
	}
	want := map[string]state{
		"q1": {statusDownloading, 0.4}, "q2": {statusPaused, 0}, "q3": {statusQueued, 0},
		"h1": {statusCompleted, 1}, "h2": {statusError, 0}, "h3": {statusDownloading, 1},
	}
	if len(got) != len(want) {
		t.Errorf("items = %v", got)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s = %v, want %v", id, got[id], w)
		}
	}
	if it, err := c.Lookup(ctx, "h4"); err != nil || it.Name != "other" {
		t.Errorf("lookup ignores the category: %+v, %v", it, err)
	}
	if _, err := c.Item(ctx, "h4"); !errors.Is(err, ErrNotFound) {
		t.Errorf("item of another category: %v", err)
	}

	if err := c.Remove(ctx, "q1", true); err != nil {
		t.Fatal(err)
	}
	if err := c.Remove(ctx, "h1", false); err != nil {
		t.Fatal(err)
	}
	if want := []string{"queue q1 1", "queue h1 ", "history h1 "}; !slices.Equal(f.deletes, want) {
		t.Errorf("deletes = %q", f.deletes)
	}
}

func TestFetchNZB(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = io.WriteString(w, testNZB)
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/error":
			_, _ = io.WriteString(w, `<error code="100" description="bad key"/>`)
		case "/truncated":
			_, _ = io.WriteString(w, testNZB[:len(testNZB)-10])
		case "/empty":
			_, _ = io.WriteString(w, `<nzb></nzb>`)
		case "/huge":
			_, _ = io.WriteString(w, strings.Repeat(" ", maxNZBBytes+1))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	for _, path := range []string{"/ok", "/redirect"} {
		if got, err := FetchNZB(ctx, nil, srv.URL+path); err != nil || string(got) != testNZB {
			t.Errorf("%s: %v", path, err)
		}
	}
	for _, path := range []string{"/loop", "/error", "/truncated", "/empty", "/huge", "/missing"} {
		_, err := FetchNZB(ctx, nil, srv.URL+path+"?apikey=topsecret")
		if err == nil || strings.Contains(err.Error(), "topsecret") {
			t.Errorf("%s: err = %v", path, err)
		}
	}
}
