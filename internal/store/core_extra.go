package store

import (
	"context"
	"database/sql"

	"github.com/notnedm/bookarr/internal/model"
)

// QualityProfileInUse reports whether any book media references the profile.
func (s *Store) QualityProfileInUse(ctx context.Context, id int64) (used bool, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM book_media WHERE quality_profile_id = ?)`, id).Scan(&used)
	return used, err
}

// SetDefaultRootFolder makes the folder the only default of its media type.
func (s *Store) SetDefaultRootFolder(ctx context.Context, id int64, mt model.MediaType) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE root_folders SET is_default = 0 WHERE media_type = ?`, mt); err != nil {
			return err
		}
		return exec1(ctx, tx, `UPDATE root_folders SET is_default = 1 WHERE id = ? AND media_type = ?`, id, mt)
	})
}
