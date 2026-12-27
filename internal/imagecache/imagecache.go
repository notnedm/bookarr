// Package imagecache proxies and caches third-party images (covers, author
// photos, avatars) on disk; see docs/ARCHITECTURE.md §15.
package imagecache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/notnedm/bookarr/internal/store"
)

const (
	defaultMaxBytes = 512 << 20
	maxImageBytes   = 10 << 20
	ttl             = 30 * 24 * time.Hour // of images outside the library
	touchInterval   = time.Hour
	fetchTimeout    = 30 * time.Second
	maxRedirects    = 5
	tempPrefix      = "tmp-"
	minFreeBytes    = 512 << 20 // below this nothing new is stored
)

var allowedHosts = []string{
	"covers.openlibrary.org",
	"books.google.com",
	"books.googleusercontent.com",
	"assets.hardcover.app",
	"i.gr-assets.com",
	"m.media-amazon.com",
	"images-na.ssl-images-amazon.com",
	"plex.tv",
	"*.plex.tv",
}

// openLibraryRedirects are where covers.openlibrary.org serves many of its
// covers from. They are reachable only through its redirects.
var openLibraryRedirects = []string{"archive.org", "*.archive.org"}

// reserved are the non-public ranges netip does not classify itself.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
}

var (
	errUpstreamNotFound = errors.New("upstream has no such image")
	errLowDisk          = errors.New("imagecache: not enough free disk space")
	errTooLarge         = errors.New("image is larger than 10 MiB")
)

// Options configures a Cache.
type Options struct {
	Dir        string   // <configDir>/cache/images
	MaxBytes   int64    // eviction threshold for non-library images (default 512 MiB)
	ExtraHosts []string // BOOKARR__CACHE__IMAGEHOSTS
	// Origins returns the URLs of the administrator's metadata endpoint
	// overrides. Images of their origins are served whatever the scheme, port
	// or address. Nil means none.
	Origins func() []string
}

// Cache serves GET /api/v1/img?u=<url>.
type Cache struct {
	st     *store.Store
	hc     *http.Client
	opts   Options
	logger *slog.Logger

	mu      sync.Mutex
	flights map[string]*flight // by hash

	// Eviction between cache jobs, so that requests cannot fill the disk.
	written   atomic.Int64 // bytes stored since the last such eviction started
	evicting  atomic.Bool
	evictions sync.WaitGroup
	freeSpace func(dir string) (uint64, bool)
}

// flight is one upstream fetch shared by every request for the same image.
type flight struct {
	done chan struct{}
	err  error // valid once done is closed
}

// New returns a cache; Dir is created on first write. Images are fetched over a
// dedicated transport that only connects to public addresses, so only hc's
// timeout is taken over.
func New(st *store.Store, hc *http.Client, opts Options, logger *slog.Logger) *Cache {
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = defaultMaxBytes
	}
	timeout := fetchTimeout
	if hc != nil && hc.Timeout > 0 {
		timeout = hc.Timeout
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// A proxy would resolve names itself, bypassing the address check.
	transport.Proxy = nil
	public := &net.Dialer{Timeout: 10 * time.Second, Control: publicOnly}
	trusted := &net.Dialer{Timeout: 10 * time.Second}
	c := &Cache{st: st, opts: opts, logger: logger, flights: map[string]*flight{}, freeSpace: freeSpace}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if c.trustedAddr(addr) {
			return trusted.DialContext(ctx, network, addr)
		}
		return public.DialContext(ctx, network, addr)
	}
	c.hc = &http.Client{Timeout: timeout, Transport: transport, CheckRedirect: c.checkRedirect}
	return c
}

// publicOnly refuses connections to anything but public unicast addresses. It
// sees the resolved address, so DNS cannot be used to get around it.
func publicOnly(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	ip := ap.Addr().Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() ||
		slices.ContainsFunc(reserved, func(p netip.Prefix) bool { return p.Contains(ip) }) {
		return fmt.Errorf("imagecache: refusing to connect to non-public address %s", ip)
	}
	return nil
}

// matchHost reports whether host is in patterns: exact names or "*.suffix".
func matchHost(patterns []string, host string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool {
		if suffix, ok := strings.CutPrefix(p, "*"); ok {
			return len(host) > len(suffix) && strings.EqualFold(host[len(host)-len(suffix):], suffix)
		}
		return strings.EqualFold(p, host)
	})
}

// origins parses Options.Origins.
func (c *Cache) origins() []*url.URL {
	if c.opts.Origins == nil {
		return nil
	}
	var out []*url.URL
	for _, raw := range c.opts.Origins() {
		if u, err := url.Parse(raw); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			out = append(out, u)
		}
	}
	return out
}

func (c *Cache) trustedOrigin(u *url.URL) bool {
	return u.User == nil && slices.ContainsFunc(c.origins(), func(o *url.URL) bool {
		return u.Scheme == o.Scheme && strings.EqualFold(u.Host, o.Host)
	})
}

