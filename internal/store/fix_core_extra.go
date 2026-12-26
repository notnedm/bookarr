package store

import "context"

// SetMediaMonitored changes only the monitored flag of a media row, so it
// cannot overwrite a status written concurrently.
func (s *Store) SetMediaMonitored(ctx context.Context, id int64, monitored bool) error {
	return exec1(ctx, s.DB, `UPDATE book_media SET monitored = ? WHERE id = ?`, monitored, id)
}
