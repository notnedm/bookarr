package store

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"
)

// MetadataCache is the persistent cache of third-party metadata responses
// (metadata.Store) over metadata_cache. Failures are logged and otherwise read
// as misses: the cache is never required for correctness.
type MetadataCache struct{ St *Store }

// Get returns the unexpired value of key.
func (c MetadataCache) Get(ctx context.Context, key string) ([]byte, bool) {
	var value []byte
	err := c.St.DB.QueryRowContext(ctx, `SELECT value FROM metadata_cache WHERE key = ? AND expires_at > ?`,
		key, formatTime(now())).Scan(&value)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
			slog.Warn("metadata cache read failed", "error", err)
		}
		return nil, false
	}
	return value, true
}

// Set stores value under key for ttl.
func (c MetadataCache) Set(ctx context.Context, key string, value []byte, ttl time.Duration) {
	_, err := c.St.DB.ExecContext(ctx, `INSERT INTO metadata_cache(key, value, expires_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, expires_at=excluded.expires_at`,
		key, value, formatTime(now().Add(ttl)))
	if err != nil && ctx.Err() == nil {
		slog.Warn("metadata cache write failed", "error", err)
	}
}

// PurgeMetadataCache deletes the expired metadata cache rows.
func (s *Store) PurgeMetadataCache(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM metadata_cache WHERE expires_at <= ?`, formatTime(now()))
	return err
}

// CachedImage is a row of image_cache.
type CachedImage struct {
	Hash        string // sha256 hex of URL
	URL         string
	ContentType string
	Size        int64
	FetchedAt   time.Time
	AccessedAt  time.Time
}

// libraryImageURLs selects every cover URL of a library book.
const libraryImageURLs = `SELECT b.cover_url FROM books b
		WHERE b.cover_url != '' AND EXISTS (SELECT 1 FROM book_media m WHERE m.book_id = b.id)
	UNION
	SELECT json_extract(b.audiobook, '$.coverUrl') FROM books b
		WHERE b.audiobook != '' AND json_extract(b.audiobook, '$.coverUrl') != ''
			AND EXISTS (SELECT 1 FROM book_media m WHERE m.book_id = b.id)`

// GetImage returns the cache row of hash.
func (s *Store) GetImage(ctx context.Context, hash string) (*CachedImage, error) {
	return queryOne(ctx, s.DB, func(r scanner, i *CachedImage) error {
		return r.Scan(&i.Hash, &i.URL, &i.ContentType, &i.Size, timeCol{&i.FetchedAt}, timeCol{&i.AccessedAt})
	}, `SELECT hash, url, content_type, size, fetched_at, accessed_at FROM image_cache WHERE hash = ?`, hash)
}

// PutImage inserts or replaces a cache row.
func (s *Store) PutImage(ctx context.Context, i CachedImage) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO image_cache(hash, url, content_type, size, fetched_at, accessed_at)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(hash) DO UPDATE SET content_type=excluded.content_type, size=excluded.size,
			fetched_at=excluded.fetched_at, accessed_at=excluded.accessed_at`,
		i.Hash, i.URL, i.ContentType, i.Size, formatTime(i.FetchedAt), formatTime(i.AccessedAt))
	return err
}

// TouchImage records an access of a cached image.
func (s *Store) TouchImage(ctx context.Context, hash string, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE image_cache SET accessed_at = ? WHERE hash = ?`, formatTime(at), hash)
	return err
}

// DeleteImage removes a cache row, if present.
func (s *Store) DeleteImage(ctx context.Context, hash string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM image_cache WHERE hash = ?`, hash)
	return err
}

// IsLibraryImage reports whether url is a cover of a library book.
func (s *Store) IsLibraryImage(ctx context.Context, url string) (found bool, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT ? IN (`+libraryImageURLs+`)`, url).Scan(&found)
	return found, err
}

// EvictableImages returns the hashes of the images to drop: among those no
// library book references, the ones fetched before expired and, keeping the
// most recently accessed, those beyond maxBytes in total.
func (s *Store) EvictableImages(ctx context.Context, expired time.Time, maxBytes int64) ([]string, error) {
	return queryAll(ctx, s.DB, func(r scanner, hash *string) error { return r.Scan(hash) },
		`SELECT hash FROM (
			SELECT hash, fetched_at, SUM(CASE WHEN fetched_at >= ?1 THEN size ELSE 0 END)
				OVER (ORDER BY accessed_at DESC, fetched_at DESC, hash) AS kept
			FROM image_cache WHERE url NOT IN (`+libraryImageURLs+`)
		) WHERE fetched_at < ?1 OR kept > ?2`, formatTime(expired), maxBytes)
}
