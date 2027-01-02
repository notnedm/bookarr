package store

import (
	"context"
	"database/sql"
	"time"
)

// KoboDevice is one e-reader a user syncs.
type KoboDevice struct {
	ID         int64
	UserID     int64
	Name       string
	TokenHash  string
	BaseURL    string // where the device reaches Bookarr
	CreatedAt  time.Time
	LastSyncAt *time.Time // nil = never
	// KeepFinished also syncs the books the user has finished.
	KeepFinished bool
}

// States of a book on a device.
const (
	KoboSent     = "sent"
	KoboRemoved  = "removed"  // left the library
	KoboDeclined = "declined" // deleted on the device
)

// KoboBook is what a device was last told about one book.
type KoboBook struct {
	UUID    string
	MediaID int64
	Title   string
	Version string
	State   string
	// FirstRev and Rev are the sync batches that added and last sent the book.
	FirstRev int64
	Rev      int64
}

// KoboLibraryBook is an ebook with an EPUB file, as offered to devices.
type KoboLibraryBook struct {
	MediaID        int64
	ForeignID      string
	Title          string
	Authors        string // names separated by "\x1f", in order
	Description    string
	CoverURL       string
	Language       string
	Publisher      string
	PublishedDate  string
	Series         string
	SeriesPosition string
	AddedAt        time.Time
	File           MediaFile // the EPUB to send
}

const koboDeviceCols = `id, user_id, name, token_hash, base_url, created_at, last_sync_at, keep_finished`

func scanKoboDevice(row scanner, d *KoboDevice) error {
	return row.Scan(&d.ID, &d.UserID, &d.Name, &d.TokenHash, &d.BaseURL, timeCol{&d.CreatedAt}, nullTimeCol{&d.LastSyncAt}, &d.KeepFinished)
}

// CreateKoboDevice inserts d and sets its ID.
func (s *Store) CreateKoboDevice(ctx context.Context, d *KoboDevice) error {
	stamp(&d.CreatedAt)
	id, err := insert(ctx, s.DB, `INSERT INTO kobo_devices(user_id, name, token_hash, base_url, created_at, keep_finished)
		VALUES(?, ?, ?, ?, ?, ?)`,
		d.UserID, d.Name, d.TokenHash, d.BaseURL, formatTime(d.CreatedAt), d.KeepFinished)
	d.ID = id
	return err
}

// SetKoboKeepFinished sets whether a user's device keeps finished books and
// returns the device.
func (s *Store) SetKoboKeepFinished(ctx context.Context, userID, id int64, keep bool) (*KoboDevice, error) {
	return queryOne(ctx, s.DB, scanKoboDevice, `UPDATE kobo_devices SET keep_finished = ? WHERE id = ? AND user_id = ?
		RETURNING `+koboDeviceCols, keep, id, userID)
}

// KoboDevices returns a user's devices, oldest first.
func (s *Store) KoboDevices(ctx context.Context, userID int64) ([]KoboDevice, error) {
	return queryAll(ctx, s.DB, scanKoboDevice, `SELECT `+koboDeviceCols+` FROM kobo_devices WHERE user_id = ? ORDER BY id`, userID)
}

// KoboDeviceByToken returns the device whose token hashes to tokenHash.
func (s *Store) KoboDeviceByToken(ctx context.Context, tokenHash string) (*KoboDevice, error) {
	return queryOne(ctx, s.DB, scanKoboDevice, `SELECT `+koboDeviceCols+` FROM kobo_devices WHERE token_hash = ?`, tokenHash)
}

