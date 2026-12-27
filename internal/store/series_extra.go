package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
)

// Series is a row of series.
type Series struct {
	ID          int64
	ForeignID   string
	Name        string
	SortName    string // derived from Name when stored
	AuthorName  string
	Description string
	CreatedAt   time.Time
	RefreshedAt *time.Time
}

// BookSeries is one book's membership of a series.
type BookSeries struct {
	BookID      int64
	SeriesID    int64
	ForeignID   string // of the series
	Name        string // of the series
	Position    string // as published, e.g. "2.5"
	PositionNum *float64
	Excluded    bool // left out of series searches and progress
}

// SeriesMediaRow is one media type of one book of a series.
type SeriesMediaRow struct {
	BookID      int64
	Title       string
	Position    string
	PositionNum *float64 // nil when Position is not numeric
	Excluded    bool
	Media       BookMedia

	subtitle string // of the book, to tell omnibus records
}

const seriesCols = `s.id, s.foreign_id, s.name, s.sort_name, s.author_name, s.description, s.created_at, s.refreshed_at`

// seriesOrder sorts the books of a series: numbered ones first.
const seriesOrder = `bs.position_num IS NULL, bs.position_num, b.sort_title COLLATE NOCASE, b.id`

func scanSeries(r scanner, v *Series) error {
	return r.Scan(&v.ID, &v.ForeignID, &v.Name, &v.SortName, &v.AuthorName, &v.Description,
		timeCol{&v.CreatedAt}, nullTimeCol{&v.RefreshedAt})
}

// PositionNum parses the leading number of a series position ("1-3" is 1), or
// returns nil.
func PositionNum(position string) *float64 {
	p := strings.TrimLeft(position, " #")
	end := 0
	for dot := false; end < len(p); end++ {
		if c := p[end]; c == '.' && !dot {
			dot = true
		} else if c < '0' || c > '9' {
			break
		}
	}
	n, err := strconv.ParseFloat(p[:end], 64)
	if err != nil {
		return nil
	}
	return &n
}

// seriesByForeignID matches the preferred id or an alias (bound as ?1).
const seriesByForeignID = `(s.foreign_id = ?1 OR s.id = (SELECT series_id FROM series_aliases WHERE foreign_id = ?1))`

// seriesRank orders provider ids by how good an identity they are.
func seriesRank(foreignID string) int {
	switch {
	case strings.HasPrefix(foreignID, "hc:"):
		return 2
	case strings.HasPrefix(foreignID, "audible:"):
		return 1
	}
	return 0
}

// findSeries returns the stored series v describes: the one known by its
// foreign id, else one of the same name by an author of the same surname.
func findSeries(ctx context.Context, q querier, v *Series) (*Series, error) {
	found, err := queryOne(ctx, q, scanSeries, `SELECT `+seriesCols+` FROM series s WHERE `+seriesByForeignID, v.ForeignID)
	if !errors.Is(err, ErrNotFound) {
		return found, err
	}
	name, author := seriesKey(v.Name, v.AuthorName)
	if name == "" || author == "" {
		return nil, ErrNotFound
	}
	all, err := queryAll(ctx, q, scanSeries, `SELECT `+seriesCols+` FROM series s ORDER BY s.id`)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if n, a := seriesKey(all[i].Name, all[i].AuthorName); n == name && a == author {
			return &all[i], nil
		}
	}
	return nil, ErrNotFound
}

