package imagecache

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const png = "\x89PNG\r\n\x1a\n0123456789"

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type upstream struct {
	hits   atomic.Int32
	status atomic.Int32
}

func newCache(t *testing.T, maxBytes int64) (*Cache, *store.Store, *upstream) {
	t.Helper()
	dir := t.TempDir()
	conn, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	c := New(st, nil, Options{Dir: filepath.Join(dir, "images"), MaxBytes: maxBytes}, slog.New(slog.DiscardHandler))
	c.freeSpace = func(string) (uint64, bool) { return 0, false }
	t.Cleanup(c.evictions.Wait)
	up := &upstream{}
	up.status.Store(http.StatusOK)
	c.hc.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		up.hits.Add(1)
		res := &http.Response{StatusCode: int(up.status.Load()), Header: http.Header{}, ContentLength: -1,
			Body: io.NopCloser(strings.NewReader(png)), Request: r}
		switch r.URL.Path {
		case "/html":
			res.Body = io.NopCloser(strings.NewReader("<html><script>x</script>"))
		case "/away":
			res.StatusCode = http.StatusFound
			res.Header.Set("Location", "https://evil.example/x.png")
		}
		return res, nil
	})
	return c, st, up
}

func fetch(c *Cache, target, etag string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/img?u="+url.QueryEscape(target), nil)
	if etag != "" {
		r.Header.Set("If-None-Match", etag)
	}
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	return w
}

const cover = "https://covers.openlibrary.org/b/id/1-L.jpg"

func TestRejectsDisallowedURLs(t *testing.T) {
	c, _, up := newCache(t, 0)
	for _, target := range []string{
		"", "/local", "http://covers.openlibrary.org/a.jpg", "https://evil.example/a.jpg",
		"https://covers.openlibrary.org.evil.example/a.jpg", "https://user@plex.tv/a", "https://plex.tv:8443/a",
		"https://evilplex.tv/a", "https://archive.org/a.jpg", "file:///etc/passwd",
	} {
		if w := fetch(c, target, ""); w.Code != http.StatusBadRequest {
			t.Errorf("%q = %d", target, w.Code)
		}
	}
	if n := up.hits.Load(); n != 0 {
		t.Fatalf("%d upstream requests", n)
	}
	if w := fetch(c, "https://images.plex.tv/a", ""); w.Code != http.StatusOK {
		t.Errorf("plex.tv subdomain = %d", w.Code)
	}
}

func TestRejectsNonImagesAndForeignRedirects(t *testing.T) {
	c, _, up := newCache(t, 0)
	for _, path := range []string{"/html", "/away"} {
		if w := fetch(c, "https://plex.tv"+path, ""); w.Code != http.StatusBadGateway {
			t.Errorf("%s = %d %q", path, w.Code, w.Body)
		}
	}
	if n := up.hits.Load(); n != 2 {
		t.Errorf("%d upstream requests, the redirect must not be followed", n)
	}
}

func TestRefusesPrivateAddresses(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c := New(nil, nil, Options{}, slog.New(slog.DiscardHandler))
	conn, err := c.hc.Transport.(*http.Transport).DialContext(context.Background(), "tcp", l.Addr().String())
	if err == nil {
		conn.Close()
		t.Fatal("connected to loopback")
	}
}

func TestServesFromDiskAndAnswers304(t *testing.T) {
	c, _, up := newCache(t, 0)
	first := fetch(c, cover, "")
	if first.Code != http.StatusOK || first.Body.String() != png || first.Header().Get("Content-Type") != "image/png" ||
		first.Header().Get("Cache-Control") != "private, max-age=604800" {
		t.Fatalf("first = %d %v", first.Code, first.Header())
	}
	second := fetch(c, cover, "")
	if second.Body.String() != png || up.hits.Load() != 1 {
		t.Fatalf("second = %d, %d upstream requests", second.Code, up.hits.Load())
	}
	if w := fetch(c, cover, first.Header().Get("ETag")); w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("revalidation = %d", w.Code)
	}
}

func age(t *testing.T, st *store.Store, url string, d time.Duration) {
	t.Helper()
	at := time.Now().Add(-d).UTC().Format(time.RFC3339)
	if _, err := st.DB.Exec(`UPDATE image_cache SET fetched_at = ?, accessed_at = ? WHERE url = ?`, at, at, url); err != nil {
		t.Fatal(err)
	}
}

