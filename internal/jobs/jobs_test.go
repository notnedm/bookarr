package jobs

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"
)

// start runs s and returns a function that stops it and waits for its jobs.
func start(s *Scheduler) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Start(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
		panic("unreachable")
	}
}

func TestTriggersCoalesceWithoutOverlap(t *testing.T) {
	s := New(slog.New(slog.DiscardHandler))
	started, release := make(chan struct{}), make(chan struct{})
	s.Register("slow", "Slow", time.Hour, func(context.Context) error {
		started <- struct{}{}
		<-release
		return errors.New("boom")
	})
	persisted := make(chan Status, 8)
	s.Persist = func(st Status) { persisted <- st }
	stop := start(s)

	receive(t, started) // the run at startup
	for range 3 {
		if err := s.Trigger("slow"); err != nil {
			t.Fatal(err)
		}
	}
	if !s.List()[0].Running {
		t.Error("not reported as running")
	}
	select {
	case <-started:
		t.Fatal("job overlapped itself")
	case <-time.After(20 * time.Millisecond):
	}
	release <- struct{}{}
	receive(t, persisted)
	receive(t, started) // the single queued run
	release <- struct{}{}
	st := receive(t, persisted)
	select {
	case <-started:
		t.Fatal("repeated triggers queued more than one run")
	case <-time.After(20 * time.Millisecond):
	}
	stop()
	if st.LastError != "boom" || st.LastRun == nil || st.Running {
		t.Errorf("status = %+v", st)
	}
}

func TestRestoredJobsKeepTheirSchedule(t *testing.T) {
	s := New(slog.New(slog.DiscardHandler))
	ran := make(chan string, 2)
	for _, name := range []string{"recent", "overdue"} {
		s.Register(name, name, time.Hour, func(context.Context) error { ran <- name; return nil })
	}
	recent, overdue := time.Now().Add(-10*time.Minute), time.Now().Add(-2*time.Hour)
	s.Restore(Status{Name: "recent", LastRun: &recent})
	s.Restore(Status{Name: "overdue", LastRun: &overdue})
	stop := start(s)
	defer stop()

	if got := receive(t, ran); got != "overdue" {
		t.Fatalf("ran %q first", got)
	}
	st := s.List()[0]
	if st.NextRun == nil || st.NextRun.Sub(recent.Add(time.Hour)).Abs() > time.Second {
		t.Errorf("recent next run = %v, want about %v", st.NextRun, recent.Add(time.Hour))
	}
}

func TestTriggerUnknown(t *testing.T) {
	if err := New(slog.New(slog.DiscardHandler)).Trigger("x"); !errors.Is(err, ErrUnknownJob) {
		t.Fatalf("err = %v", err)
	}
}
