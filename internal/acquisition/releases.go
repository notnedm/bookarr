package acquisition

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

const (
	releaseTTL        = 30 * time.Minute
	maxCachedReleases = 2000
)

// ErrReleaseExpired means the release is not, or no longer, among the cached
// results of the latest search.
var ErrReleaseExpired = errors.New("release expired")

type releaseKey struct {
	indexerID int64
	guid      string
}

type cachedRelease struct {
	release model.Release
	media   []int64 // books covered; series searches only
	pack    bool
}

// releaseBatch is the result of the latest interactive search of one media
// (cache key int64) or series (seriesKey).
type releaseBatch struct {
	expires  time.Time
	releases map[releaseKey]cachedRelease
}

// remember replaces the cached search results of key with results and strips
// the download links, which carry indexer credentials, from them.
func (s *Service) remember(key any, results []model.ReleaseDTO) {
	batch := releaseBatch{releases: make(map[releaseKey]cachedRelease, min(len(results), maxCachedReleases))}
	for i := range results {
		r := results[i].Release
		out := &results[i].Release
		// Some indexers use the download link as the GUID (and info URL).
		if r.GUID != "" && (r.GUID == r.DownloadURL || r.GUID == r.MagnetURL) {
			sum := sha256.Sum256([]byte(r.GUID))
			out.GUID = "sha256:" + hex.EncodeToString(sum[:16])
		}
		if r.InfoURL == r.DownloadURL || r.InfoURL == r.MagnetURL {
			out.InfoURL = ""
		}
		out.DownloadURL, out.MagnetURL = "", ""
		// Results are sorted best first, so any overflow drops the worst.
		if len(batch.releases) < maxCachedReleases {
			batch.releases[releaseKey{r.IndexerID, out.GUID}] = cachedRelease{r, packMedia(results[i].Books), results[i].IsPack}
		}
	}

	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	now := s.now()
	batch.expires = now.Add(releaseTTL)
	delete(s.cache, key)
	total := len(batch.releases)
	for k, b := range s.cache {
		if now.After(b.expires) {
			delete(s.cache, k)
			continue
		}
		total += len(b.releases)
	}
	for total > maxCachedReleases {
		var oldest any
		var expires time.Time
		for k, b := range s.cache {
			if expires.IsZero() || b.expires.Before(expires) {
				oldest, expires = k, b.expires
			}
		}
		total -= len(s.cache[oldest].releases)
		delete(s.cache, oldest)
	}
	if s.cache == nil {
		s.cache = map[any]releaseBatch{}
	}
	s.cache[key] = batch
}

func (s *Service) cached(key any, indexerID int64, guid string) (cachedRelease, error) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	batch := s.cache[key]
	c, ok := batch.releases[releaseKey{indexerID, guid}]
	if !ok || s.now().After(batch.expires) {
		return c, ErrReleaseExpired
	}
	return c, nil
}

// GrabCached grabs a release listed by the latest Search of the media.
func (s *Service) GrabCached(ctx context.Context, mediaID, indexerID int64, guid string) (int64, error) {
	c, err := s.cached(mediaID, indexerID, guid)
	if err != nil {
		return 0, err
	}
	return s.Grab(ctx, mediaID, c.release)
}