// trustedAddr reports whether addr ("host:port", as dialled) is that of a
// trusted origin.
func (c *Cache) trustedAddr(addr string) bool {
	return slices.ContainsFunc(c.origins(), func(o *url.URL) bool {
		port := o.Port()
		if port == "" {
			port = "80"
			if o.Scheme == "https" {
				port = "443"
			}
		}
		return strings.EqualFold(net.JoinHostPort(o.Hostname(), port), addr)
	})
}

func (c *Cache) allowed(u *url.URL) bool {
	if c.trustedOrigin(u) {
		return true
	}
	return u.Scheme == "https" && u.User == nil && (u.Port() == "" || u.Port() == "443") &&
		(matchHost(allowedHosts, u.Hostname()) || matchHost(c.opts.ExtraHosts, u.Hostname()))
}

func (c *Cache) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return errors.New("too many redirects")
	}
	// Never follow to plain http; ask the same location over TLS instead.
	if req.URL.Scheme == "http" && req.URL.Port() == "" {
		req.URL.Scheme = "https"
	}
	if c.trustedOrigin(req.URL) && !c.trustedOrigin(via[0].URL) {
		return fmt.Errorf("redirect to disallowed host %q", req.URL.Host)
	}
	if c.allowed(req.URL) {
		return nil
	}
	if strings.EqualFold(via[0].URL.Hostname(), "covers.openlibrary.org") && req.URL.Scheme == "https" &&
		req.URL.User == nil && (req.URL.Port() == "" || req.URL.Port() == "443") &&
		matchHost(openLibraryRedirects, req.URL.Hostname()) {
		return nil
	}
	return fmt.Errorf("redirect to disallowed host %q", req.URL.Host)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// ServeHTTP answers GET /api/v1/img?u=<url>.
func (c *Cache) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("u")
	u, err := url.Parse(raw)
	if err != nil || !c.allowed(u) {
		writeError(w, http.StatusBadRequest, "u must be an https URL of an allowed image host")
		return
	}
	sum := sha256.Sum256([]byte(raw))
	hash := hex.EncodeToString(sum[:])

	img, f, err := c.get(r.Context(), hash, raw)
	if errors.Is(err, errLowDisk) {
		err = c.passthrough(w, r, raw)
		if err == nil {
			return
		}
	}
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		c.logger.Debug("image fetch failed", "host", u.Host, "error", err)
		status := http.StatusBadGateway
		if errors.Is(err, errUpstreamNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, "image unavailable")
		return
	}
	defer f.Close()
	if now := time.Now(); now.Sub(img.AccessedAt) >= touchInterval {
		if err := c.st.TouchImage(r.Context(), hash, now); err != nil && r.Context().Err() == nil {
			c.logger.Warn("image cache: recording access failed", "error", err)
		}
	}
	h := w.Header()
	h.Set("Content-Type", img.ContentType)
	h.Set("Cache-Control", cacheControl)
	h.Set("ETag", `"`+hash+`"`)
	h.Set("X-Content-Type-Options", "nosniff")
	// Handles If-None-Match, HEAD and ranges.
	http.ServeContent(w, r, "", img.FetchedAt, f)
}

const cacheControl = "private, max-age=604800"

// passthrough relays an image without storing it. An error means nothing has
// been written to w.
func (c *Cache) passthrough(w http.ResponseWriter, r *http.Request, raw string) error {
	img, err := c.request(r.Context(), raw)
	if err != nil {
		return err
	}
	defer img.body.Close()
	h := w.Header()
	h.Set("Content-Type", img.contentType)
	h.Set("Cache-Control", cacheControl)
	h.Set("X-Content-Type-Options", "nosniff")
	if n, err := img.copyTo(w); err != nil || n > maxImageBytes {
		// The response is under way: abort it rather than pass off a part.
		panic(http.ErrAbortHandler)
	}
	return nil
}

// get returns the image and its open file, fetching it when it is missing or
// expired. An expired copy is returned when the upstream fails.
func (c *Cache) get(ctx context.Context, hash, raw string) (*store.CachedImage, *os.File, error) {
	img, f, err := c.cached(ctx, hash)
	if err != nil {
		return nil, nil, err
	}
	if f != nil {
		if time.Since(img.FetchedAt) < ttl {
			return img, f, nil
		}
		library, err := c.st.IsLibraryImage(ctx, raw)
		if err != nil {
			f.Close()
			return nil, nil, err
		}
		if library {
			return img, f, nil
		}
	}
	if err := c.fetchOnce(ctx, hash, raw); err != nil {
		if f != nil && ctx.Err() == nil {
			c.logger.Debug("image cache: serving stale copy", "error", err)
			return img, f, nil
		}
		if f != nil {
			f.Close()
		}
		return nil, nil, err
	}
	if f != nil {
		f.Close()
	}
	img, f, err = c.cached(ctx, hash)
	if err == nil && f == nil {
		err = errors.New("imagecache: image vanished after fetching")
	}
	return img, f, err
}

// cached returns the stored image, or a nil file when there is none.
func (c *Cache) cached(ctx context.Context, hash string) (*store.CachedImage, *os.File, error) {
	img, err := c.st.GetImage(ctx, hash)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(c.path(hash))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return img, f, nil
}

