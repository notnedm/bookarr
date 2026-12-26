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
	"strconv"
	"strings"
	"time"
)

// Cooldown after a provider rate-limits us, when it sends no usable Retry-After.
const (
	defaultCooldown = time.Minute
	maxCooldown     = 15 * time.Minute
)

// errRateLimited is returned without a network call while a host cools down.
var errRateLimited = errors.New("rate limited by provider; retrying later")

const (
	userAgent   = "Bookarr/1.0 (+https://github.com/notnedm/bookarr)"
	maxResponse = 8 << 20
)

// request describes one provider call. A non-nil body makes it a POST.
type request struct {
	url     string
	body    []byte
	auth    string
	class   cacheClass
	noCache bool // skip cached answers
}

// apiError is implemented by response types that report failures in a 200 body.
type apiError interface{ apiErr() error }

// fetch performs r and decodes the JSON response into dst, serving and filling
// the response cache. Errors never contain the URL, which may carry an API key.
func (s *Service) fetch(ctx context.Context, r request, dst any) error {
	s.mu.RLock()
	st, gen := s.store, s.gen
	s.mu.RUnlock()
	key := cacheKey(r, gen)
	if !r.noCache {
		if data, ok := s.lookup(ctx, st, key); ok {
			return json.Unmarshal(data, dst)
		}
	}
	host := hostOf(r.url)
	if s.coolingDown(host) {
		return errRateLimited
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
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusServiceUnavailable:
		s.coolDown(host, res.Header.Get("Retry-After"))
		return fmt.Errorf("unexpected status %s", res.Status)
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
	s.remember(ctx, st, key, data, r.class.ttl)
	return nil
}

// hostOf is the cooldown key of a provider URL: host plus first path segment,
// so providers behind one host (tests, proxies) cool down independently.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	return u.Host + "/" + first
}

// coolingDown reports whether host asked us to back off and the time is not up.
func (s *Service) coolingDown(host string) bool {
	s.coolMu.Lock()
	defer s.coolMu.Unlock()
	until, ok := s.cooldown[host]
	if ok && !s.now().Before(until) {
		delete(s.cooldown, host)
		return false
	}
	return ok
}

// coolDown pauses requests to host for Retry-After seconds (or a default).
func (s *Service) coolDown(host, retryAfter string) {
	wait := defaultCooldown
	if secs, err := strconv.Atoi(retryAfter); err == nil && secs > 0 {
		wait = time.Duration(secs) * time.Second
	} else if t, err := http.ParseTime(retryAfter); err == nil {
		wait = t.Sub(s.now())
	}
	wait = min(max(wait, time.Second), maxCooldown)
	s.coolMu.Lock()
	defer s.coolMu.Unlock()
	if s.cooldown == nil {
		s.cooldown = map[string]time.Time{}
	}
	s.cooldown[host] = s.now().Add(wait)
}

func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
