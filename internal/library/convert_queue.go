package library

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

const (
	maxConversionWorkers = 4
	// queueTTL bounds how long rows deleted along with their media can skew
	// the cached queue positions.
	queueTTL       = 2 * time.Second
	claimRetryWait = 5 * time.Second
)

// queueEntry is the cached conversion state of one media.
type queueEntry struct {
	id       int64
	status   model.ConversionStatus
	position int // 1-based while queued
	progress float64
	lastErr  string
}

// queueState returns the queue keyed by media id. It is loaded with one query
// and shared until the queue changes; the map is never modified afterwards.
func (s *Service) queueState(ctx context.Context) map[int64]queueEntry {
	c := &s.convert
	c.queueMu.Lock()
	defer c.queueMu.Unlock()
	if !c.queueAt.IsZero() && time.Since(c.queueAt) < queueTTL {
		return c.queue
	}
	states, err := s.st.ConversionStates(ctx)
	if err != nil {
		s.logger.Warn("library: reading the conversion queue", "error", err)
		return c.queue
	}
	queue := make(map[int64]queueEntry, len(states))
	position := 0
	for _, st := range states {
		e := queueEntry{id: st.ID, status: st.Status}
		switch st.Status {
		case model.ConversionQueued:
			position++
			e.position = position
		case model.ConversionRunning:
			e.progress = st.Progress
		case model.ConversionFailed:
			e.lastErr = st.Error
		}
		queue[st.MediaID] = e
	}
	c.queue, c.queueAt = queue, time.Now()
	return queue
}

func (s *Service) invalidateQueue() {
	s.convert.queueMu.Lock()
	s.convert.queueAt = time.Time{}
	s.convert.queueMu.Unlock()
}

func (s *Service) wakeConversions() {
	select {
	case s.convert.wake <- struct{}{}:
	default: // a wake-up is already pending
	}
}

// EnqueueConversion queues a conversion of the media's largest EPUB to the
// configured Kindle format and returns the job id. userID 0 records no
// requester. It fails with ErrKindleCompatible, ErrNoEPUB, ErrConversionRunning
// or ErrConversionUnavailable when there is nothing to queue.
func (s *Service) EnqueueConversion(ctx context.Context, mediaID, userID int64) (int64, error) {
	format, err := s.checkConversion(ctx, mediaID)
	if err != nil {
		return 0, err
	}
	job := store.ConversionJob{MediaID: mediaID, Format: format, RequestedBy: userID}
	added, err := s.st.EnqueueConversionJob(ctx, &job)
	if err != nil {
		return 0, err
	}
	if !added {
		return 0, ErrConversionRunning
	}
	s.invalidateQueue()
	s.publishConversion(ctx, "conversion.queued", job.ID)
	s.wakeConversions()
	return job.ID, nil
}

// CancelConversion removes a queued job; store.ErrNotFound when id is not
// queued (any more).
func (s *Service) CancelConversion(ctx context.Context, id int64) error {
	if err := s.st.CancelQueuedConversion(ctx, id); err != nil {
		return err
	}
	s.invalidateQueue()
	return nil
}

// StartConversions requeues interrupted jobs and starts ConversionConcurrency
// workers that run the queue in order until ctx ends. It does not block; use
// WaitConversions after cancelling ctx.
func (s *Service) StartConversions(ctx context.Context) {
	if err := s.st.RequeueRunningConversions(ctx); err != nil {
		s.logger.Error("library: requeueing interrupted conversions", "error", err)
	}
	s.invalidateQueue()
	for range min(max(s.ConversionConcurrency, 1), maxConversionWorkers) {
		s.convert.workers.Add(1)
		go func() {
			defer s.convert.workers.Done()
			s.conversionWorker(ctx)
		}()
	}
}

// WaitConversions blocks until the workers have stopped.
func (s *Service) WaitConversions() { s.convert.workers.Wait() }

func (s *Service) conversionWorker(ctx context.Context) {
	for ctx.Err() == nil {
		id, err := s.st.ClaimConversionJob(ctx)
		var retry <-chan time.Time
		switch {
		case err == nil:
			s.wakeConversions() // another worker may take the next job
			s.runJob(ctx, id)
			continue
		case !errors.Is(err, store.ErrNotFound):
			if ctx.Err() != nil {
				return
			}
			s.logger.Warn("library: claiming a conversion", "error", err)
			retry = time.After(claimRetryWait)
		}
		select {
		case <-ctx.Done():
		case <-s.convert.wake:
		case <-retry:
		}
	}
}

