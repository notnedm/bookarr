package store

import (
	"context"
	"database/sql"
	"slices"
)

// ManagedByProwlarr marks indexer rows owned by the Prowlarr sync.
const ManagedByProwlarr = "prowlarr"

// SyncProwlarrIndexers makes the Prowlarr-managed indexer rows equal want, in
// one transaction. Rows are matched by ProwlarrID. An existing row keeps its
// Enabled, Priority and CreatedAt; a new one takes those of its want entry.
// Managed rows without a want entry are deleted. updated counts only rows that
// actually changed.
func (s *Store) SyncProwlarrIndexers(ctx context.Context, want []Indexer) (added, updated, removed int, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		added, updated, removed = 0, 0, 0
		rows, err := queryAll(ctx, tx, scanIndexer,
			`SELECT `+indexerCols+` FROM indexers WHERE managed_by = ?`, ManagedByProwlarr)
		if err != nil {
			return err
		}
		have := make(map[int64]Indexer, len(rows))
		for _, row := range rows {
			have[row.ProwlarrID] = row
		}
		var add []Indexer
		for _, w := range want {
			old, ok := have[w.ProwlarrID]
			if !ok {
				add = append(add, w)
				continue
			}
			delete(have, w.ProwlarrID)
			if old.Name == w.Name && old.Kind == w.Kind && old.BaseURL == w.BaseURL && old.APIKey == w.APIKey &&
				slices.Equal(old.Categories, w.Categories) {
				continue
			}
			categories, err := jsonList(w.Categories)
			if err != nil {
				return err
			}
			if err := exec1(ctx, tx, `UPDATE indexers SET name=?, kind=?, base_url=?, api_key=?, categories=? WHERE id=?`,
				w.Name, w.Kind, w.BaseURL, w.APIKey, categories, old.ID); err != nil {
				return err
			}
			updated++
		}
		// Delete before inserting so that a reused prowlarr_id never collides.
		for _, old := range have {
			if err := exec1(ctx, tx, `DELETE FROM indexers WHERE id = ?`, old.ID); err != nil {
				return err
			}
			removed++
		}
		for _, w := range add {
			categories, err := jsonList(w.Categories)
			if err != nil {
				return err
			}
			stamp(&w.CreatedAt)
			if _, err := insert(ctx, tx, `INSERT INTO indexers(name, kind, base_url, api_key, categories, enabled, priority,
					managed_by, prowlarr_id, created_at)
				VALUES(?,?,?,?,?,?,?,?,?,?)`,
				w.Name, w.Kind, w.BaseURL, w.APIKey, categories, w.Enabled, w.Priority, ManagedByProwlarr, w.ProwlarrID,
				formatTime(w.CreatedAt)); err != nil {
				return err
			}
			added++
		}
		return nil
	})
	if err != nil {
		return 0, 0, 0, err
	}
	return added, updated, removed, nil
}
