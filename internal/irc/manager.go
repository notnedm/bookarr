package irc

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

var errManagerClosed = errors.New("irc: shutting down")

// Manager owns the IRC connections, one per indexer, and the downloads in
// progress.
type Manager struct {
	logger  *slog.Logger
	version string
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	// Timings; tests shorten them.
	sendEvery, idleTimeout, nickServTimeout time.Duration
	searchTimeout, offerTimeout, retryMin   time.Duration

	mu        sync.Mutex
	slots     map[int64]*slot
	downloads map[string]*download // by item directory
}

// slot is the lasting state of one indexer across connections.
type slot struct {
	dial   chan struct{} // held while connecting or joining
	search chan struct{} // held while searching
	// lastSearch is guarded by search.
	lastSearch time.Time
	// session is guarded by dial for writing, and by Manager.mu.
	session *session
}

// NewManager returns a Manager; version is reported in CTCP VERSION replies.
func NewManager(logger *slog.Logger, version string) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		logger: logger, version: version, ctx: ctx, cancel: cancel,
		sendEvery: time.Second, idleTimeout: 10 * time.Minute, nickServTimeout: 15 * time.Second,
		searchTimeout: 90 * time.Second, offerTimeout: 3 * time.Hour, retryMin: 30 * time.Second,
		slots: map[int64]*slot{}, downloads: map[string]*download{},
	}
}

// Close disconnects everything. Unfinished downloads stay on disk and are
// requested again by the next Manager.
func (m *Manager) Close() {
	m.mu.Lock()
	m.cancel()
	var sessions []*session
	for _, sl := range m.slots {
		if sl.session != nil {
			sessions = append(sessions, sl.session)
		}
	}
	m.mu.Unlock()
	for _, s := range sessions {
		s.close(errManagerClosed)
	}
	m.wg.Wait()
}

// Test connects, authenticates and joins the channel on a connection of its own.
func (m *Manager) Test(ctx context.Context, src Source) error {
	ctx, stop := m.bound(ctx)
	defer stop()
	s, err := m.connect(ctx, src.IRCSource)
	if err != nil {
		return err
	}
	s.close(nil)
	return nil
}

// bound cancels ctx when the Manager closes.
func (m *Manager) bound(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.ctx, cancel)
	return ctx, func() { stop(); cancel() }
}

func (m *Manager) slot(indexerID int64) *slot {
	m.mu.Lock()
	defer m.mu.Unlock()
	sl := m.slots[indexerID]
	if sl == nil {
		sl = &slot{dial: make(chan struct{}, 1), search: make(chan struct{}, 1)}
		m.slots[indexerID] = sl
	}
	return sl
}

// acquire returns the indexer's joined session, connecting, reconnecting after
// a settings change or rejoining as needed. The caller must release it.
func (m *Manager) acquire(ctx context.Context, src Source) (*session, error) {
	ctx, stop := m.bound(ctx)
	defer stop()
	sl := m.slot(src.IndexerID)
	select {
	case sl.dial <- struct{}{}:
		defer func() { <-sl.dial }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	if s := sl.session; s != nil {
		if s.src == src.IRCSource && s.hold() {
			if s.isJoined() {
				return s, nil
			}
			if err := s.join(ctx); err != nil {
				s.release()
				return nil, err
			}
			return s, nil
		}
		s.close(errors.New("irc: the indexer settings changed"))
	}

	s, err := m.connect(ctx, src.IRCSource)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	closed := m.ctx.Err() != nil
	if !closed {
		sl.session = s
	}
	m.mu.Unlock()
	if closed {
		s.close(errManagerClosed)
		return nil, errManagerClosed
	}
	return s, nil
}
