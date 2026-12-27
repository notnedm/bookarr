package store

import "context"

// GetHistory returns the history event with id.
func (s *Store) GetHistory(ctx context.Context, id int64) (*HistoryEvent, error) {
	return queryOne(ctx, s.DB, scanHistory, `SELECT `+historyCols+` FROM history WHERE id = ?`, id)
}

// DownloadFileIDs returns the ids of the files of a media that were imported
// from a download, going by the "imported" history events. A file that a later
// import or upload wrote again (same path, same id) is no longer the download's. Some of
// the files may be gone by now.
func (s *Store) DownloadFileIDs(ctx context.Context, mediaID, downloadID int64) ([]int64, error) {
	return queryAll(ctx, s.DB, func(r scanner, id *int64) error { return r.Scan(id) }, `
		WITH imports(id, download_id, data) AS (
			SELECT id, COALESCE(json_extract(data, '$.downloadId'), 0), data FROM history
			WHERE media_id = ?1 AND event IN ('imported', 'uploaded'))
		SELECT f.value FROM imports i, json_each(i.data, '$.fileIds') f WHERE i.download_id = ?2
		EXCEPT
		SELECT f.value FROM imports i, json_each(i.data, '$.fileIds') f WHERE i.download_id <> ?2
			AND i.id > (SELECT MIN(id) FROM imports WHERE download_id = ?2)`, mediaID, downloadID)
}
