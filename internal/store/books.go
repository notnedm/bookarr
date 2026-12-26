package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// Book is a row of books together with its authors in position order.
type Book struct {
	ID             int64
	ForeignID      string
	Title          string
	Subtitle       string
	SortTitle      string // derived from Title when empty
	Description    string
	CoverURL       string
	Language       string
	PublishedDate  string
	Publisher      string
	PageCount      int
	Series         string
	SeriesPosition string
	ISBN10         string
	ISBN13         string
	OpenLibraryID  string
	GoogleID       string
	HardcoverID    string
	Genres         []string
	Rating         float64
	RatingCount    int
	Audiobook      *model.AudiobookInfo
	Authors        []model.AuthorRef
	CreatedAt      time.Time
	UpdatedAt      time.Time
	RefreshedAt    *time.Time
}

// LibraryFilter selects library books, i.e. books with at least one
// book_media row. MediaType, Status and Monitored must all hold for the same
// media row.
type LibraryFilter struct {
	MediaType model.MediaType // "" = any
	Status    string          // "" or "all", or a MediaState
	Monitored *bool
	Query     string // substring of title, series or author name
	Sort      string // "title" (default) | "added" (newest first) | "author"
	// AvailableOnly restricts to books with an available media (of MediaType
	// when set), regardless of the other media filters.
	AvailableOnly bool
	Limit         int // <= 0 = no limit
	Offset        int
}

const bookCols = `b.id, b.foreign_id, b.title, b.subtitle, b.sort_title, b.description, b.cover_url, b.language,
	b.published_date, b.publisher, b.page_count, b.series, b.series_position, b.isbn10, b.isbn13, b.open_library_id,
	b.google_id, b.hardcover_id, b.genres, b.rating, b.rating_count, b.audiobook, b.created_at, b.updated_at, b.refreshed_at`

func scanBook(r scanner, b *Book) error {
	return r.Scan(&b.ID, &b.ForeignID, &b.Title, &b.Subtitle, &b.SortTitle, &b.Description, &b.CoverURL, &b.Language,
		&b.PublishedDate, &b.Publisher, &b.PageCount, &b.Series, &b.SeriesPosition, &b.ISBN10, &b.ISBN13, &b.OpenLibraryID,
		&b.GoogleID, &b.HardcoverID, jsonCol{&b.Genres}, &b.Rating, &b.RatingCount, jsonCol{&b.Audiobook},
		timeCol{&b.CreatedAt}, timeCol{&b.UpdatedAt}, nullTimeCol{&b.RefreshedAt})
}

