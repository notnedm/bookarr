package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/notnedm/bookarr/internal/metadata"
)

// seriesKey is what series names compare by: "&" and "+" read as "and", and a
// leading article, punctuation and a trailing "series"/"saga"/"sequence" do not
// count. author is the surname of the first author. Either may be "", which
// identifies nothing.
func seriesKey(name, author string) (string, string) {
	words := strings.Fields(normalizeWords(strings.NewReplacer("&", " and ", "+", " and ").Replace(name)))
	if len(words) > 1 && (words[0] == "the" || words[0] == "a" || words[0] == "an") {
		words = words[1:]
	}
	for len(words) > 1 && (words[len(words)-1] == "series" || words[len(words)-1] == "saga" || words[len(words)-1] == "sequence") {
		words = words[:len(words)-1]
	}
	return strings.Join(words, " "), normalizeWords(rawSurname(author))
}

// omnibusMembers lists, for "NOT IN (SELECT value FROM json_each(?))", the books
// linked to a series that hold several books and so are not members of it.
func (s *Store) omnibusMembers(ctx context.Context) (string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT b.id, b.title, b.subtitle FROM books b
		WHERE EXISTS (SELECT 1 FROM book_series WHERE book_id = b.id)`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		var title, subtitle string
		if err := rows.Scan(&id, &title, &subtitle); err != nil {
			return "", err
		}
		if metadata.IsOmnibus(title, subtitle) {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return idList(ids)
}

// MergeDuplicateSeries merges the series rows findSeries would name as one: the
// row with the best provider id stays, the others become its aliases and hand
// over their books and exclusions. It is safe to run on every start.
func (s *Store) MergeDuplicateSeries(ctx context.Context) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		all, err := queryAll(ctx, tx, scanSeries, `SELECT `+seriesCols+` FROM series s ORDER BY s.id`)
		if err != nil {
			return err
		}
		// Best identity first, oldest among equals.
		slices.SortStableFunc(all, func(a, b Series) int { return seriesRank(b.ForeignID) - seriesRank(a.ForeignID) })
		kept := map[[2]string]int64{}
		for _, v := range all {
			name, author := seriesKey(v.Name, v.AuthorName)
			if name == "" || author == "" {
				continue
			}
			key := [2]string{name, author}
			if keep, ok := kept[key]; !ok {
				kept[key] = v.ID
			} else if err := mergeSeries(ctx, tx, keep, v); err != nil {
				return err
			}
		}
		return deleteOrphanSeries(ctx, tx)
	})
}

// mergeSeries moves everything of the series from into the series into and
// deletes from.
func mergeSeries(ctx context.Context, tx *sql.Tx, into int64, from Series) error {
	for _, query := range []string{
		`INSERT INTO book_series(book_id, series_id, position, position_num, excluded)
			SELECT book_id, ?1, position, position_num, excluded FROM book_series WHERE series_id = ?2
			ON CONFLICT(book_id, series_id) DO UPDATE SET
				position = COALESCE(NULLIF(book_series.position,''), excluded.position),
				position_num = COALESCE(book_series.position_num, excluded.position_num),
				excluded = MAX(book_series.excluded, excluded.excluded)`,
		`INSERT OR IGNORE INTO series_exclusions(series_id, foreign_id)
			SELECT ?1, foreign_id FROM series_exclusions WHERE series_id = ?2`,
		// A book moved in may be one the other row had excluded, and the reverse.
		`UPDATE book_series SET excluded = 1 WHERE series_id = ?1 AND ?2 > 0 AND EXISTS(
			SELECT 1 FROM series_exclusions e JOIN books b ON e.foreign_id IN ` + bookProviderIDs + `
			WHERE e.series_id = ?1 AND b.id = book_series.book_id)`,
		`UPDATE series_aliases SET series_id = ?1 WHERE series_id = ?2`,
		`UPDATE series SET
			description = COALESCE(NULLIF(description,''), (SELECT description FROM series WHERE id = ?2))
			WHERE id = ?1`,
	} {
		if _, err := tx.ExecContext(ctx, query, into, from.ID); err != nil {
			return err
		}
	}
	// Cascades to what is left of its links and exclusions.
	if _, err := tx.ExecContext(ctx, `DELETE FROM series WHERE id = ?`, from.ID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO series_aliases(foreign_id, series_id) VALUES(?,?)`, from.ForeignID, into)
	return err
}