func (c *Cache) path(hash string) string { return filepath.Join(c.opts.Dir, hash[:2], hash) }

// fetchOnce fetches raw into the cache, joining a fetch already under way. The
// fetch outlives a caller that gives up, since others may be waiting on it.
func (c *Cache) fetchOnce(ctx context.Context, hash, raw string) error {
	c.mu.Lock()
	fl := c.flights[hash]
	if fl == nil {
		fl = &flight{done: make(chan struct{})}
		c.flights[hash] = fl
		go func() {
			defer func() {
				c.mu.Lock()
				delete(c.flights, hash)
				c.mu.Unlock()
				close(fl.done)
			}()
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.hc.Timeout)
			defer cancel()
			fl.err = c.fetch(fctx, hash, raw)
		}()
	}
	c.mu.Unlock()
	select {
	case <-fl.done:
		return fl.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// remoteImage is an upstream response that has passed the checks made before
// its body is read in full.
type remoteImage struct {
	body        io.ReadCloser
	head        []byte // already read from body
	contentType string
}

// copyTo writes the image to w, stopping one byte past the size limit.
func (i *remoteImage) copyTo(w io.Writer) (int64, error) {
	n, err := w.Write(i.head)
	if err != nil {
		return int64(n), err
	}
	rest, err := io.Copy(w, io.LimitReader(i.body, maxImageBytes-int64(n)+1))
	return int64(n) + rest, err
}

// request asks the upstream for raw. The caller closes the body.
func (c *Cache) request(ctx context.Context, raw string) (_ *remoteImage, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Bookarr")
	req.Header.Set("Accept", "image/*")
	res, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			res.Body.Close()
		}
	}()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return nil, errUpstreamNotFound
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("upstream answered %d", res.StatusCode)
	case res.ContentLength > maxImageBytes:
		return nil, errTooLarge
	}

	head := make([]byte, 512)
	n, err := io.ReadFull(res.Body, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	contentType := http.DetectContentType(head[:n])
	if !strings.HasPrefix(contentType, "image/") {
		return nil, fmt.Errorf("upstream sent %s, not an image", contentType)
	}
	return &remoteImage{body: res.Body, head: head[:n], contentType: contentType}, nil
}

// fetch streams raw into a temporary file and moves it into place.
func (c *Cache) fetch(ctx context.Context, hash, raw string) error {
	if err := os.MkdirAll(filepath.Dir(c.path(hash)), 0o750); err != nil {
		return err
	}
	if free, ok := c.freeSpace(c.opts.Dir); ok && free < minFreeBytes {
		return errLowDisk
	}
	img, err := c.request(ctx, raw)
	if err != nil {
		return err
	}
	defer img.body.Close()
	tmp, err := os.CreateTemp(c.opts.Dir, tempPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	defer tmp.Close()
	size, err := img.copyTo(tmp)
	if err != nil {
		return err
	}
	if size > maxImageBytes {
		return errTooLarge
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), c.path(hash)); err != nil {
		return err
	}
	now := time.Now()
	if err := c.st.PutImage(ctx, store.CachedImage{
		Hash: hash, URL: raw, ContentType: img.contentType, Size: size, FetchedAt: now, AccessedAt: now,
	}); err != nil {
		return err
	}
	c.wrote(size)
	return nil
}

// wrote starts an eviction in the background once the bytes stored since the
// last one exceed a tenth of MaxBytes, unless one is running.
func (c *Cache) wrote(size int64) {
	if c.written.Add(size) <= c.opts.MaxBytes/10 || !c.evicting.CompareAndSwap(false, true) {
		return
	}
	c.written.Store(0)
	c.evictions.Add(1)
	go func() {
		defer c.evictions.Done()
		defer c.evicting.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := c.Evict(ctx); err != nil {
			c.logger.Warn("image cache eviction failed", "error", err)
		}
	}()
}

// Evict removes expired and over-budget non-library images (cache job).
func (c *Cache) Evict(ctx context.Context) error {
	hashes, err := c.st.EvictableImages(ctx, time.Now().Add(-ttl), c.opts.MaxBytes)
	if err != nil {
		return fmt.Errorf("imagecache: evicting: %w", err)
	}
	for _, hash := range hashes {
		if err := os.Remove(c.path(hash)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("imagecache: evicting: %w", err)
		}
		if err := c.st.DeleteImage(ctx, hash); err != nil {
			return fmt.Errorf("imagecache: evicting: %w", err)
		}
	}
	// Temporary files left behind by a crash.
	temps, err := filepath.Glob(filepath.Join(c.opts.Dir, tempPrefix+"*"))
	if err != nil {
		return fmt.Errorf("imagecache: evicting: %w", err)
	}
	for _, name := range temps {
		if info, err := os.Stat(name); err == nil && time.Since(info.ModTime()) > time.Hour {
			if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("imagecache: evicting: %w", err)
			}
		}
	}
	return nil
}
