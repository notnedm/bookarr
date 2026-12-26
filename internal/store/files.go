package store

import (
	"context"
	"database/sql"
	"time"
)

// MediaFile is a row of media_files.
type MediaFile struct {
	ID          int64
	MediaID     int64
	Path        string // absolute
	Size        int64
	Format      string
	BitrateKbps int
	AddedAt     time.Time
}

const fileCols = `id, media_id, path, size, format, bitrate_kbps, added_at`

func scanFile(r scanner, f *MediaFile) error {
	return r.Scan(&f.ID, &f.MediaID, &f.Path, &f.Size, &f.Format, &f.BitrateKbps, timeCol{&f.AddedAt})
}

// UpsertFile inserts f, or updates the row holding the same path, and sets
// f.ID and f.AddedAt.
func (s *Store) UpsertFile(ctx context.Context, f *MediaFile) error {
	return upsertFile(ctx, s.DB, f)
}

func upsertFile(ctx context.Context, q querier, f *MediaFile) error {
	stamp(&f.AddedAt)
	return q.QueryRowContext(ctx, `INSERT INTO media_files(media_id, path, size, format, bitrate_kbps, added_at)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(path) DO UPDATE SET media_id=excluded.media_id, size=excluded.size,
			format=excluded.format, bitrate_kbps=excluded.bitrate_kbps
		RETURNING id, added_at`,
		f.MediaID, f.Path, f.Size, f.Format, f.BitrateKbps, formatTime(f.AddedAt)).Scan(&f.ID, timeCol{&f.AddedAt})
}

// ReplaceFiles makes files the exact file set of a media. Rows whose path is
// retained keep their id and AddedAt.
func (s *Store) ReplaceFiles(ctx context.Context, mediaID int64, files []MediaFile) error {
	paths := make([]string, len(files))
	for i := range files {
		paths[i] = files[i].Path
	}
	keep, err := idList(paths)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM media_files WHERE media_id = ? AND path NOT IN (SELECT value FROM json_each(?))`,
			mediaID, keep); err != nil {
			return err
		}
		for i := range files {
			files[i].MediaID = mediaID
			if err := upsertFile(ctx, tx, &files[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

// GetFile returns the file with id.
func (s *Store) GetFile(ctx context.Context, id int64) (*MediaFile, error) {
	return queryOne(ctx, s.DB, scanFile, `SELECT `+fileCols+` FROM media_files WHERE id = ?`, id)
}

// ListFiles returns the files of a media ordered by path.
func (s *Store) ListFiles(ctx context.Context, mediaID int64) ([]MediaFile, error) {
	return queryAll(ctx, s.DB, scanFile, `SELECT `+fileCols+` FROM media_files WHERE media_id = ? ORDER BY path`, mediaID)
}

// FilesByMediaIDs returns the files of the given media, keyed by media id and
// ordered by path.
func (s *Store) FilesByMediaIDs(ctx context.Context, mediaIDs []int64) (map[int64][]MediaFile, error) {
	out := make(map[int64][]MediaFile, len(mediaIDs))
	if len(mediaIDs) == 0 {
		return out, nil
	}
	list, err := idList(mediaIDs)
	if err != nil {
		return nil, err
	}
	rows, err := queryAll(ctx, s.DB, scanFile,
		`SELECT `+fileCols+` FROM media_files WHERE media_id IN (SELECT value FROM json_each(?)) ORDER BY path`, list)
	for _, f := range rows {
		out[f.MediaID] = append(out[f.MediaID], f)
	}
	return out, err
}

// DeleteFile removes a file record.
func (s *Store) DeleteFile(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM media_files WHERE id = ?`, id)
}
