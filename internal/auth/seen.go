package auth

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/store"
)

const (
	seenInterval = 5 * time.Minute
	seenLimit    = 10_000 // entries before stale ones are dropped
)

// seenThrottle limits how often a user's last_seen_at is written.
type seenThrottle struct {
	mu   sync.Mutex
	last map[int64]time.Time
}

// allow reports whether userID is due to be recorded at now, and if so counts
// it as recorded.
func (t *seenThrottle) allow(userID int64, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if at, ok := t.last[userID]; ok && now.Sub(at) < seenInterval {
		return false
	}
	if t.last == nil {
		t.last = make(map[int64]time.Time)
	}
	t.last[userID] = now
	if len(t.last) > seenLimit {
		for id, at := range t.last {
			if now.Sub(at) >= seenInterval {
				delete(t.last, id)
			}
		}
	}
	return true
}

// touchSeen records the activity of userID in the background.
func touchSeen(ctx context.Context, st *store.Store, userID int64) {
	ctx = context.WithoutCancel(ctx)
	go func() {
		if err := st.TouchSeen(ctx, userID); err != nil {
			slog.DebugContext(ctx, "auth: recording last seen", "user", userID, "error", err)
		}
	}()
}