// upsertSeries stores v, merging it into the series findSeries names, and sets
// v.ID. The best provider id becomes the preferred one, the rest are aliases.
func upsertSeries(ctx context.Context, tx *sql.Tx, v *Series) error {
	old, err := findSeries(ctx, tx, v)
	if errors.Is(err, ErrNotFound) {
		v.ID, err = insert(ctx, tx, `INSERT INTO series(foreign_id, name, sort_name, author_name, description) VALUES(?,?,?,?,?)`,
			v.ForeignID, v.Name, sortTitle(v.Name), v.AuthorName, v.Description)
		return err
	}
	if err != nil {
		return err
	}
	v.ID = old.ID
	preferred, alias, name := old.ForeignID, v.ForeignID, v.Name
	switch better := seriesRank(v.ForeignID) - seriesRank(old.ForeignID); {
	case better > 0:
		preferred, alias = v.ForeignID, old.ForeignID
	case better < 0:
		name = old.Name
	}
	if _, err := tx.ExecContext(ctx, `UPDATE series SET foreign_id=?, name=?, sort_name=?,
			author_name=COALESCE(NULLIF(?,''), author_name), description=COALESCE(NULLIF(?,''), description)
		WHERE id=?`, preferred, name, sortTitle(name), v.AuthorName, v.Description, v.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM series_aliases WHERE foreign_id = ?`, preferred); err != nil {
		return err
	}
	if alias == preferred {
		return nil
	}
	_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO series_aliases(foreign_id, series_id) VALUES(?,?)`, alias, v.ID)
	return err
}

// LinkBookSeries upserts v and makes it the only series of the book. The same
// series under another provider's id is one series. Empty AuthorName,
// Description and position keep the stored values. Series left without books
// are removed. v.ID is set.
func (s *Store) LinkBookSeries(ctx context.Context, bookID int64, v *Series, position string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := upsertSeries(ctx, tx, v); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM book_series WHERE book_id = ? AND series_id <> ?`, bookID, v.ID)
		if err != nil {
			return err
		}
		// A book takes over an exclusion made under any of its provider ids, also
		// one it only learns on a later refresh.
		if _, err := tx.ExecContext(ctx, `INSERT INTO book_series(book_id, series_id, position, position_num, excluded)
			VALUES(?1,?2,?3,?4, EXISTS(SELECT 1 FROM series_exclusions e JOIN books b ON e.foreign_id IN `+bookProviderIDs+`
				WHERE e.series_id = ?2 AND b.id = ?1))
			ON CONFLICT(book_id, series_id) DO UPDATE SET
				position = COALESCE(NULLIF(excluded.position,''), book_series.position),
				position_num = CASE excluded.position WHEN '' THEN book_series.position_num ELSE excluded.position_num END,
				excluded = MAX(book_series.excluded, excluded.excluded)`,
			bookID, v.ID, position, PositionNum(position)); err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return deleteOrphanSeries(ctx, tx)
	})
}

// DeleteOrphanSeries removes series that no book belongs to and that hold no
// exclusions.
func (s *Store) DeleteOrphanSeries(ctx context.Context) error {
	return deleteOrphanSeries(ctx, s.DB)
}

func deleteOrphanSeries(ctx context.Context, q querier) error {
	_, err := q.ExecContext(ctx, `DELETE FROM series WHERE NOT EXISTS (SELECT 1 FROM book_series WHERE series_id = series.id)
		AND NOT EXISTS (SELECT 1 FROM series_exclusions WHERE series_id = series.id)`)
	return err
}

// GetSeries returns the series with id.
func (s *Store) GetSeries(ctx context.Context, id int64) (*Series, error) {
	return queryOne(ctx, s.DB, scanSeries, `SELECT `+seriesCols+` FROM series s WHERE s.id = ?`, id)
}

// GetSeriesByForeignID returns the series known by the provider identity,
// preferred or not.
func (s *Store) GetSeriesByForeignID(ctx context.Context, foreignID string) (*Series, error) {
	return queryOne(ctx, s.DB, scanSeries, `SELECT `+seriesCols+` FROM series s WHERE `+seriesByForeignID, foreignID)
}

// ListLibrarySeries returns one page of series with a library book, omnibus
// records aside, by name, and the total count. availableOnly requires a book with an available media.
func (s *Store) ListLibrarySeries(ctx context.Context, availableOnly bool, limit, offset int) ([]Series, int, error) {
	omnibus, err := s.omnibusMembers(ctx)
	if err != nil {
		return nil, 0, err
	}
	where := `EXISTS (SELECT 1 FROM book_series bs JOIN book_media m ON m.book_id = bs.book_id WHERE bs.series_id = s.id
		AND bs.book_id NOT IN (SELECT value FROM json_each(?))`
	if availableOnly {
		where += ` AND m.status = 'available'`
	}
	where += `)`
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM series s WHERE `+where, omnibus).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 {
		limit = -1
	}
	rows, err := queryAll(ctx, s.DB, scanSeries,
		`SELECT `+seriesCols+` FROM series s WHERE `+where+` ORDER BY s.sort_name COLLATE NOCASE, s.id LIMIT ? OFFSET ?`,
		omnibus, limit, offset)
	return rows, total, err
}

