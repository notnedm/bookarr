// Package indexer searches Prowlarr and Torznab/Newznab indexers for book
// releases.
package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
)

// Indexer kinds accepted in Config.Kind.
const (
	kindProwlarr = "prowlarr"
	kindTorznab  = "torznab"
	kindNewznab  = "newznab"
)

// Newznab categories used for books.
const (
	CatBooks     = 7000
	CatEbook     = 7020
	CatComics    = 7030
	CatAudiobook = 3030
)

const (
	protocolTorrent = "torrent"
	protocolUsenet  = "usenet"

	defaultLimit    = 100
	maxResponseSize = 10 << 20
)

// Config describes one configured indexer.
type Config struct {
	ID         int64
	Name, Kind string // Kind: "prowlarr" | "torznab" | "newznab"
	BaseURL    string
	APIKey     string
	Categories []int
}

// SearchQuery is one book search.
type SearchQuery struct {
	Title, Author string
	MediaType     model.MediaType
	// Categories overrides the categories derived from the config and media type.
	Categories []int
	Limit      int // 0 means 100
}

// DefaultCategories returns the categories searched for a media type when
// nothing else is configured.
func DefaultCategories(mt model.MediaType) []int {
	switch mt {
	case model.MediaEbook:
		return []int{CatBooks, CatEbook}
	case model.MediaAudiobook:
		return []int{CatAudiobook}
	}
	return nil
}

// Search queries the indexer. Results without a title or without any way to
// download them are dropped.
func Search(ctx context.Context, hc *http.Client, cfg Config, q SearchQuery) ([]model.Release, error) {
	if q.Limit <= 0 {
		q.Limit = defaultLimit
	}
	q.Title, q.Author = strings.TrimSpace(q.Title), strings.TrimSpace(q.Author)
	q.Categories = categories(cfg, q)

	var (
		releases []model.Release
		err      error
	)
	switch cfg.Kind {
	case kindProwlarr:
		releases, err = searchProwlarr(ctx, hc, cfg, q)
	case kindTorznab, kindNewznab:
		releases, err = searchTorznab(ctx, hc, cfg, q)
	default:
		err = fmt.Errorf("unknown indexer kind %q", cfg.Kind)
	}
	if err != nil {
		return nil, fmt.Errorf("indexer %q: %w", cfg.Name, err)
	}
	return releases, nil
}

// Test verifies that the indexer is reachable and accepts the API key.
func Test(ctx context.Context, hc *http.Client, cfg Config) error {
	switch cfg.Kind {
	case kindProwlarr:
		return testProwlarr(ctx, hc, cfg)
	case kindTorznab, kindNewznab:
		return testTorznab(ctx, hc, cfg)
	}
	return fmt.Errorf("unknown indexer kind %q", cfg.Kind)
}

// categories picks the categories to search: the query's own, else those of the
// configured ones that belong to the media type, else the defaults.
func categories(cfg Config, q SearchQuery) []int {
	if len(q.Categories) > 0 {
		return q.Categories
	}
	if q.MediaType == "" {
		return cfg.Categories
	}
	var out []int
	for _, c := range cfg.Categories {
		// Custom categories (>= 100000) carry no media type, so keep them.
		if c >= 100000 ||
			(q.MediaType == model.MediaEbook && c >= 7000 && c < 8000) ||
			(q.MediaType == model.MediaAudiobook && c >= 3000 && c < 4000) {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return DefaultCategories(q.MediaType)
	}
	return out
}

// addRelease appends r if it is usable, moving magnet links into MagnetURL.
func addRelease(out []model.Release, cfg Config, r model.Release) []model.Release {
	if strings.HasPrefix(r.DownloadURL, "magnet:") {
		if r.MagnetURL == "" {
			r.MagnetURL = r.DownloadURL
		}
		r.DownloadURL = ""
	}
	r.Title = strings.TrimSpace(r.Title)
	if r.Title == "" || (r.DownloadURL == "" && r.MagnetURL == "") {
		return out
	}
	if r.GUID == "" {
		r.GUID = r.DownloadURL
		if r.GUID == "" {
			r.GUID = r.MagnetURL
		}
	}
	r.IndexerID = cfg.ID
	if r.Indexer == "" {
		r.Indexer = cfg.Name
	}
	return append(out, r)
}

var errTooLarge = errors.New("response exceeds 10 MiB")

// cappedReader fails, rather than silently truncating, past its limit.
type cappedReader struct {
	r io.Reader
	n int64
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.n <= 0 {
		return 0, errTooLarge
	}
	if int64(len(p)) > c.n {
		p = p[:c.n]
	}
	n, err := c.r.Read(p)
	c.n -= int64(n)
	return n, err
}

// get performs a GET and hands the capped body to decode. Errors never contain
// the request URL, which carries the API key for Torznab.
func get(ctx context.Context, hc *http.Client, rawURL, apiKeyHeader string, decode func(io.Reader) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return errors.New("invalid indexer URL")
	}
	if apiKeyHeader != "" {
		req.Header.Set("X-Api-Key", apiKeyHeader)
	}
	resp, err := hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body := &cappedReader{r: resp.Body, n: maxResponseSize}
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusUnauthorized {
			return errors.New("invalid API key")
		}
		msg, _ := io.ReadAll(io.LimitReader(body, 4<<10))
		if detail := errorDetail(msg); detail != "" {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, detail)
		}
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	return decode(body)
}

// errorDetail extracts a message from an error response body.
func errorDetail(body []byte) string {
	var j struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(body, &j) == nil {
		if j.Message != "" {
			return j.Message
		}
		return j.Error
	}
	if e := parseXMLError(body); e != nil {
		return e.Error()
	}
	return ""
}
