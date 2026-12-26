package store

import (
	"context"
	"database/sql"
)

// DetachDownloadMedia stops a pack download covering mediaID. When that was the
// download's own media, newPrimary takes its place.
func (s *Store) DetachDownloadMedia(ctx context.Context, downloadID, mediaID, newPrimary int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM download_media WHERE download_id = ? AND media_id = ?`,
			downloadID, mediaID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE downloads SET media_id = ?, updated_at = ? WHERE id = ? AND media_id = ?`,
			newPrimary, formatTime(now()), downloadID, mediaID)
		return err
	})
}
