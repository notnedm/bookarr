// Package jobs is a small interval scheduler.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
)

// ErrUnknownJob is returned by Trigger for a name that was never registered.
var ErrUnknownJob = errors.New("jobs: unknown job")

// Status is a snapshot of one job.
type Status struct {
	Name            string     `json:"name"`
	DisplayName     string     `json:"displayName"`
	IntervalSeconds int64      `json:"intervalSeconds"`
	LastRun         *time.Time `json:"lastRun"`
	NextRun         *time.Time `json:"nextRun"`
	LastDurationMs  int64      `json:"lastDurationMs"`
	LastError       string     `json:"lastError"`
	Running         bool       `json:"running"`
}

type job struct {
	status   Status // guarded by Scheduler.mu
	interval time.Duration
	fn       func(context.Context) error
	trigger  chan struct{}
	reset    chan struct{} // interval changed
}

// Scheduler runs registered jobs at their interval. Each job has its own
// goroutine, so a job never overlaps itself.
type Scheduler struct {
	// Persist, when set, receives a job's status after every run. Set it
	// before Start.
	Persist func(Status)

	logger   *slog.Logger
	mu       sync.Mutex
	jobs     []*job
	restored map[string]Status
}

// New returns an empty scheduler.
func New(logger *slog.Logger) *Scheduler {
	return &Scheduler{logger: logger, restored: map[string]Status{}}
}

// Register adds a job. Jobs must be registered before Start; a duplicate name
// or non-positive interval panics.
func (s *Scheduler) Register(name, displayName string, interval time.Duration, fn func(context.Context) error) {
	if interval <= 0 {
		panic(fmt.Sprintf("jobs: %s: non-positive interval", name))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.find(name) != nil {
		panic("jobs: duplicate job " + name)
	}
	s.jobs = append(s.jobs, &job{
		status:   Status{Name: name, DisplayName: displayName, IntervalSeconds: int64(interval / time.Second)},
		interval: interval,
		fn:       fn,
		trigger:  make(chan struct{}, 1),
		reset:    make(chan struct{}, 1),
	})
}

// SetInterval changes a job's interval. The next run is rescheduled relative
// to the last run (or now, when it never ran).
func (s *Scheduler) SetInterval(name string, interval time.Duration) error {
	if interval <= 0 {
		return fmt.Errorf("jobs: %s: non-positive interval", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.find(name)
	if j == nil {
		return fmt.Errorf("%w: %q", ErrUnknownJob, name)
	}
	if j.interval == interval {
		return nil
	}
	j.interval = interval
	j.status.IntervalSeconds = int64(interval / time.Second)
	select {
	case j.reset <- struct{}{}:
	default:
	}
	return nil
}

// Restore seeds last-run information (Name, LastRun, LastDurationMs,
// LastError) from a previous process. Call before Start.
func (s *Scheduler) Restore(st Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.restored[st.Name] = st
}

// Start runs the jobs until ctx is done, then waits for running jobs to
// return. A job with no recorded run starts immediately; otherwise it runs
// when its interval since the last run has elapsed.
func (s *Scheduler) Start(ctx context.Context) {
	var wg sync.WaitGroup
	s.mu.Lock()
	for _, j := range s.jobs {
		delay := time.Duration(0)
		if prev, ok := s.restored[j.status.Name]; ok && prev.LastRun != nil {
			j.status.LastRun = prev.LastRun
			j.status.LastDurationMs = prev.LastDurationMs
			j.status.LastError = prev.LastError
			delay = max(0, min(j.interval, time.Until(prev.LastRun.Add(j.interval))))
		}
		next := time.Now().UTC().Add(delay)
		j.status.NextRun = &next
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.loop(ctx, j, delay)
		}()
	}
	s.mu.Unlock()
	<-ctx.Done()
	wg.Wait()
}

// Trigger runs a job as soon as possible without blocking. Triggering a
// running job queues one further run.
func (s *Scheduler) Trigger(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.find(name)
	if j == nil {
		return fmt.Errorf("%w: %q", ErrUnknownJob, name)
	}
	select {
	case j.trigger <- struct{}{}:
	default: // a run is already queued
	}
	return nil
}

// List returns the status of every job in registration order.
func (s *Scheduler) List() []Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Status, len(s.jobs))
	for i, j := range s.jobs {
		out[i] = j.status
	}
	return out
}

func (s *Scheduler) find(name string) *job {
	for _, j := range s.jobs {
		if j.status.Name == name {
			return j
		}
	}
	return nil
}

func (s *Scheduler) loop(ctx context.Context, j *job, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-j.trigger:
		case <-j.reset:
			s.mu.Lock()
			wait := j.interval
			if j.status.LastRun != nil {
				wait = max(0, time.Until(j.status.LastRun.Add(j.interval)))
			}
			if !j.status.Running {
				next := time.Now().UTC().Add(wait)
				j.status.NextRun = &next
			}
			s.mu.Unlock()
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(wait)
			continue
		}
		if ctx.Err() != nil {
			return
		}
		s.run(ctx, j)
		s.mu.Lock()
		interval := j.interval
		s.mu.Unlock()
		timer.Reset(interval)
	}
}

func (s *Scheduler) run(ctx context.Context, j *job) {
	start := time.Now().UTC()
	s.mu.Lock()
	j.status.Running = true
	j.status.NextRun = nil
	s.mu.Unlock()

	err := call(ctx, j.fn)
	duration := time.Since(start)

	s.mu.Lock()
	next := time.Now().UTC().Add(j.interval)
	j.status.Running = false
	j.status.LastRun = &start
	j.status.NextRun = &next
	j.status.LastDurationMs = duration.Milliseconds()
	j.status.LastError = ""
	if err != nil {
		j.status.LastError = err.Error()
	}
	status := j.status
	s.mu.Unlock()

	if err != nil && ctx.Err() == nil {
		s.logger.Error("job failed", "job", status.Name, "duration", duration, "error", err)
	} else {
		s.logger.Debug("job finished", "job", status.Name, "duration", duration)
	}
	if s.Persist != nil {
		s.Persist(status)
	}
}

func call(ctx context.Context, fn func(context.Context) error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("panic: %v\n%s", v, debug.Stack())
		}
	}()
	return fn(ctx)
}
