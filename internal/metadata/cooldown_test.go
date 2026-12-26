package metadata

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestRateLimitedProviderCoolsDown(t *testing.T) {
	var googleCalls atomic.Int32
	routes := searchRoutes()
	routes["GET /gb/volumes"] = func(w http.ResponseWriter, _ *http.Request) {
		googleCalls.Add(1)
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	}
	s := newTestService(t, allButHardcover, routes)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	search := func(text string) {
		t.Helper()
		if _, err := s.Search(context.Background(), Query{Text: text, Limit: 10}); err != nil {
			t.Fatalf("search %q: %v", text, err)
		}
	}
	search("dune")
	search("emma") // different cache key: would call Google again without the cooldown
	if got := googleCalls.Load(); got != 1 {
		t.Fatalf("Google called %d times during the cooldown, want 1", got)
	}

	now = now.Add(121 * time.Second)
	search("persuasion")
	if got := googleCalls.Load(); got != 2 {
		t.Fatalf("Google called %d times after the cooldown, want 2", got)
	}
}
