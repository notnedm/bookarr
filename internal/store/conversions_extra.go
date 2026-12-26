package store

import (
	"context"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// ConversionJob is a row of conversions (the Kindle conversion queue) plus the
// book it belongs to.
type ConversionJob struct {
	ID           int64
	MediaID      int64
	SourceFileID int64 // 0 = none
	ResultFileID int64 // 0 = none
	Format       string
	Status       model.ConversionStatus
	Progress     float64 // 0..1
	Error        string
	RequestedBy  int64 // 0 = the API key or a deleted user (stored NULL)
	CreatedAt    time.Time
	FinishedAt   *time.Time

	// Joined from the media's book; not written.
	BookID        int64
	BookForeignID string
	BookTitle     string
	CoverURL      string
}

// ConversionState is the live part of a media's latest unfinished or failed job.
type ConversionState struct {
	ID       int64
	MediaID  int64
	Status   model.ConversionStatus
	Progress float64
	Error    string
}

const conversionSelect = `SELECT c.id, c.media_id, COALESCE(c.source_file_id,0), COALESCE(c.result_file_id,0),
	c.format, c.status, c.progress, c.error, COALESCE(c.requested_by,0), c.created_at, c.finished_at,
	m.book_id, b.foreign_id, b.title, b.cover_url
	FROM conversions c JOIN book_media m ON m.id = c.media_id JOIN books b ON b.id = m.book_id `

func scanConversionJob(r scanner, j *ConversionJob) error {
	return r.Scan(&j.ID, &j.MediaID, &j.SourceFileID, &j.ResultFileID, &j.Format, &j.Status, &j.Progress, &j.Error,
		&j.RequestedBy, timeCol{&j.CreatedAt}, nullTimeCol{&j.FinishedAt},
		&j.BookID, &j.BookForeignID, &j.BookTitle, &j.CoverURL)
}

// EnqueueConversionJob appends a job for the media unless one is already queued
// or running. It reports whether the job was added and sets its ID.
func (s *Store) EnqueueConversionJob(ctx context.Context, j *ConversionJob) (bool, error) {
	stamp(&j.CreatedAt)
	res, err := s.DB.ExecContext(ctx, `INSERT INTO conversions(media_id, format, requested_by, created_at)
		SELECT ?1, ?2, ?3, ?4 WHERE NOT EXISTS
			(SELECT 1 FROM conversions WHERE media_id = ?1 AND status IN ('queued','running'))`,
		j.MediaID, j.Format, nullID(j.RequestedBy), formatTime(j.CreatedAt))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	j.Status = model.ConversionQueued
	j.ID, err = res.LastInsertId()
	return true, err
}

// GetConversionJob returns the job with id.
func (s *Store) GetConversionJob(ctx context.Context, id int64) (*ConversionJob, error) {
	return queryOne(ctx, s.DB, scanConversionJob, conversionSelect+`WHERE c.id = ?`, id)
}

// ClaimConversionJob marks the oldest queued job running and returns its id, or
// ErrNotFound when the queue is empty.
func (s *Store) ClaimConversionJob(ctx context.Context) (int64, error) {
	id, err := queryOne(ctx, s.DB, func(r scanner, id *int64) error { return r.Scan(id) },
		`UPDATE conversions SET status = 'running', progress = 0, started_at = ?
		WHERE id = (SELECT id FROM conversions WHERE status = 'queued' ORDER BY id LIMIT 1) RETURNING id`,
		formatTime(now()))
	if err != nil {
		return 0, err
	}
	return *id, nil
}

// RequeueRunningConversions returns jobs interrupted by a shutdown to the queue.
func (s *Store) RequeueRunningConversions(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx,
		`UPDATE conversions SET status = 'queued', progress = 0, started_at = NULL WHERE status = 'running'`)
	return err
}

// SetConversionProgress records the progress of a running job.
func (s *Store) SetConversionProgress(ctx context.Context, id int64, progress float64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE conversions SET progress = ? WHERE id = ? AND status = 'running'`, progress, id)
	return err
}

// FinishConversionJob writes the outcome of j: status, error and files.
func (s *Store) FinishConversionJob(ctx context.Context, j *ConversionJob) error {
	t := now()
	j.FinishedAt = &t
	// The subqueries turn a file removed meanwhile into NULL instead of a
	// foreign key violation.
	return exec1(ctx, s.DB, `UPDATE conversions SET status = ?1, error = ?2,
		source_file_id = (SELECT id FROM media_files WHERE id = ?3),
		result_file_id = (SELECT id FROM media_files WHERE id = ?4),
		progress = CASE ?1 WHEN 'completed' THEN 1 ELSE progress END, finished_at = ?5 WHERE id = ?6`,
		j.Status, j.Error, nullID(j.SourceFileID), nullID(j.ResultFileID), formatTime(t), j.ID)
}

// CancelQueuedConversion removes a job that has not started; ErrNotFound when
// there is no queued job with id.
func (s *Store) CancelQueuedConversion(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM conversions WHERE id = ? AND status = 'queued'`, id)
}

// ListConversionJobs returns the active jobs (running first, then in queue
// order) followed by the last finished ones, newest first. requestedBy 0 and an
// empty status do not filter.
func (s *Store) ListConversionJobs(ctx context.Context, requestedBy int64, status model.ConversionStatus, finished int) ([]ConversionJob, error) {
	return queryAll(ctx, s.DB, scanConversionJob, conversionSelect+`
		WHERE (?1 = 0 OR c.requested_by = ?1) AND (?2 = '' OR c.status = ?2)
			AND (c.status IN ('queued','running') OR c.id IN (
				SELECT id FROM conversions WHERE status IN ('completed','failed')
					AND (?1 = 0 OR requested_by = ?1) AND (?2 = '' OR status = ?2)
				ORDER BY finished_at DESC, id DESC LIMIT ?3))
		ORDER BY CASE c.status WHEN 'running' THEN 0 WHEN 'queued' THEN 1 ELSE 2 END,
			CASE WHEN c.status IN ('queued','running') THEN c.id END, c.finished_at DESC, c.id DESC`,
		requestedBy, status, finished)
}

// ConversionStates returns, for every media whose latest job is queued, running
// or failed, that job; ordered by job id, i.e. queue order.
func (s *Store) ConversionStates(ctx context.Context) ([]ConversionState, error) {
	return queryAll(ctx, s.DB, func(r scanner, c *ConversionState) error {
		return r.Scan(&c.ID, &c.MediaID, &c.Status, &c.Progress, &c.Error)
	}, `SELECT id, media_id, status, progress, error FROM conversions
		WHERE id IN (SELECT MAX(id) FROM conversions GROUP BY media_id) AND status <> 'completed' ORDER BY id`)
}

// MediaRequester is a request whose book and media type match a media row.
type MediaRequester struct {
	UserID    int64
	Status    model.RequestStatus
	Kindle    bool
	UpdatedAt time.Time
}

// MediaRequesters returns the approved and available requests for a media,
// oldest first.
func (s *Store) MediaRequesters(ctx context.Context, mediaID int64) ([]MediaRequester, error) {
	return queryAll(ctx, s.DB, func(r scanner, q *MediaRequester) error {
		return r.Scan(&q.UserID, &q.Status, &q.Kindle, timeCol{&q.UpdatedAt})
	}, `SELECT r.requested_by, r.status, r.kindle, r.updated_at FROM requests r
		JOIN book_media m ON m.book_id = r.book_id AND m.media_type = r.media_type
		WHERE m.id = ? AND r.status IN ('approved','available') ORDER BY r.id`, mediaID)
}