// SeriesBookIDs returns the books of each series in position order, omnibus
// records aside.
// libraryOnly restricts to books with a media row.
func (s *Store) SeriesBookIDs(ctx context.Context, seriesIDs []int64, libraryOnly bool) (map[int64][]int64, error) {
	list, err := idList(seriesIDs)
	if err != nil {
		return nil, err
	}
	query := `SELECT bs.series_id, bs.book_id, b.title, b.subtitle FROM book_series bs JOIN books b ON b.id = bs.book_id
		WHERE bs.series_id IN (SELECT value FROM json_each(?))`
	if libraryOnly {
		query += ` AND EXISTS (SELECT 1 FROM book_media m WHERE m.book_id = b.id)`
	}
	rows, err := s.DB.QueryContext(ctx, query+` ORDER BY `+seriesOrder, list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64][]int64, len(seriesIDs))
	for rows.Next() {
		var seriesID, bookID int64
		var title, subtitle string
		if err := rows.Scan(&seriesID, &bookID, &title, &subtitle); err != nil {
			return nil, err
		}
		if !metadata.IsOmnibus(title, subtitle) {
			out[seriesID] = append(out[seriesID], bookID)
		}
	}
	return out, rows.Err()
}

// SeriesForBooks returns the series of the given books, keyed by book id.
func (s *Store) SeriesForBooks(ctx context.Context, bookIDs []int64) (map[int64][]BookSeries, error) {
	out := make(map[int64][]BookSeries, len(bookIDs))
	if len(bookIDs) == 0 {
		return out, nil
	}
	list, err := idList(bookIDs)
	if err != nil {
		return nil, err
	}
	rows, err := queryAll(ctx, s.DB, func(r scanner, v *BookSeries) error {
		return r.Scan(&v.BookID, &v.SeriesID, &v.ForeignID, &v.Name, &v.Position, &v.PositionNum, &v.Excluded)
	}, `SELECT bs.book_id, s.id, s.foreign_id, s.name, bs.position, bs.position_num, bs.excluded
		FROM book_series bs JOIN series s ON s.id = bs.series_id
		WHERE bs.book_id IN (SELECT value FROM json_each(?)) ORDER BY bs.book_id, s.id`, list)
	for _, v := range rows {
		out[v.BookID] = append(out[v.BookID], v)
	}
	return out, err
}

// SeriesMedia returns the media of type mt of the series' books, in position
// order, omnibus records aside.
func (s *Store) SeriesMedia(ctx context.Context, seriesID int64, mt model.MediaType) ([]SeriesMediaRow, error) {
	rows, err := queryAll(ctx, s.DB, func(r scanner, v *SeriesMediaRow) error {
		m := &v.Media
		return r.Scan(&v.BookID, &v.Title, &v.Position, &v.PositionNum, &v.Excluded, &m.ID, &m.BookID, &m.MediaType, &m.Monitored,
			&m.Status, &m.QualityProfileID, &m.RootFolderID, &m.Path, timeCol{&m.AddedAt}, &v.subtitle)
	}, `SELECT b.id, b.title, bs.position, bs.position_num, bs.excluded, m.id, m.book_id, m.media_type, m.monitored, m.status,
			COALESCE(m.quality_profile_id,0), COALESCE(m.root_folder_id,0), m.path, m.added_at, b.subtitle
		FROM book_series bs JOIN books b ON b.id = bs.book_id JOIN book_media m ON m.book_id = b.id
		WHERE bs.series_id = ? AND m.media_type = ? ORDER BY `+seriesOrder, seriesID, mt)
	return slices.DeleteFunc(rows, func(v SeriesMediaRow) bool { return metadata.IsOmnibus(v.Title, v.subtitle) }), err
}
