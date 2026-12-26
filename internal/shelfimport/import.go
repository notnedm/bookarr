package shelfimport

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// KeyPrefix starts the foreign id of a shelf book no provider knows:
// "import:<source>:<source book id>".
const KeyPrefix = "import:"

const (
	lookupInterval   = 500 * time.Millisecond // two metadata lookups a second
	maxUnmatchedRows = 500
)

// Event types published while importing.
const (
	EventProgress  = "shelf.import.progress"
	EventCompleted = "shelf.import.completed"
)

// The states of an import.
const (
	StatusRunning   = "running"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
)

// ErrRunning reports that the user already has an import in progress.
var ErrRunning = errors.New("an import is already running")

// Finder identifies one book, as metadata.Service.Find does.
type Finder interface {
	Find(ctx context.Context, isbn, title, author string) (*model.Work, error)
}

// Counts is the outcome so far; every processed row is in exactly one count.
type Counts struct {
	Added     int `json:"added"`
	Updated   int `json:"updated"`
	Unmatched int `json:"unmatched"`
	Skipped   int `json:"skipped"`
}

// UnmatchedRow is a book no metadata provider could identify.
type UnmatchedRow struct {
	Title  string `json:"title"`
	Author string `json:"author"`
	ISBN   string `json:"isbn"`
}

// Summary is the state of one import.
type Summary struct {
	ImportID string `json:"importId"`
	Source   string `json:"source"`
	Status   string `json:"status"`
	Done     int    `json:"done"`
	Total    int    `json:"total"`
	Counts
	UnmatchedRows []UnmatchedRow `json:"unmatchedRows"`
	Error         string         `json:"error,omitempty"`
}

// Service runs imports and remembers each user's latest one in memory.
type Service struct {
	store   *store.Store
	finder  Finder
	publish func(events.Event)
	logger  *slog.Logger

	interval time.Duration // between lookups; shortened by tests

	mu   sync.Mutex
	jobs map[int64]*Job // latest per user
}

// New returns a Service publishing live updates through publish.
func New(st *store.Store, finder Finder, publish func(events.Event), logger *slog.Logger) *Service {
	return &Service{store: st, finder: finder, publish: publish, logger: logger,
		interval: lookupInterval, jobs: map[int64]*Job{}}
}

// Job is one import. Start it with Run.
type Job struct {
	ID string

	s      *Service
	userID int64
	rows   []Row
	next   time.Time // earliest time of the next lookup

	summary Summary // guarded by s.mu
}

// Begin registers the user's import of f, or returns ErrRunning.
func (s *Service) Begin(userID int64, f *File) (*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j := s.jobs[userID]; j != nil && j.summary.Status == StatusRunning {
		return nil, ErrRunning
	}
	id := rand.Text()
	j := &Job{ID: id, s: s, userID: userID, rows: f.Rows, summary: Summary{
		ImportID: id, Source: f.Source, Status: StatusRunning,
		Done: f.Skipped, Total: len(f.Rows) + f.Skipped,
		Counts: Counts{Skipped: f.Skipped}, UnmatchedRows: []UnmatchedRow{},
	}}
	s.jobs[userID] = j
	return j, nil
}

// Summary returns the user's import with the given id; "latest" matches the
// most recent one.
func (s *Service) Summary(userID int64, id string) (Summary, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[userID]
	if j == nil || (id != "latest" && id != j.ID) {
		return Summary{}, false
	}
	// Rows are only ever appended, so the slice is safe to share.
	return j.summary, true
}

type outcome int

const (
	added outcome = iota
	updated
	unmatched
	skipped
)

// Run imports the rows. It stops at the first storage error or when ctx ends.
func (j *Job) Run(ctx context.Context) {
	s, source := j.s, j.summary.Source // Source never changes
	var failure error
	for _, row := range j.rows {
		result, err := j.importRow(ctx, source, row)
		if err != nil {
			failure = err
			break
		}
		s.mu.Lock()
		sum := &j.summary
		sum.Done++
		switch result {
		case added:
			sum.Added++
		case updated:
			sum.Updated++
		case skipped:
			sum.Skipped++
		case unmatched:
			sum.Unmatched++
			if len(sum.UnmatchedRows) < maxUnmatchedRows {
				code := row.ISBN13
				if code == "" {
					code = row.ISBN
				}
				sum.UnmatchedRows = append(sum.UnmatchedRows, UnmatchedRow{Title: row.Title, Author: row.Author, ISBN: code})
			}
		}
		done, total := sum.Done, sum.Total
		s.mu.Unlock()
		j.send(EventProgress, map[string]any{"importId": j.ID, "done": done, "total": total})
	}

	j.rows = nil
	s.mu.Lock()
	j.summary.Status = StatusCompleted
	if failure != nil {
		j.summary.Status, j.summary.Error = StatusFailed, "The import was interrupted; upload the file again to finish it."
	}
	counts := j.summary.Counts
	s.mu.Unlock()
	if failure != nil {
		s.logger.Warn("shelf import failed", "user", j.userID, "source", source, "error", failure)
	}
	j.send(EventCompleted, struct {
		ImportID string `json:"importId"`
		Counts
	}{j.ID, counts})
}

func (j *Job) send(kind string, data any) {
	j.s.publish(events.Event{Type: kind, UserID: j.userID, Data: data})
}