func TestExpiryRefetchesAndServesStaleOnError(t *testing.T) {
	c, st, up := newCache(t, 0)
	fetch(c, cover, "")
	age(t, st, cover, ttl+time.Hour)
	up.status.Store(http.StatusInternalServerError)
	if w := fetch(c, cover, ""); w.Code != http.StatusOK || w.Body.String() != png || up.hits.Load() != 2 {
		t.Fatalf("stale = %d, %d upstream requests", w.Code, up.hits.Load())
	}
	if w := fetch(c, cover+"?other", ""); w.Code != http.StatusBadGateway {
		t.Fatalf("uncached failure = %d", w.Code)
	}
}

func TestWritesBeyondBudgetEvict(t *testing.T) {
	c, st, _ := newCache(t, int64(2*len(png)))
	for _, variant := range []string{"1", "2", "3", "4", "5"} {
		if w := fetch(c, cover+"?v="+variant, ""); w.Code != http.StatusOK {
			t.Fatalf("variant %s = %d", variant, w.Code)
		}
		c.evictions.Wait()
	}
	var total int
	if err := st.DB.QueryRow(`SELECT SUM(size) FROM image_cache`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total > 2*len(png) {
		t.Fatalf("%d bytes cached, budget %d", total, 2*len(png))
	}
}

func TestLowDiskRelaysWithoutStoring(t *testing.T) {
	c, st, up := newCache(t, 0)
	c.freeSpace = func(string) (uint64, bool) { return minFreeBytes - 1, true }
	for range 2 {
		if w := fetch(c, cover, ""); w.Code != http.StatusOK || w.Body.String() != png ||
			w.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("response = %d %v %q", w.Code, w.Header(), w.Body)
		}
	}
	var rows int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM image_cache`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 || up.hits.Load() != 2 {
		t.Fatalf("%d rows, %d upstream requests", rows, up.hits.Load())
	}
}

func TestEvictKeepsLibraryCovers(t *testing.T) {
	ctx := context.Background()
	c, st, up := newCache(t, 0)
	const audio = "https://m.media-amazon.com/audio.jpg"
	const old, recent, expired = "https://plex.tv/old", "https://plex.tv/recent", "https://plex.tv/expired"
	b := store.Book{ForeignID: "ol:1", Title: "Dune", CoverURL: cover,
		Audiobook: &model.AudiobookInfo{CoverURL: audio}}
	if err := st.UpsertBook(ctx, &b); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateMedia(ctx, &store.BookMedia{BookID: b.ID, MediaType: model.MediaEbook, Status: store.MediaMissing}); err != nil {
		t.Fatal(err)
	}
	for url, d := range map[string]time.Duration{cover: 90 * 24 * time.Hour, audio: 90 * 24 * time.Hour,
		old: 2 * time.Hour, recent: time.Minute, expired: ttl + time.Hour} {
		if w := fetch(c, url, ""); w.Code != http.StatusOK {
			t.Fatalf("%s = %d", url, w.Code)
		}
		age(t, st, url, d)
	}
	c.opts.MaxBytes = int64(len(png)) // room for one non-library image
	if err := c.Evict(ctx); err != nil {
		t.Fatal(err)
	}
	before := up.hits.Load()
	for _, url := range []string{cover, audio, recent} {
		fetch(c, url, "")
	}
	if n := up.hits.Load() - before; n != 0 {
		t.Fatalf("%d kept images were refetched", n)
	}
	for _, url := range []string{old, expired} {
		fetch(c, url, "")
	}
	if n := up.hits.Load() - before; n != 2 {
		t.Fatalf("%d of 2 evicted images were refetched", n)
	}
}

// Images of an administrator's metadata endpoint override are served although
// they are plain http on a private address; nothing else on that address is.
func TestOverrideOrigin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		io.WriteString(w, png)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	conn, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	c := New(store.New(conn), nil, Options{
		Dir:     filepath.Join(dir, "images"),
		Origins: func() []string { return []string{srv.URL + "/ol"} },
	}, slog.New(slog.DiscardHandler))
	t.Cleanup(c.evictions.Wait)

	status := func(raw string) int {
		rec := httptest.NewRecorder()
		c.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/img?u="+url.QueryEscape(raw), nil))
		return rec.Code
	}
	if got := status(srv.URL + "/b/id/1-L.jpg"); got != http.StatusOK {
		t.Errorf("override origin: status %d", got)
	}
	if got := status("http://127.0.0.1:1/b/id/1-L.jpg"); got != http.StatusBadRequest {
		t.Errorf("other port: status %d", got)
	}
}
