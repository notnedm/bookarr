package acquisition

import (
	"cmp"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
)

// carriesKey reports whether s holds indexer credentials.
func carriesKey(s string) bool {
	if plain, err := url.QueryUnescape(s); err == nil {
		s = plain
	}
	s = strings.ToLower(s)
	return slices.ContainsFunc([]string{"apikey=", "api_key=", "passkey=", "/api?"},
		func(mark string) bool { return strings.Contains(s, mark) })
}

// safeURL returns raw when it is a web page that may be stored and shown: an
// http(s) URL that carries no credentials and is not a Prowlarr download link
// (/{indexer}/download). Otherwise it returns "".
func safeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || carriesKey(raw) {
		return ""
	}
	if dir, last := path.Split(strings.TrimSuffix(u.Path, "/")); last == "download" {
		if _, err := strconv.Atoi(path.Base(dir)); err == nil || u.Query().Has("link") {
			return ""
		}
	}
	return raw
}

func isDownloadLink(r model.Release, s string) bool {
	return s == r.DownloadURL || s == r.MagnetURL
}

// infoURL is the release's page on its indexer: its info URL, else its GUID,
// if that is safe to show.
func infoURL(r model.Release) string {
	page := func(s string) string {
		if isDownloadLink(r, s) {
			return ""
		}
		return safeURL(s)
	}
	return cmp.Or(page(r.InfoURL), page(r.GUID))
}

// publicGUID is the release's GUID if it may be shown, else "": some indexers
// use the download link as GUID.
func publicGUID(r model.Release) string {
	switch {
	case isDownloadLink(r, r.GUID), carriesKey(r.GUID), strings.HasPrefix(strings.ToLower(r.GUID), "magnet:"),
		strings.Contains(r.GUID, "://") && safeURL(r.GUID) == "":
		return ""
	}
	return r.GUID
}
