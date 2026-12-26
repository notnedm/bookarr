package store

import (
	"context"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// MediaState is the stored state of a book_media row.
type MediaState string

const (
	MediaMissing     MediaState = "missing"
	MediaDownloading MediaState = "downloading"
	MediaAvailable   MediaState = "available"
)

// BookMedia is a row of book_media: one media type of a library book.
type BookMedia struct {
	ID               int64
	BookID           int64
	MediaType        model.MediaType
	Monitored        bool
	Status           MediaState // "" is stored as missing
	QualityProfileID int64      // 0 = none
	RootFolderID     int64      // 0 = none
	Path             string     // absolute folder
	AddedAt          time.Time
}

const mediaCols = `id, book_id, media_type, monitored, status, COALESCE(quality_profile_id,0), COALESCE(root_folder_id,0), path, added_at`

func scanMedia(r scanner, m *BookMedia) error {
	return r.Scan(&m.ID, &m.BookID, &m.MediaType, &m.Monitored, &m.Status, &m.QualityProfileID, &m.RootFolderID,
		&m.Path, timeCol{&m.AddedAt})
}

// CreateMedia inserts m and sets its ID. (BookID, MediaType) is unique.
func (s *Store) CreateMedia(ctx context.Context, m *BookMedia) error {
	if m.Status == "" {
		m.Status = MediaMissing
	}
	stamp(&m.AddedAt)
	id, err := insert(ctx, s.DB, `INSERT INTO book_media(book_id, media_type, monitored, status, quality_profile_id, root_folder_id, path, added_at)
		VALUES(?,?,?,?,?,?,?,?)`,
		m.BookID, m.MediaType, m.Monitored, m.Status, nullID(m.QualityProfileID), nullID(m.RootFolderID), m.Path, formatTime(m.AddedAt))
	m.ID = id
	return err
}

// GetMedia returns the media row with id.
func (s *Store) GetMedia(ctx context.Context, id int64) (*BookMedia, error) {
	return queryOne(ctx, s.DB, scanMedia, `SELECT `+mediaCols+` FROM book_media WHERE id = ?`, id)
}

// GetBookMedia returns one media type of a book.
func (s *Store) GetBookMedia(ctx context.Context, bookID int64, mt model.MediaType) (*BookMedia, error) {
	return queryOne(ctx, s.DB, scanMedia, `SELECT `+mediaCols+` FROM book_media WHERE book_id = ? AND media_type = ?`, bookID, mt)
}

// ListMedia returns every media row (library scans).
func (s *Store) ListMedia(ctx context.Context) ([]BookMedia, error) {
	return queryAll(ctx, s.DB, scanMedia, `SELECT `+mediaCols+` FROM book_media ORDER BY id`)
}

// ListMonitoredMedia returns monitored media in any of the given states
// (missing search and upgrades).
func (s *Store) ListMonitoredMedia(ctx context.Context, states ...MediaState) ([]BookMedia, error) {
	list, err := jsonList(states)
	if err != nil {
		return nil, err
	}
	return queryAll(ctx, s.DB, scanMedia, `SELECT `+mediaCols+` FROM book_media
		WHERE monitored = 1 AND status IN (SELECT value FROM json_each(?)) ORDER BY id`, list)
}

// MediaByBookIDs returns the media rows of the given books, keyed by book id.
func (s *Store) MediaByBookIDs(ctx context.Context, bookIDs []int64) (map[int64][]BookMedia, error) {
	out := make(map[int64][]BookMedia, len(bookIDs))
	if len(bookIDs) == 0 {
		return out, nil
	}
	list, err := idList(bookIDs)
	if err != nil {
		return nil, err
	}
	rows, err := queryAll(ctx, s.DB, scanMedia,
		`SELECT `+mediaCols+` FROM book_media WHERE book_id IN (SELECT value FROM json_each(?)) ORDER BY id`, list)
	for _, m := range rows {
		out[m.BookID] = append(out[m.BookID], m)
	}
	return out, err
}

// UpdateMedia writes every mutable column of m.
func (s *Store) UpdateMedia(ctx context.Context, m *BookMedia) error {
	return exec1(ctx, s.DB, `UPDATE book_media SET monitored=?, status=?, quality_profile_id=?, root_folder_id=?, path=? WHERE id=?`,
		m.Monitored, m.Status, nullID(m.QualityProfileID), nullID(m.RootFolderID), m.Path, m.ID)
}

// SetMediaStatus changes only the status of a media row.
func (s *Store) SetMediaStatus(ctx context.Context, id int64, status MediaState) error {
	return exec1(ctx, s.DB, `UPDATE book_media SET status = ? WHERE id = ?`, status, id)
}

// DeleteMedia removes a media row and its file records.
func (s *Store) DeleteMedia(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM book_media WHERE id = ?`, id)
}
