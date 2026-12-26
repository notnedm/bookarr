package store

import (
	"context"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// The download log and the queries behind "Bookarr Wrapped". Periods are
// half-open: from <= t < to. A userID of 0 means every user.

// RecordFileDownload logs a user's download of one library file.
func (s *Store) RecordFileDownload(ctx context.Context, userID, fileID int64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO download_events(user_id, book_id, media_type, file_id, created_at)
		SELECT ?, m.book_id, m.media_type, f.id, ? FROM media_files f JOIN book_media m ON m.id = f.media_id
		WHERE f.id = ?`, userID, formatTime(now()), fileID)
	return err
}

// RecordMediaDownload logs a user's "download all" of a media.
func (s *Store) RecordMediaDownload(ctx context.Context, userID, mediaID int64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO download_events(user_id, book_id, media_type, created_at)
		SELECT ?, book_id, media_type, ? FROM book_media WHERE id = ?`, userID, formatTime(now()), mediaID)
	return err
}

// FinishedShelf returns the books finished in the period, oldest first.
func (s *Store) FinishedShelf(ctx context.Context, userID int64, from, to time.Time) ([]ShelfBook, error) {
	return queryAll(ctx, s.DB, scanShelfBook, `SELECT `+shelfCols+` FROM user_books
		WHERE status = 'finished' AND finished_at >= ?1 AND finished_at < ?2 AND (?3 = 0 OR user_id = ?3)
		ORDER BY finished_at, title COLLATE NOCASE, book_foreign_id`, formatTime(from), formatTime(to), userID)
}

// FinishedPerUser counts the books each user finished in the period; users who
// finished none are absent.
func (s *Store) FinishedPerUser(ctx context.Context, from, to time.Time) (map[int64]int, error) {
	rows, err := queryAll(ctx, s.DB, func(r scanner, v *[2]int64) error { return r.Scan(&v[0], &v[1]) },
		`SELECT user_id, COUNT(*) FROM user_books
		WHERE status = 'finished' AND finished_at >= ? AND finished_at < ? GROUP BY user_id`,
		formatTime(from), formatTime(to))
	out := make(map[int64]int, len(rows))
	for _, v := range rows {
		out[v[0]] = int(v[1])
	}
	return out, err
}

// Activity counts what happened in a period.
type Activity struct {
	ShelfAdds    int
	LibraryBooks int // books added to the library, by anyone
	Requests     int
	Downloads    int
}

// CountActivity counts the user's (or everyone's) activity in the period.
func (s *Store) CountActivity(ctx context.Context, userID int64, from, to time.Time) (Activity, error) {
	var a Activity
	err := s.DB.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM user_books WHERE added_at >= ?1 AND added_at < ?2 AND (?3 = 0 OR user_id = ?3)),
		(SELECT COUNT(*) FROM books b WHERE b.created_at >= ?1 AND b.created_at < ?2
			AND EXISTS (SELECT 1 FROM book_media m WHERE m.book_id = b.id)),
		(SELECT COUNT(*) FROM requests WHERE created_at >= ?1 AND created_at < ?2 AND (?3 = 0 OR requested_by = ?3)),
		(SELECT COUNT(*) FROM download_events WHERE created_at >= ?1 AND created_at < ?2 AND (?3 = 0 OR user_id = ?3))`,
		formatTime(from), formatTime(to), userID).Scan(&a.ShelfAdds, &a.LibraryBooks, &a.Requests, &a.Downloads)
	return a, err
}

// MostRequested ranks book titles by requests made in the period.
func (s *Store) MostRequested(ctx context.Context, from, to time.Time, limit int) ([]model.WrappedCount, error) {
	return s.rankTitles(ctx, "requests", from, to, limit)
}

// MostDownloaded ranks book titles by downloads in the period.
func (s *Store) MostDownloaded(ctx context.Context, from, to time.Time, limit int) ([]model.WrappedCount, error) {
	return s.rankTitles(ctx, "download_events", from, to, limit)
}

// rankTitles counts the rows of table per book; table is a constant.
func (s *Store) rankTitles(ctx context.Context, table string, from, to time.Time, limit int) ([]model.WrappedCount, error) {
	return queryAll(ctx, s.DB, func(r scanner, c *model.WrappedCount) error { return r.Scan(&c.Name, &c.Count) },
		`SELECT b.title, COUNT(*) AS n FROM `+table+` e JOIN books b ON b.id = e.book_id
		WHERE e.created_at >= ? AND e.created_at < ?
		GROUP BY b.id ORDER BY n DESC, b.title COLLATE NOCASE LIMIT ?`, formatTime(from), formatTime(to), limit)
}
