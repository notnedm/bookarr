package store

import (
	"context"
	"time"
)

// JobRun is a row of job_runs: the last execution of a scheduled job.
type JobRun struct {
	Name           string
	LastRun        time.Time
	LastDurationMs int64
	LastError      string
}

// SaveJobRun records the last execution of a job.
func (s *Store) SaveJobRun(ctx context.Context, r JobRun) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO job_runs(name, last_run, last_duration_ms, last_error) VALUES(?,?,?,?)
		ON CONFLICT(name) DO UPDATE SET last_run=excluded.last_run, last_duration_ms=excluded.last_duration_ms,
			last_error=excluded.last_error`,
		r.Name, formatTime(r.LastRun), r.LastDurationMs, r.LastError)
	return err
}

// ListJobRuns returns every recorded job run.
func (s *Store) ListJobRuns(ctx context.Context) ([]JobRun, error) {
	return queryAll(ctx, s.DB, func(r scanner, j *JobRun) error {
		return r.Scan(&j.Name, timeCol{&j.LastRun}, &j.LastDurationMs, &j.LastError)
	}, `SELECT name, last_run, last_duration_ms, last_error FROM job_runs ORDER BY name`)
}
