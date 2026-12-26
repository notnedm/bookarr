package store

import (
	"context"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// The download log and the queries behind Bookarr Unbound. Periods are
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
func (s *Store) MostRequested(ctx context.Context, from, to time.Time, limit int) ([]model.UnboundCount, error) {
	return s.rankTitles(ctx, "requests", from, to, limit)
}

// MostDownloaded ranks book titles by downloads in the period.
func (s *Store) MostDownloaded(ctx context.Context, from, to time.Time, limit int) ([]model.UnboundCount, error) {
	return s.rankTitles(ctx, "download_events", from, to, limit)
}

// rankTitles counts the rows of table per book; table is a constant.
func (s *Store) rankTitles(ctx context.Context, table string, from, to time.Time, limit int) ([]model.UnboundCount, error) {
	return queryAll(ctx, s.DB, func(r scanner, c *model.UnboundCount) error { return r.Scan(&c.Name, &c.Count) },
		`SELECT b.title, COUNT(*) AS n FROM `+table+` e JOIN books b ON b.id = e.book_id
		WHERE e.created_at >= ? AND e.created_at < ?
		GROUP BY b.id ORDER BY n DESC, b.title COLLATE NOCASE LIMIT ?`, formatTime(from), formatTime(to), limit)
}

// UnboundYears lists, newest first, the years in loc in which the user has a
// finished shelf book, a request or a download.
func (s *Store) UnboundYears(ctx context.Context, userID int64, loc *time.Location) ([]int, error) {
	years := []int{}
	// Each query finds the newest activity before the years already listed, so
	// the cost follows the number of years, not the number of rows.
	before := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	for {
		var latest *time.Time
		err := s.DB.QueryRowContext(ctx, `SELECT MAX(t) FROM (
			SELECT MAX(finished_at) AS t FROM user_books WHERE user_id = ?1 AND status = 'finished' AND finished_at < ?2
			UNION ALL SELECT MAX(created_at) FROM requests WHERE requested_by = ?1 AND created_at < ?2
			UNION ALL SELECT MAX(created_at) FROM download_events WHERE user_id = ?1 AND created_at < ?2)`,
			userID, formatTime(before)).Scan(nullTimeCol{&latest})
		if err != nil || latest == nil {
			return years, err
		}
		year := latest.In(loc).Year()
		years = append(years, year)
		before = time.Date(year, 1, 1, 0, 0, 0, 0, loc)
	}
}

// Snapshot copies the metadata the shelf and Unbound need from w.
func (b *ShelfBook) Snapshot(w *model.Work) {
	b.Title, b.Author, b.CoverURL = w.Title, "", w.CoverURL
	if len(w.Authors) > 0 {
		b.Author = w.Authors[0].Name
	}
	b.PageCount, b.Genres, b.Series, b.PublishedDate = w.PageCount, w.Genres, w.Series, w.PublishedDate
	b.DurationSeconds = 0
	if w.Audiobook != nil {
		b.DurationSeconds = w.Audiobook.DurationSeconds
	}
}
