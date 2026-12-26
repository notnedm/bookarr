package downloadclient

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
)

const (
	maxTorrentBytes = 10 << 20
	maxRedirects    = 5
	maxBencodeDepth = 100
)

// FetchTorrent downloads a .torrent file, following up to five redirects. If
// the URL is, or redirects to, a magnet link the magnet is returned instead.
// Errors never include the URL path or query, which often carry API keys.
func FetchTorrent(ctx context.Context, hc *http.Client, rawURL string) (torrent []byte, magnet string, err error) {
	if isMagnet(rawURL) {
		return nil, rawURL, nil
	}
	f, err := fetch(ctx, hc, rawURL, "torrent", maxTorrentBytes)
	if err != nil || f.magnet != "" {
		return nil, f.magnet, err
	}
	if _, err := InfoHash(f.body); err != nil {
		return nil, "", fmt.Errorf("downloadclient: fetch torrent from %s: response is not a torrent file (content type %q): %w",
			f.host, f.contentType, err)
	}
	return f.body, "", nil
}

// fetched is the outcome of fetch: either a body or a magnet redirect.
type fetched struct {
	body        []byte
	magnet      string
	host        string // that served the body
	contentType string
	name        string // file name from Content-Disposition or the path
}

// fetch downloads at most maxBytes from an http(s) URL, following up to
// maxRedirects redirects. what names the file in errors, which never include
// more of the URL than its host.
func fetch(ctx context.Context, hc *http.Client, rawURL, what string, maxBytes int) (fetched, error) {
	if hc == nil {
		hc = &http.Client{Timeout: defaultTimeout}
	}
	// Redirects are followed here so that magnet: targets can be intercepted.
	noFollow := *hc
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	current, err := url.Parse(rawURL)
	if err != nil || (current.Scheme != "http" && current.Scheme != "https") {
		return fetched{}, fmt.Errorf("downloadclient: %s URL must be an http or https URL", what)
	}

	for redirects := 0; ; redirects++ {
		fail := func(format string, args ...any) (fetched, error) {
			return fetched{}, fmt.Errorf("downloadclient: fetch %s from %s: "+format, append([]any{what, current.Host}, args...)...)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, current.String(), nil)
		if err != nil {
			return fail("invalid URL")
		}
		resp, err := noFollow.Do(req)
		if err != nil {
			return fail("%w", withoutURL(err))
		}

		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
			http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			location := resp.Header.Get("Location")
			drain(resp.Body)
			if isMagnet(location) {
				return fetched{magnet: location}, nil
			}
			if redirects == maxRedirects {
				return fail("more than %d redirects", maxRedirects)
			}
			next, err := current.Parse(location)
			if location == "" || err != nil || (next.Scheme != "http" && next.Scheme != "https") {
				return fail("unusable redirect location")
			}
			current = next
			continue
		case http.StatusOK:
		default:
			drain(resp.Body)
			return fail("HTTP %d", resp.StatusCode)
		}

		body, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxBytes)+1))
		drain(resp.Body)
		if err != nil {
			return fail("%w", err)
		}
		if len(body) > maxBytes {
			return fail("response exceeds %d MiB", maxBytes>>20)
		}
		return fetched{
			body: body, host: current.Host, contentType: resp.Header.Get("Content-Type"),
			name: fileName(resp.Header.Get("Content-Disposition"), current.Path),
		}, nil
	}
}

// fileName is the name a download was served as: the Content-Disposition file
// name, else a path ending in .nzb or .torrent, else "".
func fileName(disposition, urlPath string) string {
	if _, params, err := mime.ParseMediaType(disposition); err == nil && params["filename"] != "" {
		return path.Base(params["filename"])
	}
	switch strings.ToLower(path.Ext(urlPath)) {
	case ".nzb", ".torrent":
		return path.Base(urlPath)
	}
	return ""
}

// withoutURL strips the request URL, which may carry an API key, from a
// transport error.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func isMagnet(s string) bool {
	return len(s) >= 7 && strings.EqualFold(s[:7], "magnet:")
}

// resolve turns an AddRequest into either torrent file bytes or a magnet link.
func resolve(ctx context.Context, hc *http.Client, req AddRequest) (torrent []byte, magnet string, err error) {
	if len(req.TorrentFile) > 0 {
		return req.TorrentFile, "", nil
	}
	if req.URL == "" {
		return nil, "", errors.New("downloadclient: a URL or torrent file is required")
	}
	return FetchTorrent(ctx, hc, req.URL)
}

var errBencode = errors.New("downloadclient: invalid torrent: malformed bencode")

