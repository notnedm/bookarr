package store

import "context"

// SetDownloadMedia records the media a pack download covers.
func (s *Store) SetDownloadMedia(ctx context.Context, downloadID int64, mediaIDs []int64) error {
	list, err := idList(mediaIDs)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO download_media(download_id, media_id)
		SELECT ?, value FROM json_each(?)`, downloadID, list)
	return err
}

// DownloadMedia returns the media each download covers, keyed by download id:
// the download's own media first, then the others of a pack. A download whose
// media were all deleted has none.
func (s *Store) DownloadMedia(ctx context.Context, downloads []Download) (map[int64][]int64, error) {
	out := make(map[int64][]int64, len(downloads))
	if len(downloads) == 0 {
		return out, nil
	}
	ids := make([]int64, len(downloads))
	for i, d := range downloads {
		ids[i] = d.ID
		if d.MediaID != 0 {
			out[d.ID] = []int64{d.MediaID}
		}
	}
	list, err := idList(ids)
	if err != nil {
		return nil, err
	}
	type row struct{ download, media int64 }
	rows, err := queryAll(ctx, s.DB, func(sc scanner, r *row) error { return sc.Scan(&r.download, &r.media) },
		`SELECT download_id, media_id FROM download_media
		WHERE download_id IN (SELECT value FROM json_each(?)) ORDER BY download_id, media_id`, list)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if m := out[r.download]; len(m) == 0 || m[0] != r.media {
			out[r.download] = append(m, r.media)
		}
	}
	return out, nil
}

// IsPackDownload reports whether a download covers several books; it stays one
// when some of them are deleted.
func (s *Store) IsPackDownload(ctx context.Context, downloadID int64) (bool, error) {
	var pack bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM download_media WHERE download_id = ?)`, downloadID).Scan(&pack)
	return pack, err
}
