package store

import (
	"context"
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
}

const blocklistCols = `id, media_id, guid, source_title, indexer, reason, created_at`

func scanBlocklist(r scanner, b *BlocklistEntry) error {
	return r.Scan(&b.ID, &b.MediaID, &b.GUID, &b.SourceTitle, &b.Indexer, &b.Reason, timeCol{&b.CreatedAt})
}

// AddBlocklist inserts b and sets its ID.
func (s *Store) AddBlocklist(ctx context.Context, b *BlocklistEntry) error {
	stamp(&b.CreatedAt)
	id, err := insert(ctx, s.DB, `INSERT INTO blocklist(media_id, guid, source_title, indexer, reason, created_at) VALUES(?,?,?,?,?,?)`,
		b.MediaID, b.GUID, b.SourceTitle, b.Indexer, b.Reason, formatTime(b.CreatedAt))
	b.ID = id
	return err
}

// ListBlocklist returns every entry, newest first.
func (s *Store) ListBlocklist(ctx context.Context) ([]BlocklistEntry, error) {
	return queryAll(ctx, s.DB, scanBlocklist, `SELECT `+blocklistCols+` FROM blocklist ORDER BY id DESC`)
}

// MediaBlocklist returns the entries of one media.
func (s *Store) MediaBlocklist(ctx context.Context, mediaID int64) ([]BlocklistEntry, error) {
	return queryAll(ctx, s.DB, scanBlocklist, `SELECT `+blocklistCols+` FROM blocklist WHERE media_id = ? ORDER BY id DESC`, mediaID)
}

// DeleteBlocklist removes an entry.
func (s *Store) DeleteBlocklist(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM blocklist WHERE id = ?`, id)
}