// runJob converts a claimed job and records the outcome. Every failure ends the
// job; one interrupted by ctx stays running and is requeued at the next start.
func (s *Service) runJob(ctx context.Context, id int64) {
	s.invalidateQueue()
	job, err := s.st.GetConversionJob(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) || ctx.Err() != nil {
			return
		}
		s.logger.Warn("library: reading conversion", "conversion", id, "error", err)
		s.finishJob(ctx, &store.ConversionJob{ID: id, Status: model.ConversionFailed, Error: err.Error()})
		return
	}
	s.publishConversion(ctx, "conversion.progress", id)

	published := 0
	source, err := s.runConversion(ctx, job, func(percent int) {
		if percent <= published {
			return
		}
		published = percent
		if err := s.st.SetConversionProgress(ctx, id, float64(percent)/100); err != nil {
			s.logger.Debug("library: saving conversion progress", "conversion", id, "error", err)
			return
		}
		s.invalidateQueue()
		s.publishConversion(ctx, "conversion.progress", id)
	})
	if err != nil && ctx.Err() != nil {
		return
	}

	job.Status = model.ConversionCompleted
	if err != nil {
		s.logger.Warn("library: conversion failed", "media", job.MediaID, "source", source, "error", err)
		job.Status, job.Error = model.ConversionFailed, err.Error()
		if source != "" { // the error is shown to users who may not see paths
			job.Error = strings.ReplaceAll(job.Error, filepath.Dir(source)+string(filepath.Separator), "")
		}
	}
	if s.finishJob(ctx, job) {
		s.notifyConversion(context.WithoutCancel(ctx), job)
	}
}

// finishJob stores the outcome of a claimed job and publishes it. A job left
// running would block its media, so writing is retried until it succeeds or ctx
// ends (the next start then requeues the job).
func (s *Service) finishJob(ctx context.Context, job *store.ConversionJob) bool {
	for {
		err := s.st.FinishConversionJob(context.WithoutCancel(ctx), job)
		if err == nil {
			break
		}
		if errors.Is(err, store.ErrNotFound) { // the media was deleted meanwhile
			return false
		}
		s.logger.Error("library: finishing conversion", "conversion", job.ID, "error", err)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(claimRetryWait):
		}
	}
	s.invalidateQueue()
	s.publishConversion(context.WithoutCancel(ctx), "conversion."+string(job.Status), job.ID)
	return true
}

// publishConversion sends the job's current state to its requester and the
// library managers.
func (s *Service) publishConversion(ctx context.Context, eventType string, id int64) {
	if s.Events == nil {
		return
	}
	job, err := s.st.GetConversionJob(ctx, id)
	if err == nil {
		var dtos []model.ConversionDTO
		if dtos, err = s.ConversionDTOs(ctx, []store.ConversionJob{*job}); err == nil {
			s.Events.Publish(events.Event{Type: eventType, UserID: job.RequestedBy, ManagersToo: true, Data: dtos[0]})
			return
		}
	}
	s.logger.Debug("library: publishing conversion", "conversion", id, "error", err)
}

// ConversionDTOs converts jobs with a number of queries independent of their
// count.
func (s *Service) ConversionDTOs(ctx context.Context, jobs []store.ConversionJob) ([]model.ConversionDTO, error) {
	var userIDs []int64
	for _, j := range jobs {
		if j.RequestedBy != 0 {
			userIDs = append(userIDs, j.RequestedBy)
		}
	}
	users, err := s.st.UsersByIDs(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	var ownerID int64
	if len(users) > 0 {
		owner, err := s.st.Owner(ctx)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if owner != nil {
			ownerID = owner.ID
		}
	}
	queue := s.queueState(ctx)
	out := make([]model.ConversionDTO, len(jobs))
	for i, j := range jobs {
		out[i] = model.ConversionDTO{
			ID: j.ID, BookID: j.BookID, MediaID: j.MediaID, BookTitle: j.BookTitle, CoverURL: j.CoverURL,
			Format: j.Format, Status: j.Status, Progress: j.Progress, Error: j.Error, FileID: j.ResultFileID,
			CreatedAt: j.CreatedAt, FinishedAt: j.FinishedAt,
		}
		if e := queue[j.MediaID]; e.id == j.ID && j.Status == model.ConversionQueued {
			out[i].QueuePosition = e.position
		}
		if u, ok := users[j.RequestedBy]; ok {
			out[i].RequestedBy = &model.UserDTO{
				ID: u.ID, AuthProvider: u.AuthProvider, PlexID: u.PlexID, Username: u.Username, Email: u.Email,
				Avatar: u.Avatar, Permissions: u.Permissions, IsOwner: u.ID == ownerID, CreatedAt: u.CreatedAt,
			}
		}
	}
	return out, nil
}
