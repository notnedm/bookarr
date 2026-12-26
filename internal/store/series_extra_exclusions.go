package store

import (
	"context"
	"database/sql"
)

// bookProviderIDs lists every foreign id a books row b is known by. Ids the
// book lacks come out as a bare prefix or NULL, which match no exclusion.
const bookProviderIDs = `(b.foreign_id, 'ol:' || b.open_library_id, 'hc:' || b.hardcover_id, 'gb:' || b.google_id,
	'audible:' || CASE WHEN json_valid(b.audiobook) THEN json_extract(b.audiobook, '$.asin') END)`

// EnsureSeries upserts v without linking a book to it and sets v.ID. It backs
// exclusions of series that have no library book yet.
func (s *Store) EnsureSeries(ctx context.Context, v *Series) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return upsertSeries(ctx, tx, v) })
}

// SetSeriesExclusions excludes (or includes again) works of a series, named by
// foreign id. Works need not be in the library; a library book is matched by any
// of its provider ids.
func (s *Store) SetSeriesExclusions(ctx context.Context, seriesID int64, foreignIDs []string, excluded bool) error {
	list, err := jsonList(foreignIDs)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		// The library books any of the ids names.
		const named = `SELECT b.id FROM books b JOIN json_each(?2) j ON j.value IN ` + bookProviderIDs
		query := `INSERT OR IGNORE INTO series_exclusions(series_id, foreign_id) SELECT ?1, value FROM json_each(?2)`
		if !excluded {
			// Every id of those books goes, or the next refresh would exclude them again.
			query = `DELETE FROM series_exclusions WHERE series_id = ?1 AND (foreign_id IN (SELECT value FROM json_each(?2))
				OR EXISTS (SELECT 1 FROM books b WHERE b.id IN (` + named + `) AND series_exclusions.foreign_id IN ` + bookProviderIDs + `))`
		}
		if _, err := tx.ExecContext(ctx, query, seriesID, list); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE book_series SET excluded = ?3 WHERE series_id = ?1 AND book_id IN (`+named+`)`,
			seriesID, list, excluded); err != nil {
			return err
		}
		if excluded {
			return nil
		}
		// A series kept only for its exclusions goes with the last one.
		return deleteOrphanSeries(ctx, tx)
	})
}

// SeriesExclusions returns the excluded foreign ids of each series.
func (s *Store) SeriesExclusions(ctx context.Context, seriesIDs []int64) (map[int64]map[string]bool, error) {
	out := map[int64]map[string]bool{}
	if len(seriesIDs) == 0 {
		return out, nil
	}
	list, err := idList(seriesIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT series_id, foreign_id FROM series_exclusions
			WHERE series_id IN (SELECT value FROM json_each(?1))
		UNION SELECT bs.series_id, b.foreign_id FROM book_series bs JOIN books b ON b.id = bs.book_id
			WHERE bs.excluded = 1 AND bs.series_id IN (SELECT value FROM json_each(?1))`, list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var seriesID int64
		var foreignID string
		if err := rows.Scan(&seriesID, &foreignID); err != nil {
			return nil, err
		}
		if out[seriesID] == nil {
			out[seriesID] = map[string]bool{}
		}
		out[seriesID][foreignID] = true
	}
	return out, rows.Err()
}
