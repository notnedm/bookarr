package prowlarrsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/store"
)

const (
	requestTimeout  = 20 * time.Second
	maxResponseSize = 10 << 20
)

var (
	// ErrNotConfigured reports a missing Prowlarr URL or API key.
	ErrNotConfigured = errors.New("Prowlarr is not configured: set its URL and API key")
	// ErrUpstream matches (errors.Is) every failure to talk to Prowlarr. Such
	// errors carry a message that is safe to show and never holds the API key.
	ErrUpstream = errors.New("prowlarrsync: Prowlarr request failed")
)

type upstreamError string

func (e upstreamError) Error() string        { return string(e) }
func (e upstreamError) Is(target error) bool { return target == ErrUpstream }

func upstreamf(format string, args ...any) error { return upstreamError(fmt.Sprintf(format, args...)) }

type apiStatus struct {
	Version string `json:"version"`
}

type apiCategory struct {
	ID            int           `json:"id"`
	SubCategories []apiCategory `json:"subCategories"`
}

type apiIndexer struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	Enable       bool    `json:"enable"`
	Protocol     string  `json:"protocol"`
	Privacy      string  `json:"privacy"`
	Tags         []int64 `json:"tags"`
	Capabilities struct {
		Categories []apiCategory `json:"categories"`
	} `json:"capabilities"`
}

type apiTag struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

// client talks to one Prowlarr instance.
type client struct {
	hc           *http.Client
	base, apiKey string // base has no trailing slash
	host         string
}

func (s *Service) client(cfg store.Prowlarr) (*client, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if base == "" || cfg.APIKey == "" {
		return nil, ErrNotConfigured
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, upstreamf("the Prowlarr URL must be an http(s) URL")
	}
	return &client{hc: s.hc, base: base, apiKey: cfg.APIKey, host: u.Host}, nil
}

// get performs GET base+path and hands a decoder over the capped body to decode.
func (c *client) get(ctx context.Context, path string, decode func(*json.Decoder) error) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return upstreamf("the Prowlarr URL must be an http(s) URL")
	}
	req.Header.Set("X-Api-Key", c.apiKey)
	req.Header.Set("Accept", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return upstreamf("cannot reach Prowlarr at %s", c.host)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return upstreamf("invalid Prowlarr API key")
	default:
		return upstreamf("Prowlarr at %s answered HTTP %d %s", c.host, resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	// One byte over the cap tells a too large body from a malformed one.
	body := &io.LimitedReader{R: resp.Body, N: maxResponseSize + 1}
	err = decode(json.NewDecoder(body))
	switch {
	case body.N <= 0:
		return upstreamf("the response of Prowlarr at %s exceeds 10 MiB", c.host)
	case ctx.Err() != nil:
		return upstreamf("cannot reach Prowlarr at %s", c.host)
	case err != nil:
		return upstreamf("invalid response from Prowlarr at %s; check the URL", c.host)
	}
	return nil
}

// getList decodes a JSON array one element at a time, handing each to fn.
func getList[T any](ctx context.Context, c *client, path string, fn func(T)) error {
	return c.get(ctx, path, func(dec *json.Decoder) error {
		if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
			return errors.New("not an array")
		}
		for dec.More() {
			var v T
			if err := dec.Decode(&v); err != nil {
				return err
			}
			fn(v)
		}
		_, err := dec.Token() // the closing bracket
		return err
	})
}

func (c *client) version(ctx context.Context) (string, error) {
	var st apiStatus
	if err := c.get(ctx, "/api/v1/system/status", func(dec *json.Decoder) error { return dec.Decode(&st) }); err != nil {
		return "", err
	}
	if st.Version == "" {
		return "", upstreamf("invalid response from Prowlarr at %s; check the URL", c.host)
	}
	return st.Version, nil
}
