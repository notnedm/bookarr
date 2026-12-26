package store

import (
	"context"

	"github.com/notnedm/bookarr/internal/model"
)

// unretriedFailed matches the failed downloads d that still need attention:
// they cover a monitored media that is still missing and has not been grabbed
// again since.
const unretriedFailed = `d.status = 'failed' AND EXISTS (
	SELECT 1 FROM book_media m
	WHERE (m.id = d.media_id OR m.id IN (SELECT media_id FROM download_media WHERE download_id = d.id))
		AND m.monitored AND m.status = 'missing'
		AND NOT EXISTS (SELECT 1 FROM downloads n WHERE n.id > d.id
			AND (n.media_id = m.id OR n.id IN (SELECT download_id FROM download_media WHERE media_id = m.id))))`

// FailedDownloads returns the failed downloads neither retried nor removed,
// oldest first.
func (s *Store) FailedDownloads(ctx context.Context) ([]Download, error) {
	return queryAll(ctx, s.DB, scanDownload,
		`SELECT `+downloadCols+` FROM downloads d WHERE `+unretriedFailed+` ORDER BY id`)
}

// CountBlockedAndFailed counts the downloads waiting for a manual import and
// those FailedDownloads lists.
func (s *Store) CountBlockedAndFailed(ctx context.Context) (blocked, failed int, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM downloads WHERE status = ?),
		(SELECT COUNT(*) FROM downloads d WHERE `+unretriedFailed+`)`, model.DownloadImportBlocked,
	).Scan(&blocked, &failed)
	return blocked, failed, err
}