// UpsertBook inserts or updates a book keyed by ForeignID and sets b.ID and its
// timestamps. A non-nil b.Authors replaces the book's authors; nil keeps them.
// A nil b.RefreshedAt keeps the stored value.
func (s *Store) UpsertBook(ctx context.Context, b *Book) error {
	if b.SortTitle == "" {
		b.SortTitle = sortTitle(b.Title)
	}
	genres, err := jsonList(b.Genres)
	if err != nil {
		return err
	}
	audiobook := ""
	if b.Audiobook != nil {
		raw, err := json.Marshal(b.Audiobook)
		if err != nil {
			return err
		}
		audiobook = string(raw)
	}
	ts := formatTime(now())
	return s.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `INSERT INTO books(foreign_id, title, subtitle, sort_title, description, cover_url,
				language, published_date, publisher, page_count, series, series_position, isbn10, isbn13, open_library_id,
				google_id, hardcover_id, genres, rating, rating_count, audiobook, created_at, updated_at, refreshed_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(foreign_id) DO UPDATE SET title=excluded.title, subtitle=excluded.subtitle,
				sort_title=excluded.sort_title, description=excluded.description, cover_url=excluded.cover_url,
				language=excluded.language, published_date=excluded.published_date, publisher=excluded.publisher,
				page_count=excluded.page_count, series=excluded.series, series_position=excluded.series_position,
				isbn10=excluded.isbn10, isbn13=excluded.isbn13, open_library_id=excluded.open_library_id,
				google_id=excluded.google_id, hardcover_id=excluded.hardcover_id, genres=excluded.genres,
				rating=excluded.rating, rating_count=excluded.rating_count, audiobook=excluded.audiobook,
				updated_at=excluded.updated_at, refreshed_at=COALESCE(excluded.refreshed_at, refreshed_at)
			RETURNING id, created_at, updated_at, refreshed_at`,
			b.ForeignID, b.Title, b.Subtitle, b.SortTitle, b.Description, b.CoverURL, b.Language, b.PublishedDate,
			b.Publisher, b.PageCount, b.Series, b.SeriesPosition, b.ISBN10, b.ISBN13, b.OpenLibraryID, b.GoogleID,
			b.HardcoverID, genres, b.Rating, b.RatingCount, audiobook, ts, ts, formatTimePtr(b.RefreshedAt),
		).Scan(&b.ID, timeCol{&b.CreatedAt}, timeCol{&b.UpdatedAt}, nullTimeCol{&b.RefreshedAt})
		if err != nil || b.Authors == nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM book_authors WHERE book_id = ?`, b.ID); err != nil {
			return err
		}
		for i, ref := range b.Authors {
			a := Author{ForeignID: ref.ForeignID, Name: ref.Name}
			if err := upsertAuthor(ctx, tx, &a); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO book_authors(book_id, author_id, position) VALUES(?,?,?)`,
				b.ID, a.ID, i); err != nil {
				return err
			}
		}
		return nil
	})
}

// GetBook returns the book with id.
func (s *Store) GetBook(ctx context.Context, id int64) (*Book, error) {
	return s.getBook(ctx, `b.id = ?`, id)
}

// GetBookByForeignID returns the book with the provider identity.
func (s *Store) GetBookByForeignID(ctx context.Context, foreignID string) (*Book, error) {
	return s.getBook(ctx, `b.foreign_id = ?`, foreignID)
}

func (s *Store) getBook(ctx context.Context, where string, arg any) (*Book, error) {
	b, err := queryOne(ctx, s.DB, scanBook, `SELECT `+bookCols+` FROM books b WHERE `+where, arg)
	if err != nil {
		return nil, err
	}
	one := []Book{*b}
	if err := s.loadAuthors(ctx, one); err != nil {
		return nil, err
	}
	return &one[0], nil
}

// BooksByForeignIDs returns the stored books among foreignIDs, keyed by
// foreign id.
func (s *Store) BooksByForeignIDs(ctx context.Context, foreignIDs []string) (map[string]*Book, error) {
	out := make(map[string]*Book, len(foreignIDs))
	if len(foreignIDs) == 0 {
		return out, nil
	}
	list, err := idList(foreignIDs)
	if err != nil {
		return nil, err
	}
	books, err := s.books(ctx, `SELECT `+bookCols+` FROM books b WHERE b.foreign_id IN (SELECT value FROM json_each(?))`, list)
	for i := range books {
		out[books[i].ForeignID] = &books[i]
	}
	return out, err
}

