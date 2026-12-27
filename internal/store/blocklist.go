package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// BlocklistEntry is a row of blocklist.
type BlocklistEntry struct {
	ID          int64
	MediaID     int64
	GUID        string
	SourceTitle string
	Indexer     string
	Reason      string
	CreatedAt   time.Time
	InfoURL     string // the release's page on its indexer, when known
}

const blocklistCols = `id, media_id, guid, source_title, indexer, reason, created_at, info_url`

func scanBlocklist(r scanner, b *BlocklistEntry) error {
	return r.Scan(&b.ID, &b.MediaID, &b.GUID, &b.SourceTitle, &b.Indexer, &b.Reason, timeCol{&b.CreatedAt}, &b.InfoURL)
}

// The entry's info URL defaults to that of the download of the same release.
const insertBlocklist = `INSERT INTO blocklist(media_id, guid, source_title, indexer, reason, created_at, info_url)
	SELECT ?1, ?2, ?3, ?4, ?5, ?6, COALESCE(NULLIF(?7, ''),
		(SELECT info_url FROM downloads WHERE ?2 <> '' AND guid = ?2 AND info_url <> '' ORDER BY id DESC LIMIT 1), '')`

func blocklistArgs(b *BlocklistEntry) []any {
	stamp(&b.CreatedAt)
	return []any{b.MediaID, b.GUID, b.SourceTitle, b.Indexer, b.Reason, formatTime(b.CreatedAt), b.InfoURL}
}

// AddBlocklist inserts b and sets its ID.
func (s *Store) AddBlocklist(ctx context.Context, b *BlocklistEntry) error {
	id, err := insert(ctx, s.DB, insertBlocklist, blocklistArgs(b)...)
	b.ID = id
	return err
}

// AddBlocklistOnce inserts b unless its media already blocks the release: the
// same GUID, or the same title when b has none. It reports whether it did, and
// then completes b from the stored row.
func (s *Store) AddBlocklistOnce(ctx context.Context, b *BlocklistEntry) (bool, error) {
	err := scanBlocklist(s.DB.QueryRowContext(ctx, insertBlocklist+`
		WHERE NOT EXISTS (SELECT 1 FROM blocklist WHERE media_id = ?1
			AND CASE WHEN ?2 <> '' THEN guid = ?2 ELSE source_title = ?3 COLLATE NOCASE END)
		RETURNING `+blocklistCols, blocklistArgs(b)...), b)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// ListBlocklist returns every entry, newest first.
func (s *Store) ListBlocklist(ctx context.Context) ([]BlocklistEntry, error) {
	return queryAll(ctx, s.DB, scanBlocklist, `SELECT `+blocklistCols+` FROM blocklist ORDER BY id DESC`)
}

// MediaBlocklist returns the entries of one media.
func (s *Store) MediaBlocklist(ctx context.Context, mediaID int64) ([]BlocklistEntry, error) {
	return queryAll(ctx, s.DB, scanBlocklist, `SELECT `+blocklistCols+` FROM blocklist WHERE media_id = ? ORDER BY id DESC`, mediaID)
}

// BlocklistForMedia returns the entries of the given media.
func (s *Store) BlocklistForMedia(ctx context.Context, mediaIDs []int64) ([]BlocklistEntry, error) {
	if len(mediaIDs) == 0 {
		return nil, nil
	}
	list, err := idList(mediaIDs)
	if err != nil {
		return nil, err
	}
	return queryAll(ctx, s.DB, scanBlocklist,
		`SELECT `+blocklistCols+` FROM blocklist WHERE media_id IN (SELECT value FROM json_each(?))`, list)
}

// DeleteBlocklist removes an entry.
func (s *Store) DeleteBlocklist(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM blocklist WHERE id = ?`, id)
}
