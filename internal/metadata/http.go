package metadata

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

const (
	userAgent   = "Bookarr/1.0 (+https://github.com/notnedm/bookarr)"
	maxResponse = 8 << 20
)

// request describes one provider call. A non-nil body makes it a POST.
type request struct {
	url     string
	body    []byte
	auth    string
	noCache bool
}

// apiError is implemented by response types that report failures in a 200 body.
type apiError interface{ apiErr() error }

// fetch performs r and decodes the JSON response into dst, serving and filling
// the response cache. Errors never contain the URL, which may carry an API key.
func (s *Service) fetch(ctx context.Context, r request, dst any) error {
	key := r.url + "\x00" + string(r.body)
	if !r.noCache {
		if data, ok := s.cache.get(key); ok {
			return json.Unmarshal(data, dst)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	method, body := http.MethodGet, io.Reader(nil)
	if r.body != nil {
		method, body = http.MethodPost, bytes.NewReader(r.body)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.url, body)
	if err != nil {
		return redact(err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	if r.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.auth != "" {
		req.Header.Set("Authorization", r.auth)
	}
	res, err := s.hc.Do(req)
	if err != nil {
		return redact(err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("unexpected status %s", res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return redact(err)
	}
	if len(data) > maxResponse {
		return errors.New("response too large")
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	if e, ok := dst.(apiError); ok {
		if err := e.apiErr(); err != nil {
			return err
		}
	}
	s.cache.put(key, data)
	return nil
}

func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
