package store

import (
	"context"
	"time"
)

// Indexer is a row of indexers.
type Indexer struct {
	ID         int64
	Name       string
	Kind       string // prowlarr|torznab|newznab
	BaseURL    string
	APIKey     string
	Categories []int
	Enabled    bool
	Priority   int
	ManagedBy  string // "" (user) | "prowlarr"
	ProwlarrID int64  // Prowlarr indexer id when ManagedBy == "prowlarr"
	CreatedAt  time.Time
}

const indexerCols = `id, name, kind, base_url, api_key, categories, enabled, priority, managed_by, prowlarr_id, created_at`

func scanIndexer(r scanner, i *Indexer) error {
	return r.Scan(&i.ID, &i.Name, &i.Kind, &i.BaseURL, &i.APIKey, jsonCol{&i.Categories}, &i.Enabled, &i.Priority,
		&i.ManagedBy, &i.ProwlarrID, timeCol{&i.CreatedAt})
}

// CreateIndexer inserts i and sets its ID.
func (s *Store) CreateIndexer(ctx context.Context, i *Indexer) error {
	categories, err := jsonList(i.Categories)
	if err != nil {
		return err
	}
	stamp(&i.CreatedAt)
	i.ID, err = insert(ctx, s.DB, `INSERT INTO indexers(name, kind, base_url, api_key, categories, enabled, priority,
			managed_by, prowlarr_id, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		i.Name, i.Kind, i.BaseURL, i.APIKey, categories, i.Enabled, i.Priority, i.ManagedBy, i.ProwlarrID,
		formatTime(i.CreatedAt))
	return err
}

// GetIndexer returns the indexer with id.
func (s *Store) GetIndexer(ctx context.Context, id int64) (*Indexer, error) {
	return queryOne(ctx, s.DB, scanIndexer, `SELECT `+indexerCols+` FROM indexers WHERE id = ?`, id)
}

// ListIndexers returns every indexer in priority order.
func (s *Store) ListIndexers(ctx context.Context) ([]Indexer, error) {
	return queryAll(ctx, s.DB, scanIndexer, `SELECT `+indexerCols+` FROM indexers ORDER BY priority, id`)
}

// UpdateIndexer writes every mutable column of i.
func (s *Store) UpdateIndexer(ctx context.Context, i *Indexer) error {
	categories, err := jsonList(i.Categories)
	if err != nil {
		return err
	}
	return exec1(ctx, s.DB, `UPDATE indexers SET name=?, kind=?, base_url=?, api_key=?, categories=?, enabled=?, priority=?,
			managed_by=?, prowlarr_id=? WHERE id=?`,
		i.Name, i.Kind, i.BaseURL, i.APIKey, categories, i.Enabled, i.Priority, i.ManagedBy, i.ProwlarrID, i.ID)
}

// DeleteIndexer removes an indexer.
func (s *Store) DeleteIndexer(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM indexers WHERE id = ?`, id)
}
