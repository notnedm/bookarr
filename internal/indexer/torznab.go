package indexer

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

type xmlError struct {
	Code        string `xml:"code,attr"`
	Description string `xml:"description,attr"`
}

func (e *xmlError) Error() string {
	return fmt.Sprintf("indexer error %s: %s", e.Code, e.Description)
}

func parseXMLError(body []byte) error {
	_, err := rootElement(xml.NewDecoder(bytes.NewReader(body)))
	var e *xmlError
	if errors.As(err, &e) {
		return e
	}
	return nil
}

// rootElement advances to the document element. A Torznab <error> document is
// returned as an *xmlError.
func rootElement(dec *xml.Decoder) (xml.StartElement, error) {
	for {
		tok, err := dec.Token()
		if err != nil {
			return xml.StartElement{}, fmt.Errorf("invalid XML response: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if start.Name.Local == "error" {
			e := &xmlError{}
			if err := dec.DecodeElement(e, &start); err != nil {
				return start, fmt.Errorf("invalid XML response: %w", err)
			}
			return start, e
		}
		return start, nil
	}
}

// apiURL builds the API endpoint with params, appending "/api" to base URLs
// that lack it and keeping any query already present in the base URL.
func apiURL(cfg Config, params url.Values) (string, error) {
	u, err := url.Parse(strings.TrimSpace(cfg.BaseURL))
	if err != nil || u.Host == "" {
		return "", errors.New("invalid indexer URL")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")
	if !strings.HasSuffix(u.Path, "/api") {
		u.Path += "/api"
		if u.RawPath != "" {
			u.RawPath += "/api"
		}
	}
	query := u.Query()
	for k, v := range params {
		query[k] = v
	}
	if cfg.APIKey != "" {
		query.Set("apikey", cfg.APIKey)
	}
	u.RawQuery = query.Encode()
	return u.String(), nil
}

type caps struct {
	Searching struct {
		BookSearch struct {
			Available       string `xml:"available,attr"`
			SupportedParams string `xml:"supportedParams,attr"`
		} `xml:"book-search"`
	} `xml:"searching"`
}

// bookSearch reports whether t=book can be used with a title, and whether it
// also takes an author.
func (c caps) bookSearch() (title, author bool) {
	bs := c.Searching.BookSearch
	if bs.Available != "yes" {
		return false, false
	}
	if bs.SupportedParams == "" {
		return true, true
	}
	params := strings.Split(strings.ReplaceAll(bs.SupportedParams, " ", ""), ",")
	return slices.Contains(params, "title"), slices.Contains(params, "author")
}

func fetchCaps(ctx context.Context, hc *http.Client, cfg Config) (caps, error) {
	var c caps
	u, err := apiURL(cfg, url.Values{"t": {"caps"}})
	if err != nil {
		return c, err
	}
	err = get(ctx, hc, u, "", func(body io.Reader) error {
		dec := xml.NewDecoder(body)
		root, err := rootElement(dec)
		if err != nil {
			return err
		}
		if root.Name.Local != "caps" {
			return errors.New("not a Torznab/Newznab API (no <caps> response); check the URL")
		}
		if err := dec.DecodeElement(&c, &root); err != nil {
			return fmt.Errorf("invalid XML response: %w", err)
		}
		return nil
	})
	return c, err
}

func testTorznab(ctx context.Context, hc *http.Client, cfg Config) error {
	if _, err := fetchCaps(ctx, hc, cfg); err != nil {
		return err
	}
	// Many indexers serve caps anonymously; a search is what checks the key.
	_, err := fetchFeed(ctx, hc, cfg, url.Values{"t": {"search"}, "limit": {"1"}})
	return err
}

func searchTorznab(ctx context.Context, hc *http.Client, cfg Config, q SearchQuery) ([]model.Release, error) {
	c, err := fetchCaps(ctx, hc, cfg)
	if err != nil {
		return nil, err
	}
	params := url.Values{"limit": {strconv.Itoa(q.Limit)}}
	if len(q.Categories) > 0 {
		cats := make([]string, len(q.Categories))
		for i, cat := range q.Categories {
			cats[i] = strconv.Itoa(cat)
		}
		params.Set("cat", strings.Join(cats, ","))
	}
	if title, author := c.bookSearch(); title && q.Title != "" && (author || q.Author == "") {
		params.Set("t", "book")
		params.Set("title", q.Title)
		if q.Author != "" {
			params.Set("author", q.Author)
		}
	} else {
		params.Set("t", "search")
		params.Set("q", strings.TrimSpace(q.Title+" "+q.Author))
	}
	return fetchFeed(ctx, hc, cfg, params)
}

type rssItem struct {
	Title     string `xml:"title"`
	GUID      string `xml:"guid"`
	Link      string `xml:"link"`
	Comments  string `xml:"comments"`
	PubDate   string `xml:"pubDate"`
	Size      int64  `xml:"size"`
	Enclosure struct {
		URL    string `xml:"url,attr"`
		Length int64  `xml:"length,attr"`
	} `xml:"enclosure"`
	Categories []string `xml:"category"`
	// Matches both torznab:attr and newznab:attr.
	Attrs []struct {
		Name  string `xml:"name,attr"`
		Value string `xml:"value,attr"`
	} `xml:"attr"`
}

func fetchFeed(ctx context.Context, hc *http.Client, cfg Config, params url.Values) ([]model.Release, error) {
	u, err := apiURL(cfg, params)
	if err != nil {
		return nil, err
	}
	var out []model.Release
	err = get(ctx, hc, u, "", func(body io.Reader) error {
		dec := xml.NewDecoder(body)
		root, err := rootElement(dec)
		if err != nil {
			return err
		}
		if root.Name.Local != "rss" {
			return fmt.Errorf("unexpected <%s> response, want <rss>", root.Name.Local)
		}
		// Decode one item at a time so only a single item is held as XML.
		for depth := 1; depth > 0; {
			tok, err := dec.Token()
			if err != nil {
				return fmt.Errorf("invalid XML response: %w", err)
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local != "item" {
					depth++
					continue
				}
				var item rssItem
				if err := dec.DecodeElement(&item, &t); err != nil {
					return fmt.Errorf("invalid XML response: %w", err)
				}
				out = addRelease(out, cfg, item.release(cfg))
			case xml.EndElement:
				depth--
			}
		}
		return nil
	})
	return out, err
}

func (item *rssItem) release(cfg Config) model.Release {
	r := model.Release{
		GUID:        strings.TrimSpace(item.GUID),
		Title:       item.Title,
		DownloadURL: item.Enclosure.URL,
		InfoURL:     strings.TrimSpace(item.Comments),
		Size:        item.Size,
		Protocol:    protocolTorrent,
		PublishDate: parseDate(item.PubDate),
	}
	if cfg.Kind == kindNewznab {
		r.Protocol = protocolUsenet
	}
	if r.DownloadURL == "" {
		r.DownloadURL = strings.TrimSpace(item.Link)
	}
	if r.InfoURL == "" && strings.HasPrefix(r.GUID, "http") {
		r.InfoURL = r.GUID
	}

	var infoHash string
	peers, leechers := -1, -1
	addCategory := func(s string) {
		if c, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && !slices.Contains(r.Categories, c) {
			r.Categories = append(r.Categories, c)
		}
	}
	for _, a := range item.Attrs {
		n, err := strconv.ParseInt(a.Value, 10, 64)
		numeric := err == nil && n >= 0
		switch a.Name {
		case "size":
			if numeric {
				r.Size = n
			}
		case "seeders":
			if numeric {
				r.Seeders = int(n)
			}
		case "peers":
			if numeric {
				peers = int(n)
			}
		case "leechers":
			if numeric {
				leechers = int(n)
			}
		case "magneturl":
			r.MagnetURL = a.Value
		case "infohash":
			infoHash = a.Value
		case "category":
			addCategory(a.Value)
		}
	}
	for _, c := range item.Categories {
		addCategory(c)
	}
	if r.Size <= 0 {
		r.Size = item.Enclosure.Length
	}
	switch {
	case leechers >= 0:
		r.Leechers = leechers
	case peers >= r.Seeders:
		r.Leechers = peers - r.Seeders
	}
	if r.MagnetURL == "" && r.DownloadURL == "" && infoHash != "" {
		r.MagnetURL = "magnet:?xt=urn:btih:" + url.QueryEscape(infoHash) + "&dn=" + url.QueryEscape(item.Title)
	}
	return r
}

var dateLayouts = []string{
	time.RFC1123Z,
	time.RFC1123,
	"Mon, 2 Jan 2006 15:04:05 -0700",
	"Mon, 2 Jan 2006 15:04:05 MST",
	"2 Jan 2006 15:04:05 -0700",
	time.RFC822Z,
	time.RFC822,
	time.RFC3339,
}

// parseDate returns the zero time for unrecognised dates.
func parseDate(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