// InfoHash returns the lowercase hex SHA-1 of the torrent's info dictionary.
func InfoHash(torrent []byte) (string, error) {
	info, err := infoDict(torrent)
	if err != nil {
		return "", err
	}
	sum := sha1.Sum(info)
	return hex.EncodeToString(sum[:]), nil
}

// TorrentName returns the name in the torrent's info dictionary, "" when it has
// none.
func TorrentName(torrent []byte) (string, error) {
	info, err := infoDict(torrent)
	if err != nil {
		return "", err
	}
	name, err := dictValue(info, "name.utf-8")
	if err == nil && name == nil {
		name, err = dictValue(info, "name")
	}
	if err != nil || name == nil {
		return "", err
	}
	s, _, err := bencodeString(name, 0)
	return strings.ToValidUTF8(string(s), "?"), err
}

// infoDict returns the torrent's info dictionary (without copying).
func infoDict(torrent []byte) ([]byte, error) {
	info, err := dictValue(torrent, "info")
	switch {
	case err != nil:
		return nil, err
	case info == nil:
		return nil, errors.New("downloadclient: invalid torrent: no info dictionary")
	case info[0] != 'd':
		return nil, errBencode
	}
	return info, nil
}

// dictValue returns the encoded value of key in the dictionary that starts b,
// nil when it is absent. The whole dictionary must be well formed.
func dictValue(b []byte, key string) ([]byte, error) {
	if len(b) == 0 || b[0] != 'd' {
		return nil, errBencode
	}
	var value []byte
	i := 1
	for i < len(b) && b[i] != 'e' {
		k, start, err := bencodeString(b, i)
		if err != nil {
			return nil, err
		}
		end, err := bencodeSkip(b, start, 1)
		if err != nil {
			return nil, err
		}
		if string(k) == key {
			value = b[start:end]
		}
		i = end
	}
	if i >= len(b) {
		return nil, errBencode
	}
	return value, nil
}

// bencodeString reads the string starting at b[i], returning it (without
// copying) and the offset that follows it.
func bencodeString(b []byte, i int) ([]byte, int, error) {
	colon := bytes.IndexByte(b[i:], ':')
	if colon <= 0 || b[i] < '0' || b[i] > '9' {
		return nil, 0, errBencode
	}
	n, err := strconv.Atoi(string(b[i : i+colon]))
	start := i + colon + 1
	if err != nil || n > len(b)-start {
		return nil, 0, errBencode
	}
	return b[start : start+n], start + n, nil
}

// bencodeSkip returns the offset following the value that starts at b[i].
func bencodeSkip(b []byte, i, depth int) (int, error) {
	if i >= len(b) || depth > maxBencodeDepth {
		return 0, errBencode
	}
	switch b[i] {
	case 'i':
		end := bytes.IndexByte(b[i:], 'e')
		if end < 2 {
			return 0, errBencode
		}
		return i + end + 1, nil
	case 'l', 'd':
		dict := b[i] == 'd'
		i++
		for i < len(b) && b[i] != 'e' {
			var err error
			if dict {
				if _, i, err = bencodeString(b, i); err != nil {
					return 0, err
				}
			}
			if i, err = bencodeSkip(b, i, depth+1); err != nil {
				return 0, err
			}
		}
		if i >= len(b) {
			return 0, errBencode
		}
		return i + 1, nil
	default:
		_, end, err := bencodeString(b, i)
		return end, err
	}
}

// MagnetInfoHash returns the lowercase hex BitTorrent v1 info-hash of a magnet
// link, accepting both the hex and base32 encodings.
func MagnetInfoHash(magnet string) (string, error) {
	u, err := url.Parse(magnet)
	if err != nil || !strings.EqualFold(u.Scheme, "magnet") {
		return "", errors.New("downloadclient: not a magnet link")
	}
	const prefix = "urn:btih:"
	for _, xt := range u.Query()["xt"] {
		if len(xt) < len(prefix) || !strings.EqualFold(xt[:len(prefix)], prefix) {
			continue
		}
		enc := xt[len(prefix):]
		switch len(enc) {
		case 40:
			if _, err := hex.DecodeString(enc); err == nil {
				return strings.ToLower(enc), nil
			}
		case 32:
			if raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(enc)); err == nil && len(raw) == sha1.Size {
				return hex.EncodeToString(raw), nil
			}
		}
		return "", errors.New("downloadclient: magnet link has a malformed info-hash")
	}
	return "", errors.New("downloadclient: magnet link has no BitTorrent v1 info-hash")
}
