package store

import "context"

// FileOwners returns the media id of every stored file among paths, keyed by
// path.
func (s *Store) FileOwners(ctx context.Context, paths []string) (map[string]int64, error) {
	list, err := idList(paths)
	if err != nil {
		return nil, err
	}
	files, err := queryAll(ctx, s.DB, scanFile,
		`SELECT `+fileCols+` FROM media_files WHERE path IN (SELECT value FROM json_each(?))`, list)
	out := make(map[string]int64, len(files))
	for _, f := range files {
		out[f.Path] = f.MediaID
	}
	return out, err
}

// UpdateMediaSettings writes the user-editable columns of a media row, leaving
// status and path alone.
func (s *Store) UpdateMediaSettings(ctx context.Context, id int64, monitored bool, qualityProfileID, rootFolderID int64) error {
	return exec1(ctx, s.DB, `UPDATE book_media SET monitored=?, quality_profile_id=?, root_folder_id=? WHERE id=?`,
		monitored, nullID(qualityProfileID), nullID(rootFolderID), id)
}

// SetMediaLocation records where an imported media lives and its status.
func (s *Store) SetMediaLocation(ctx context.Context, id, rootFolderID int64, path string, status MediaState) error {
	return exec1(ctx, s.DB, `UPDATE book_media SET root_folder_id=?, path=?, status=? WHERE id=?`,
		nullID(rootFolderID), path, status, id)
}
