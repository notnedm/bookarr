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
// results of the media's latest search.
var ErrReleaseExpired = errors.New("release expired")

type releaseKey struct {
	indexerID int64
	guid      string
}

// releaseBatch is the result of the latest interactive search of one media.
type releaseBatch struct {
	expires  time.Time
	releases map[releaseKey]model.Release
}

// remember replaces the media's cached search results with results and strips
// the download links, which carry indexer credentials, from them.
func (s *Service) remember(mediaID int64, results []model.ReleaseDTO) {
	batch := releaseBatch{releases: make(map[releaseKey]model.Release, min(len(results), maxCachedReleases))}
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
			batch.releases[releaseKey{r.IndexerID, out.GUID}] = r
		}
	}

	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	now := s.now()
	batch.expires = now.Add(releaseTTL)
	delete(s.cache, mediaID)
	total := len(batch.releases)
	for id, b := range s.cache {
		if now.After(b.expires) {
			delete(s.cache, id)
			continue
		}
		total += len(b.releases)
	}
	for total > maxCachedReleases {
		var oldest int64
		var expires time.Time
		for id, b := range s.cache {
			if expires.IsZero() || b.expires.Before(expires) {
				oldest, expires = id, b.expires
			}
		}
		total -= len(s.cache[oldest].releases)
		delete(s.cache, oldest)
	}
	if s.cache == nil {
		s.cache = map[int64]releaseBatch{}
	}
	s.cache[mediaID] = batch
}

// GrabCached grabs a release listed by the latest Search of the media.
func (s *Service) GrabCached(ctx context.Context, mediaID, indexerID int64, guid string) (int64, error) {
	s.cacheMu.Lock()
	batch := s.cache[mediaID]
	release, ok := batch.releases[releaseKey{indexerID, guid}]
	ok = ok && !s.now().After(batch.expires)
	s.cacheMu.Unlock()
	if !ok {
		return 0, ErrReleaseExpired
	}
	return s.Grab(ctx, mediaID, release)
}
