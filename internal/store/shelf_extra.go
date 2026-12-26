package store

import (
	"context"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// The reading shelf (user_books): one row per user and work, carrying a
// metadata snapshot so it works without library rows.

// ShelfBook is a row of user_books.
type ShelfBook struct {
	model.ShelfEntry
	UserID    int64
	ForeignID string
	BookID    int64 // library book, 0 = not in the library
	UpdatedAt time.Time

	Title           string
	Author          string
	CoverURL        string
	PageCount       int
	DurationSeconds int
	Genres          []string
	Series          string
	PublishedDate   string
}

// ShelfRef is the shelf state of one row, without its snapshot.
type ShelfRef struct {
	model.ShelfEntry
	ForeignID string
	BookID    int64
}

const shelfEntryCols = `status, COALESCE(media_type,''), COALESCE(rating,0), added_at, started_at, finished_at`

const shelfCols = `user_id, book_foreign_id, COALESCE(book_id,0), updated_at, title, author, cover_url, page_count,
	duration_seconds, genres, series, published_date, ` + shelfEntryCols

func entryDest(e *model.ShelfEntry) []any {
	return []any{&e.Status, &e.MediaType, &e.Rating, timeCol{&e.AddedAt}, nullTimeCol{&e.StartedAt}, nullTimeCol{&e.FinishedAt}}
}

// ClampShelfDates moves a start that lies after the finish back to it.
func ClampShelfDates(e *model.ShelfEntry) {
	if e.StartedAt != nil && e.FinishedAt != nil && e.StartedAt.After(*e.FinishedAt) {
		t := *e.FinishedAt
		e.StartedAt = &t
	}
}

func scanShelfBook(r scanner, b *ShelfBook) error {
	err := r.Scan(append([]any{&b.UserID, &b.ForeignID, &b.BookID, timeCol{&b.UpdatedAt}, &b.Title, &b.Author, &b.CoverURL,
		&b.PageCount, &b.DurationSeconds, jsonCol{&b.Genres}, &b.Series, &b.PublishedDate}, entryDest(&b.ShelfEntry)...)...)
	ClampShelfDates(&b.ShelfEntry)
	return err
}

// FindShelfBook returns the user's row for foreignID or, when bookID is not 0,
// for that library book under another provider's id.
func (s *Store) FindShelfBook(ctx context.Context, userID int64, foreignID string, bookID int64) (*ShelfBook, error) {
	return queryOne(ctx, s.DB, scanShelfBook, `SELECT `+shelfCols+` FROM user_books
		WHERE user_id = ?1 AND (book_foreign_id = ?2 OR (?3 <> 0 AND book_id = ?3))
		ORDER BY book_foreign_id = ?2 DESC, updated_at DESC LIMIT 1`, userID, foreignID, bookID)
}

// UpsertShelfBook writes b, keyed by user and foreign id, and sets its AddedAt
// and UpdatedAt.
func (s *Store) UpsertShelfBook(ctx context.Context, b *ShelfBook) error {
	genres, err := jsonList(b.Genres)
	if err != nil {
		return err
	}
	stamp(&b.AddedAt)
	b.UpdatedAt = now()
	var mediaType, rating any
	if b.MediaType != "" {
		mediaType = b.MediaType
	}
	if b.Rating != 0 {
		rating = b.Rating
	}
	return s.DB.QueryRowContext(ctx, `INSERT INTO user_books(user_id, book_foreign_id, book_id, status, media_type, rating,
			title, author, cover_url, page_count, duration_seconds, genres, series, published_date,
			added_at, started_at, finished_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id, book_foreign_id) DO UPDATE SET book_id=excluded.book_id, status=excluded.status,
			media_type=excluded.media_type, rating=excluded.rating, title=excluded.title, author=excluded.author,
			cover_url=excluded.cover_url, page_count=excluded.page_count, duration_seconds=excluded.duration_seconds,
			genres=excluded.genres, series=excluded.series, published_date=excluded.published_date,
			started_at=excluded.started_at, finished_at=excluded.finished_at, updated_at=excluded.updated_at
		RETURNING added_at`,
		b.UserID, b.ForeignID, nullID(b.BookID), b.Status, mediaType, rating,
		b.Title, b.Author, b.CoverURL, b.PageCount, b.DurationSeconds, genres, b.Series, b.PublishedDate,
		formatTime(b.AddedAt), formatTimePtr(b.StartedAt), formatTimePtr(b.FinishedAt), formatTime(b.UpdatedAt),
	).Scan(timeCol{&b.AddedAt})
}

// DeleteShelfBook removes the user's rows for foreignID or, when bookID is not
// 0, for that library book. Removing nothing is not an error.
func (s *Store) DeleteShelfBook(ctx context.Context, userID int64, foreignID string, bookID int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM user_books
		WHERE user_id = ?1 AND (book_foreign_id = ?2 OR (?3 <> 0 AND book_id = ?3))`, userID, foreignID, bookID)
	return err
}

// ListShelf returns one page of a user's shelf and the total match count.
// status "" means every status; sort is "title", "added" or "updated" (the
// default).
func (s *Store) ListShelf(ctx context.Context, userID int64, status model.ShelfStatus, sort string, limit, offset int) ([]ShelfBook, int, error) {
	const where = ` FROM user_books WHERE user_id = ?1 AND (?2 = '' OR status = ?2)`
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+where, userID, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := `updated_at DESC, added_at DESC, book_foreign_id`
	switch sort {
	case "added":
		order = `added_at DESC, book_foreign_id`
	case "title":
		order = `title COLLATE NOCASE, book_foreign_id`
	}
	rows, err := queryAll(ctx, s.DB, scanShelfBook,
		`SELECT `+shelfCols+where+` ORDER BY `+order+` LIMIT ?3 OFFSET ?4`, userID, status, limit, offset)
	return rows, total, err
}

// ShelfCounts is the number of books on a user's shelf per status.
type ShelfCounts struct {
	Want     int `json:"want"`
	Reading  int `json:"reading"`
	Finished int `json:"finished"`
}

// CountShelf counts the user's shelf by status.
func (s *Store) CountShelf(ctx context.Context, userID int64) (ShelfCounts, error) {
	var c ShelfCounts
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE status = 'want'),
		COUNT(*) FILTER (WHERE status = 'reading'), COUNT(*) FILTER (WHERE status = 'finished')
		FROM user_books WHERE user_id = ?`, userID).Scan(&c.Want, &c.Reading, &c.Finished)
	return c, err
}