// errLookup reports that a row could not be looked up, so whether a provider
// knows the book is open.
var errLookup = errors.New("metadata lookup failed")

// match looks the row up by ISBN-13, ISBN-10 and then title and author. It
// returns nil when no provider knows the book, and errLookup when none matched
// but a lookup failed.
func (j *Job) match(ctx context.Context, row Row) (*model.Work, error) {
	queries := make([][3]string, 0, 3)
	for _, code := range []string{row.ISBN13, row.ISBN} {
		// An ISBN-10 names the same edition as its 978 form.
		if code == "" || (len(code) == 10 && len(row.ISBN13) == 13 && row.ISBN13[3:12] == code[:9]) {
			continue
		}
		queries = append(queries, [3]string{code})
	}
	queries = append(queries, [3]string{"", row.Title, row.Author})
	var failed error
	for _, q := range queries {
		if wait := time.Until(j.next); wait > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		j.next = time.Now().Add(j.s.interval)
		w, err := j.s.finder.Find(ctx, q[0], q[1], q[2])
		switch {
		case err == nil:
			return w, nil
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case !errors.Is(err, metadata.ErrNotFound):
			j.s.logger.Warn("shelf import: lookup failed", "title", row.Title, "error", err)
			failed = errLookup
		}
	}
	return nil, failed
}

func (j *Job) importRow(ctx context.Context, source string, row Row) (outcome, error) {
	st := j.s.store
	key := KeyPrefix + source + ":" + row.ID
	// Set when an earlier import could not match the book.
	stored, err := j.find(ctx, key, 0)
	if err != nil {
		return 0, err
	}
	work, err := j.match(ctx, row)
	if errors.Is(err, errLookup) {
		// Not stored: under an import: key it could duplicate the entry that a
		// working lookup would have found. Importing the file again retries it.
		return skipped, nil
	}
	if err != nil {
		return 0, err
	}
	if work == nil {
		if stored == nil {
			b := &store.ShelfBook{UserID: j.userID, ForeignID: key, Title: row.Title, Author: row.Author, PageCount: row.Pages}
			apply(b, row)
			return unmatched, st.UpsertShelfBook(ctx, b)
		}
		if merge(stored, row) {
			return unmatched, st.UpsertShelfBook(ctx, stored)
		}
		return unmatched, nil
	}

	var bookID int64
	switch book, err := st.FindBookForWork(ctx, work); {
	case err == nil:
		bookID = book.ID
	case !errors.Is(err, store.ErrNotFound):
		return 0, err
	}
	b, err := j.find(ctx, work.ForeignID, bookID)
	if err != nil {
		return 0, err
	}
	result := updated
	switch {
	case b != nil:
		if !merge(b, row) {
			result = skipped
		}
	default:
		if stored != nil {
			// Matched now: the entry moves to the book's identity.
			b = stored
			merge(b, row)
		} else {
			result = added
			b = &store.ShelfBook{UserID: j.userID}
			apply(b, row)
		}
		b.ForeignID, b.BookID = work.ForeignID, bookID
		b.Snapshot(work)
		if b.PageCount == 0 {
			b.PageCount = row.Pages
		}
		if b.Author == "" {
			b.Author = row.Author
		}
	}
	if result != skipped {
		if err := st.UpsertShelfBook(ctx, b); err != nil {
			return 0, fmt.Errorf("saving %q: %w", row.Title, err)
		}
	}
	if stored != nil {
		if err := st.DeleteShelfBook(ctx, j.userID, key, 0); err != nil {
			return 0, err
		}
	}
	return result, nil
}

// find returns the user's shelf row, or nil.
func (j *Job) find(ctx context.Context, foreignID string, bookID int64) (*store.ShelfBook, error) {
	b, err := j.s.store.FindShelfBook(ctx, j.userID, foreignID, bookID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return b, err
}

// apply fills the shelf state of a new entry from the row.
func apply(b *store.ShelfBook, row Row) {
	b.AddedAt = row.Added
	b.Rating, b.MediaType = row.Rating, row.MediaType
	setStatus(b, row)
}

func setStatus(b *store.ShelfBook, row Row) {
	var at *time.Time
	if !row.StatusDate.IsZero() {
		at = &row.StatusDate
	}
	b.Status = row.Status
	switch row.Status {
	case model.ShelfFinished:
		b.FinishedAt = at
		store.ClampShelfDates(&b.ShelfEntry)
	case model.ShelfReading:
		b.StartedAt, b.FinishedAt = at, nil
	default:
		b.StartedAt, b.FinishedAt = nil, nil
	}
}

// merge updates an existing entry: the status only from a later date, rating
// and media type only when unset. It reports whether b changed.
func merge(b *store.ShelfBook, row Row) bool {
	changed := false
	var current time.Time
	switch {
	case b.Status == model.ShelfWant:
		current = b.AddedAt
	case b.Status == model.ShelfReading && b.StartedAt != nil:
		current = *b.StartedAt
	case b.Status == model.ShelfFinished && b.FinishedAt != nil:
		current = *b.FinishedAt
	}
	if row.StatusDate.After(current) {
		setStatus(b, row)
		changed = true
	}
	if b.Rating == 0 && row.Rating != 0 {
		b.Rating, changed = row.Rating, true
	}
	if b.MediaType == "" && row.MediaType != "" {
		b.MediaType, changed = row.MediaType, true
	}
	return changed
}
