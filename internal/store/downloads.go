package store

import (
	"context"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// Download is a row of downloads.
type Download struct {
	ID               int64
	MediaID          int64 // 0 = media deleted
	DownloadClientID int64 // 0 = client deleted
	ClientItemID     string
	ReleaseTitle     string
	Indexer          string
	GUID             string
	Protocol         string // "" is stored as torrent
	Size             int64
	Status           model.DownloadStatus // "" is stored as queued
	Progress         float64              // 0..1
	ETASeconds       int64
	Error            string
	Message          string // what a queued download waits for; not an error
	AddedAt          time.Time
	UpdatedAt        time.Time
	ImportedAt       *time.Time
	Source           string // "manual" when added by hand, "" when grabbed from an indexer
	InfoURL          string // the release's page on its indexer; never a download link
}

const downloadCols = `id, COALESCE(media_id,0), COALESCE(download_client_id,0), client_item_id, release_title, indexer, guid,
	protocol, size, status, progress, eta_seconds, error, added_at, updated_at, imported_at, source, info_url, message`

// activeDownload matches downloads that are still being worked on.
const activeDownload = `status NOT IN ('imported','failed')`

func scanDownload(r scanner, d *Download) error {
	return r.Scan(&d.ID, &d.MediaID, &d.DownloadClientID, &d.ClientItemID, &d.ReleaseTitle, &d.Indexer, &d.GUID,
		&d.Protocol, &d.Size, &d.Status, &d.Progress, &d.ETASeconds, &d.Error,
		timeCol{&d.AddedAt}, timeCol{&d.UpdatedAt}, nullTimeCol{&d.ImportedAt}, &d.Source, &d.InfoURL, &d.Message)
}

// CreateDownload inserts d and sets its ID and timestamps.
func (s *Store) CreateDownload(ctx context.Context, d *Download) error {
	if d.Protocol == "" {
		d.Protocol = "torrent"
	}
	if d.Status == "" {
		d.Status = model.DownloadQueued
	}
	stamp(&d.AddedAt)
	d.UpdatedAt = d.AddedAt
	id, err := insert(ctx, s.DB, `INSERT INTO downloads(media_id, download_client_id, client_item_id, release_title, indexer,
			guid, protocol, size, status, progress, eta_seconds, error, added_at, updated_at, imported_at, source, info_url,
			message)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		nullID(d.MediaID), nullID(d.DownloadClientID), d.ClientItemID, d.ReleaseTitle, d.Indexer, d.GUID, d.Protocol,
		d.Size, d.Status, d.Progress, d.ETASeconds, d.Error, formatTime(d.AddedAt), formatTime(d.UpdatedAt),
		formatTimePtr(d.ImportedAt), d.Source, d.InfoURL, d.Message)
	d.ID = id
	return err
}

// GetDownload returns the download with id.
func (s *Store) GetDownload(ctx context.Context, id int64) (*Download, error) {
	return queryOne(ctx, s.DB, scanDownload, `SELECT `+downloadCols+` FROM downloads WHERE id = ?`, id)
}

// ListDownloads returns downloads in any of the given states (all when none
// are given), oldest first.
func (s *Store) ListDownloads(ctx context.Context, statuses ...model.DownloadStatus) ([]Download, error) {
	list, err := jsonList(statuses)
	if err != nil {
		return nil, err
	}
	return queryAll(ctx, s.DB, scanDownload, `SELECT `+downloadCols+` FROM downloads
		WHERE ?1 = '[]' OR status IN (SELECT value FROM json_each(?1)) ORDER BY id`, list)
}

// ActiveDownloads returns downloads that are neither imported nor failed,
// oldest first.
func (s *Store) ActiveDownloads(ctx context.Context) ([]Download, error) {
	return queryAll(ctx, s.DB, scanDownload, `SELECT `+downloadCols+` FROM downloads WHERE `+activeDownload+` ORDER BY id`)
}

// ActiveDownloadsByMediaIDs returns the newest active download of each of the
// given media, keyed by media id. A pack counts for every media it covers.
func (s *Store) ActiveDownloadsByMediaIDs(ctx context.Context, mediaIDs []int64) (map[int64]Download, error) {
	out := make(map[int64]Download, len(mediaIDs))
	if len(mediaIDs) == 0 {
		return out, nil
	}
	active, err := s.ActiveDownloads(ctx) // oldest first: the newest wins
	if err != nil {
		return nil, err
	}
	covered, err := s.DownloadMedia(ctx, active)
	if err != nil {
		return nil, err
	}
	wanted := make(map[int64]bool, len(mediaIDs))
	for _, id := range mediaIDs {
		wanted[id] = true
	}
	for _, d := range active {
		for _, id := range covered[d.ID] {
			if wanted[id] {
				out[id] = d
			}
		}
	}
	return out, nil
}

// UpdateDownload writes every mutable column of d.
func (s *Store) UpdateDownload(ctx context.Context, d *Download) error {
	d.UpdatedAt = now()
	return exec1(ctx, s.DB, `UPDATE downloads SET media_id=?, download_client_id=?, client_item_id=?, size=?, status=?,
			progress=?, eta_seconds=?, error=?, message=?, updated_at=?, imported_at=? WHERE id=?`,
		nullID(d.MediaID), nullID(d.DownloadClientID), d.ClientItemID, d.Size, d.Status, d.Progress, d.ETASeconds,
		d.Error, d.Message, formatTime(d.UpdatedAt), formatTimePtr(d.ImportedAt), d.ID)
}

// DeleteDownload removes a download record. Removing a failed one also drops
// the earlier failed attempts it covers every media of, which would otherwise
// surface again.
func (s *Store) DeleteDownload(ctx context.Context, id int64) error {
	if _, err := s.DB.ExecContext(ctx, `WITH cover(download_id, media_id) AS (
			SELECT id, media_id FROM downloads WHERE media_id IS NOT NULL
			UNION SELECT download_id, media_id FROM download_media)
		DELETE FROM downloads WHERE status = 'failed' AND id < ?1
			AND EXISTS (SELECT 1 FROM downloads r WHERE r.id = ?1 AND r.status = 'failed')
			AND EXISTS (SELECT 1 FROM cover WHERE download_id = downloads.id)
			AND NOT EXISTS (SELECT media_id FROM cover WHERE download_id = downloads.id
				EXCEPT SELECT media_id FROM cover WHERE download_id = ?1)`, id); err != nil {
		return err
	}
	return exec1(ctx, s.DB, `DELETE FROM downloads WHERE id = ?`, id)
}