// ShelfRefs returns the user's rows matching any of the foreign ids or library
// book ids, oldest update first.
func (s *Store) ShelfRefs(ctx context.Context, userID int64, foreignIDs []string, bookIDs []int64) ([]ShelfRef, error) {
	if len(foreignIDs) == 0 && len(bookIDs) == 0 {
		return nil, nil
	}
	foreign, err := idList(foreignIDs)
	if err != nil {
		return nil, err
	}
	ids, err := idList(bookIDs)
	if err != nil {
		return nil, err
	}
	return queryAll(ctx, s.DB, func(r scanner, ref *ShelfRef) error {
		err := r.Scan(append([]any{&ref.ForeignID, &ref.BookID}, entryDest(&ref.ShelfEntry)...)...)
		ClampShelfDates(&ref.ShelfEntry)
		return err
	}, `SELECT book_foreign_id, COALESCE(book_id,0), `+shelfEntryCols+` FROM user_books
		WHERE user_id = ? AND (book_foreign_id IN (SELECT value FROM json_each(?))
			OR book_id IN (SELECT value FROM json_each(?)))
		ORDER BY updated_at`, userID, foreign, ids)
}

// LinkShelfBook points unlinked shelf rows at the library book b, stored from
// w, when their foreign id is one of the ids either of them carries.
func (s *Store) LinkShelfBook(ctx context.Context, b *Book, w *model.Work) error {
	ids := []string{w.ForeignID, b.ForeignID}
	asin := ""
	if b.Audiobook != nil {
		asin = b.Audiobook.ASIN
	}
	for _, p := range [...]struct{ prefix, id string }{
		{"ol:", b.OpenLibraryID}, {"hc:", b.HardcoverID}, {"gb:", b.GoogleID}, {"audible:", asin},
	} {
		if p.id != "" {
			ids = append(ids, p.prefix+p.id)
		}
	}
	list, err := idList(ids)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE user_books SET book_id = ?
		WHERE book_id IS NULL AND book_foreign_id IN (SELECT value FROM json_each(?))`, b.ID, list)
	return err
}

// ShelfWatchers returns the users who want to read or are reading the book.
func (s *Store) ShelfWatchers(ctx context.Context, bookID int64, foreignID string) ([]int64, error) {
	return queryAll(ctx, s.DB, func(r scanner, id *int64) error { return r.Scan(id) },
		`SELECT DISTINCT user_id FROM user_books
		WHERE (book_id = ? OR book_foreign_id = ?) AND status IN ('want','reading') ORDER BY user_id`, bookID, foreignID)
}