// BooksByIDs returns the existing books among ids, keyed by id.
func (s *Store) BooksByIDs(ctx context.Context, ids []int64) (map[int64]*Book, error) {
	out := make(map[int64]*Book, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	list, err := idList(ids)
	if err != nil {
		return nil, err
	}
	books, err := s.books(ctx, `SELECT `+bookCols+` FROM books b WHERE b.id IN (SELECT value FROM json_each(?))`, list)
	for i := range books {
		out[books[i].ID] = &books[i]
	}
	return out, err
}

// ListLibrary returns one page of library books and the total match count.
func (s *Store) ListLibrary(ctx context.Context, f LibraryFilter) ([]Book, int, error) {
	var (
		media = []string{"m.book_id = b.id"}
		args  []any
	)
	if f.MediaType != "" {
		media = append(media, "m.media_type = ?")
		args = append(args, f.MediaType)
	}
	if f.Status != "" && f.Status != "all" {
		media = append(media, "m.status = ?")
		args = append(args, f.Status)
	}
	if f.Monitored != nil {
		media = append(media, "m.monitored = ?")
		args = append(args, *f.Monitored)
	}
	where := "EXISTS (SELECT 1 FROM book_media m WHERE " + strings.Join(media, " AND ") + ")"
	if f.AvailableOnly {
		where += " AND EXISTS (SELECT 1 FROM book_media v WHERE v.book_id = b.id AND v.status = 'available'"
		if f.MediaType != "" {
			where += " AND v.media_type = ?"
			args = append(args, f.MediaType)
		}
		where += ")"
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
		where += ` AND (b.title LIKE ? ESCAPE '\' OR b.series LIKE ? ESCAPE '\' OR EXISTS (
			SELECT 1 FROM book_authors ba JOIN authors a ON a.id = ba.author_id
			WHERE ba.book_id = b.id AND a.name LIKE ? ESCAPE '\'))`
		args = append(args, like, like, like)
	}

	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM books b WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	var order string
	switch f.Sort {
	case "added":
		order = `(SELECT MAX(o.added_at) FROM book_media o WHERE o.book_id = b.id) DESC, b.id DESC`
	case "author":
		order = `(SELECT a.sort_name FROM book_authors ba JOIN authors a ON a.id = ba.author_id
			WHERE ba.book_id = b.id ORDER BY ba.position LIMIT 1) COLLATE NOCASE, b.sort_title COLLATE NOCASE, b.id`
	default:
		order = `b.sort_title COLLATE NOCASE, b.id`
	}
	limit := f.Limit
	if limit <= 0 {
		limit = -1
	}
	books, err := s.books(ctx, `SELECT `+bookCols+` FROM books b WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
		append(args, limit, f.Offset)...)
	return books, total, err
}

// ListMissing returns one page of books with a monitored media still missing,
// newest first, and the total count.
func (s *Store) ListMissing(ctx context.Context, limit, offset int) ([]Book, int, error) {
	monitored := true
	return s.ListLibrary(ctx, LibraryFilter{
		Status: string(MediaMissing), Monitored: &monitored, Sort: "added", Limit: limit, Offset: offset,
	})
}

// DeleteBook removes a book with its media, file records and requests. Files
// on disk are untouched.
func (s *Store) DeleteBook(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM books WHERE id = ?`, id)
}

func (s *Store) books(ctx context.Context, query string, args ...any) ([]Book, error) {
	books, err := queryAll(ctx, s.DB, scanBook, query, args...)
	if err != nil {
		return nil, err
	}
	return books, s.loadAuthors(ctx, books)
}

// loadAuthors fills Authors for every book with one query.
func (s *Store) loadAuthors(ctx context.Context, books []Book) error {
	if len(books) == 0 {
		return nil
	}
	ids := make([]int64, len(books))
	index := make(map[int64]int, len(books))
	for i := range books {
		ids[i], index[books[i].ID] = books[i].ID, i
		books[i].Authors = []model.AuthorRef{}
	}
	list, err := idList(ids)
	if err != nil {
		return err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT ba.book_id, COALESCE(a.foreign_id,''), a.name
		FROM book_authors ba JOIN authors a ON a.id = ba.author_id
		WHERE ba.book_id IN (SELECT value FROM json_each(?)) ORDER BY ba.book_id, ba.position`, list)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var a model.AuthorRef
		if err := rows.Scan(&id, &a.ForeignID, &a.Name); err != nil {
			return err
		}
		b := &books[index[id]]
		b.Authors = append(b.Authors, a)
	}
	return rows.Err()
}

func sortTitle(title string) string {
	title = strings.TrimSpace(title)
	for _, article := range []string{"the ", "an ", "a "} {
		if len(title) > len(article) && strings.EqualFold(title[:len(article)], article) {
			return title[len(article):]
		}
	}
	return title
}
