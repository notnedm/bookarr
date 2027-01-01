package irc

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/parser"
)

const (
	maxQueryBytes   = 200
	maxResultsBytes = 16 << 20
	// maxResultsText bounds what is inflated from a results archive.
	maxResultsText = 64 << 20
	// maxAbandoned bounds the unanswered searches remembered per indexer.
	maxAbandoned = 8
)

type searchReply struct {
	offer offer
	none  bool // the bot found nothing
}

// searchWait is the running search of a session.
type searchWait struct {
	bot   string // folded
	query string // parser.Squash form, which survives a bot rewriting punctuation
	// abandoned are earlier queries, squashed, that were never answered.
	abandoned []string
	reply     chan searchReply
}

// stale reports whether text, a reply echoing its query, answers an abandoned
// search rather than this one. A reply echoing no known query is not stale.
func (w *searchWait) stale(text string) bool {
	text = parser.Squash(text)
	current := strings.Contains(text, w.query)
	return slices.ContainsFunc(w.abandoned, func(q string) bool {
		return strings.Contains(text, q) && (!current || len(q) > len(w.query))
	})
}

func (w *searchWait) deliver(r searchReply) {
	select {
	case w.reply <- r:
	default:
	}
}

// Search asks the channel's search bot and returns the files it lists that are
// served by a bot currently in the channel. Searches of one indexer run one at
// a time, at least its search delay apart, and not before SearchSettle has
// passed since the channel was joined.
func (m *Manager) Search(ctx context.Context, src Source, query string) ([]model.Release, error) {
	query = oneLine(query, maxQueryBytes)
	if query == "" {
		return nil, errors.New("irc: empty search query")
	}
	bot := src.SearchBot
	delay := time.Duration(src.SearchDelay) * time.Second
	ctx, stop := m.bound(ctx)
	defer stop()

	sl := m.slot(src.IndexerID)
	select {
	case sl.search <- struct{}{}:
		defer func() { <-sl.search }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if wait := time.Until(sl.lastSearch.Add(delay)); !sl.lastSearch.IsZero() && wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	s, err := m.acquire(ctx, src)
	if err != nil {
		return nil, err
	}
	defer s.release()
	if err := s.settle(ctx, m.SearchSettle); err != nil {
		return nil, err
	}

	w := &searchWait{bot: fold(bot), query: parser.Squash(query), abandoned: sl.abandoned, reply: make(chan searchReply, 1)}
	s.mu.Lock()
	s.search = w
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.search = nil
		s.mu.Unlock()
	}()

	err = s.send(ctx, "PRIVMSG "+src.Channel+" :@"+bot+" "+query)
	sl.lastSearch = time.Now()
	if err != nil {
		return nil, err
	}

	var reply searchReply
	answered := false
	defer func() {
		if !answered && w.query != "" {
			sl.abandoned = append(sl.abandoned[max(0, len(sl.abandoned)-maxAbandoned+1):], w.query)
		}
	}()
	timeout := time.NewTimer(m.searchTimeout)
	defer timeout.Stop()
	select {
	case reply = <-w.reply:
	case <-s.done:
		select {
		case reply = <-w.reply:
		default:
			return nil, s.cause()
		}
	case <-timeout.C:
		return nil, fmt.Errorf("irc: search bot %s did not answer", bot)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	answered = true
	if reply.none {
		return []model.Release{}, nil
	}
	return fetchResults(ctx, s, src, reply.offer)
}

// fetchResults downloads the results file to a temporary file and parses it.
func fetchResults(ctx context.Context, s *session, src Source, o offer) ([]model.Release, error) {
	f, err := os.CreateTemp("", "bookarr-irc-results-*")
	if err != nil {
		return nil, fmt.Errorf("irc: storing search results: %w", err)
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()
	if err := receive(ctx, o, s.local, f, maxResultsBytes, nil); err != nil {
		return nil, fmt.Errorf("irc: receiving search results: %w", err)
	}

	if !strings.HasSuffix(strings.ToLower(o.name), ".zip") {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, fmt.Errorf("irc: reading search results: %w", err)
		}
		return parseResults(f, src, s.hasMember)
	}
	zr, err := zip.NewReader(f, o.size)
	if err != nil {
		return nil, fmt.Errorf("irc: reading search results: %w", err)
	}
	for _, entry := range zr.File {
		if !strings.HasSuffix(strings.ToLower(entry.Name), ".txt") {
			continue
		}
		r, err := entry.Open()
		if err != nil {
			return nil, fmt.Errorf("irc: reading search results: %w", err)
		}
		defer r.Close()
		return parseResults(io.LimitReader(r, maxResultsText), src, s.hasMember)
	}
	return nil, errors.New("irc: the search results archive holds no .txt file")
}
