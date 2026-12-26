package store

import (
	"context"
	"database/sql"

	"github.com/notnedm/bookarr/internal/model"
)

// RootFolder is a row of root_folders.
type RootFolder struct {
	ID        int64
	Path      string
	MediaType model.MediaType
	IsDefault bool
	ManagedBy string // "" (user) | "env"
}

const rootCols = `id, path, media_type, is_default, managed_by`

func scanRoot(r scanner, f *RootFolder) error {
	return r.Scan(&f.ID, &f.Path, &f.MediaType, &f.IsDefault, &f.ManagedBy)
}

// ListRootFolders returns every root folder.
func (s *Store) ListRootFolders(ctx context.Context) ([]RootFolder, error) {
	return queryAll(ctx, s.DB, scanRoot, `SELECT `+rootCols+` FROM root_folders ORDER BY path`)
}

// GetRootFolder returns the root folder with id.
func (s *Store) GetRootFolder(ctx context.Context, id int64) (*RootFolder, error) {
	return queryOne(ctx, s.DB, scanRoot, `SELECT `+rootCols+` FROM root_folders WHERE id = ?`, id)
}

// DefaultRootFolder returns the default root folder of a media type, falling
// back to the oldest one.
func (s *Store) DefaultRootFolder(ctx context.Context, mt model.MediaType) (*RootFolder, error) {
	return queryOne(ctx, s.DB, scanRoot,
		`SELECT `+rootCols+` FROM root_folders WHERE media_type = ? ORDER BY is_default DESC, id LIMIT 1`, mt)
}

// CreateRootFolder inserts f and sets its ID. A default folder replaces the
// previous default of its media type.
func (s *Store) CreateRootFolder(ctx context.Context, f *RootFolder) error {
	return s.tx(ctx, func(tx *sql.Tx) (err error) {
		if f.IsDefault {
			if _, err := tx.ExecContext(ctx, `UPDATE root_folders SET is_default = 0 WHERE media_type = ?`, f.MediaType); err != nil {
				return err
			}
		}
		f.ID, err = insert(ctx, tx, `INSERT INTO root_folders(path, media_type, is_default, managed_by) VALUES(?,?,?,?)`,
			f.Path, f.MediaType, f.IsDefault, f.ManagedBy)
		return err
	})
}

// DeleteRootFolder removes a root folder; media using it lose the reference.
func (s *Store) DeleteRootFolder(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM root_folders WHERE id = ?`, id)
}