// DeleteKoboDevice removes a user's device.
func (s *Store) DeleteKoboDevice(ctx context.Context, userID, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM kobo_devices WHERE id = ? AND user_id = ?`, id, userID)
}

func scanKoboBook(row scanner, b *KoboBook) error {
	return row.Scan(&b.UUID, &b.MediaID, &b.Title, &b.Version, &b.State, &b.FirstRev, &b.Rev)
}

const koboBookCols = `uuid, media_id, title, version, state, first_rev, rev`

// KoboBooks returns everything a device was told about.
func (s *Store) KoboBooks(ctx context.Context, deviceID int64) ([]KoboBook, error) {
	return queryAll(ctx, s.DB, scanKoboBook, `SELECT `+koboBookCols+` FROM kobo_books WHERE device_id = ?`, deviceID)
}

// KoboBook returns one book a device was told about.
func (s *Store) KoboBook(ctx context.Context, deviceID int64, uuid string) (*KoboBook, error) {
	return queryOne(ctx, s.DB, scanKoboBook,
		`SELECT `+koboBookCols+` FROM kobo_books WHERE device_id = ? AND uuid = ?`, deviceID, uuid)
}

// SaveKoboSync records one sync of a device: with reset it first forgets what
// the device was told, then it stores the books sent.
func (s *Store) SaveKoboSync(ctx context.Context, deviceID int64, reset bool, books []KoboBook) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if reset {
			if _, err := tx.ExecContext(ctx, `DELETE FROM kobo_books WHERE device_id = ?`, deviceID); err != nil {
				return err
			}
		}
		for _, b := range books {
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO kobo_books(device_id, `+koboBookCols+`)
				VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
				deviceID, b.UUID, b.MediaID, b.Title, b.Version, b.State, b.FirstRev, b.Rev); err != nil {
				return err
			}
		}
		return exec1(ctx, tx, `UPDATE kobo_devices SET last_sync_at = ? WHERE id = ?`, formatTime(now()), deviceID)
	})
}

// DeclineKoboBook records that the device deleted a book, so that it is not
// sent again.
func (s *Store) DeclineKoboBook(ctx context.Context, deviceID int64, uuid string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE kobo_books SET state = ? WHERE device_id = ? AND uuid = ?`,
		KoboDeclined, deviceID, uuid)
	return err
}

// onReadingList matches a book b that user ?1 wants to read or is reading, or
// has finished when ?2 is true: what the user's devices sync.
const onReadingList = `EXISTS (SELECT 1 FROM user_books ub WHERE ub.user_id = ?1
	AND (ub.book_id = b.id OR ub.book_foreign_id = b.foreign_id)
	AND (ub.status IN ('want','reading') OR ?2 AND ub.status = 'finished'))`

// KoboLibrary returns the ebooks on userID's reading list that have an EPUB,
// with the finished ones when withFinished is set, ordered by media id; a
// non-zero mediaID selects that one only. A file that is already a KEPUB is
// preferred, then the largest.
func (s *Store) KoboLibrary(ctx context.Context, userID int64, withFinished bool, mediaID int64) ([]KoboLibraryBook, error) {
	query := `SELECT m.id, b.foreign_id, b.title,
		COALESCE((SELECT group_concat(a.name, char(31) ORDER BY ba.position)
			FROM book_authors ba JOIN authors a ON a.id = ba.author_id WHERE ba.book_id = b.id), ''),
		b.description, b.cover_url, b.language, b.publisher, b.published_date, b.series, b.series_position, m.added_at,
		f.id, f.path, f.size, f.added_at
		FROM book_media m JOIN books b ON b.id = m.book_id JOIN media_files f ON f.media_id = m.id
		WHERE m.media_type = 'ebook' AND f.format = 'epub' AND ` + onReadingList
	args := []any{userID, withFinished}
	if mediaID != 0 {
		query += ` AND m.id = ?3`
		args = append(args, mediaID)
	}
	query += ` ORDER BY m.id, (f.path LIKE '%.kepub.epub') DESC, f.size DESC, f.id`
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KoboLibraryBook{}
	for rows.Next() {
		var b KoboLibraryBook
		if err := rows.Scan(&b.MediaID, &b.ForeignID, &b.Title, &b.Authors, &b.Description, &b.CoverURL, &b.Language,
			&b.Publisher, &b.PublishedDate, &b.Series, &b.SeriesPosition, timeCol{&b.AddedAt},
			&b.File.ID, &b.File.Path, &b.File.Size, timeCol{&b.File.AddedAt}); err != nil {
			return nil, err
		}
		if n := len(out); n > 0 && out[n-1].MediaID == b.MediaID {
			continue
		}
		b.File.MediaID, b.File.Format = b.MediaID, "epub"
		out = append(out, b)
	}
	return out, rows.Err()
}
