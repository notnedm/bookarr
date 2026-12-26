package store

import (
	"context"
	"time"
)

// MediaByIDs returns the existing media rows among ids, keyed by id.
func (s *Store) MediaByIDs(ctx context.Context, ids []int64) (map[int64]BookMedia, error) {
	out := make(map[int64]BookMedia, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	list, err := idList(ids)
	if err != nil {
		return nil, err
	}
	rows, err := queryAll(ctx, s.DB, scanMedia,
		`SELECT `+mediaCols+` FROM book_media WHERE id IN (SELECT value FROM json_each(?))`, list)
	for _, m := range rows {
		out[m.ID] = m
	}
	return out, err
}

// StaleBookIDs returns up to limit books never refreshed or last refreshed
// before the given time, stalest first.
func (s *Store) StaleBookIDs(ctx context.Context, before time.Time, limit int) ([]int64, error) {
	return queryAll(ctx, s.DB, func(r scanner, id *int64) error { return r.Scan(id) },
		`SELECT id FROM books WHERE refreshed_at IS NULL OR refreshed_at < ? ORDER BY refreshed_at, id LIMIT ?`,
		formatTime(before), limit)
}
