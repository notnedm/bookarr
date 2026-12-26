package store

import (
	"context"
	"database/sql"
	"fmt"
)

// RenamedFile is the new path of one file record.
type RenamedFile struct {
	ID      int64
	MediaID int64
	Path    string
}

// RenamePaths records moved files and media folders (keyed by media id) in one
// transaction. Files may swap paths. A record of the same media that already
// holds a new path is stale and dropped.
func (s *Store) RenamePaths(ctx context.Context, files []RenamedFile, folders map[int64]string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		// path is unique: park every moved row before assigning the new paths.
		for _, f := range files {
			if _, err := tx.ExecContext(ctx, `UPDATE media_files SET path = ? WHERE id = ?`,
				fmt.Sprintf(":renaming:%d", f.ID), f.ID); err != nil {
				return err
			}
		}
		for _, f := range files {
			if _, err := tx.ExecContext(ctx, `DELETE FROM media_files WHERE path = ? AND media_id = ?`, f.Path, f.MediaID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE media_files SET path = ? WHERE id = ?`, f.Path, f.ID); err != nil {
				return err
			}
		}
		for id, path := range folders {
			if _, err := tx.ExecContext(ctx, `UPDATE book_media SET path = ? WHERE id = ?`, path, id); err != nil {
				return err
			}
		}
		return nil
	})
}
