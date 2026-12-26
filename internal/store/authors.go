package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Author is a row of authors.
type Author struct {
	ID        int64
	ForeignID string // "" when the provider gives none
	Name      string
	SortName  string // "Last, First"; derived from Name when empty
	Bio       string
	ImageURL  string
	CreatedAt time.Time
}

const authorCols = `id, COALESCE(foreign_id,''), name, sort_name, bio, image_url, created_at`

func scanAuthor(r scanner, a *Author) error {
	return r.Scan(&a.ID, &a.ForeignID, &a.Name, &a.SortName, &a.Bio, &a.ImageURL, timeCol{&a.CreatedAt})
}

// GetAuthor returns the author with id.
func (s *Store) GetAuthor(ctx context.Context, id int64) (*Author, error) {
	return queryOne(ctx, s.DB, scanAuthor, `SELECT `+authorCols+` FROM authors WHERE id = ?`, id)
}

// GetAuthorByForeignID returns the author with the provider identity.
func (s *Store) GetAuthorByForeignID(ctx context.Context, foreignID string) (*Author, error) {
	return queryOne(ctx, s.DB, scanAuthor, `SELECT `+authorCols+` FROM authors WHERE foreign_id = ?`, foreignID)
}

// UpsertAuthor inserts or updates an author and sets a.ID. Authors are matched
// by ForeignID, or by name when they have none. Empty Bio and ImageURL do not
// overwrite stored values.
func (s *Store) UpsertAuthor(ctx context.Context, a *Author) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return upsertAuthor(ctx, tx, a) })
}

func upsertAuthor(ctx context.Context, q querier, a *Author) error {
	if a.SortName == "" {
		a.SortName = sortName(a.Name)
	}
	stamp(&a.CreatedAt)
	if a.ForeignID != "" {
		return q.QueryRowContext(ctx, `INSERT INTO authors(foreign_id, name, sort_name, bio, image_url, created_at)
			VALUES(?,?,?,?,?,?)
			ON CONFLICT(foreign_id) DO UPDATE SET name=excluded.name, sort_name=excluded.sort_name,
				bio=CASE WHEN excluded.bio != '' THEN excluded.bio ELSE bio END,
				image_url=CASE WHEN excluded.image_url != '' THEN excluded.image_url ELSE image_url END
			RETURNING id`,
			a.ForeignID, a.Name, a.SortName, a.Bio, a.ImageURL, formatTime(a.CreatedAt)).Scan(&a.ID)
	}
	err := q.QueryRowContext(ctx, `SELECT id FROM authors WHERE name = ? ORDER BY id LIMIT 1`, a.Name).Scan(&a.ID)
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	a.ID, err = insert(ctx, q, `INSERT INTO authors(name, sort_name, bio, image_url, created_at) VALUES(?,?,?,?,?)`,
		a.Name, a.SortName, a.Bio, a.ImageURL, formatTime(a.CreatedAt))
	return err
}

func sortName(name string) string {
	name = strings.TrimSpace(name)
	i := strings.LastIndexByte(name, ' ')
	if i < 0 {
		return name
	}
	return name[i+1:] + ", " + strings.TrimSpace(name[:i])
}
