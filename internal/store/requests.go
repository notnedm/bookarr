package store

import (
	"context"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// Request is a row of requests.
type Request struct {
	ID          int64
	BookID      int64
	MediaType   model.MediaType
	Status      model.RequestStatus
	Note        string
	RequestedBy int64
	ModifiedBy  int64 // 0 = never modified
	Kindle      bool  // ebook: queue a Kindle conversion once imported
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// RequestFilter selects requests; zero values do not filter.
type RequestFilter struct {
	Status      model.RequestStatus
	RequestedBy int64
	BookID      int64
	Limit       int // <= 0 = no limit
	Offset      int
	// NeedsAction selects pending and failed requests, pending first, oldest
	// first; ExcludeNeedsAction selects all the others.
	NeedsAction        bool
	ExcludeNeedsAction bool
}

// RequestCounts is the number of requests per status.
type RequestCounts struct {
	Pending   int `json:"pending"`
	Approved  int `json:"approved"`
	Available int `json:"available"`
	Declined  int `json:"declined"`
	Failed    int `json:"failed"`
	Total     int `json:"total"`
}

const requestCols = `id, book_id, media_type, status, note, requested_by, COALESCE(modified_by,0), kindle, created_at, updated_at`

func scanRequest(r scanner, q *Request) error {
	return r.Scan(&q.ID, &q.BookID, &q.MediaType, &q.Status, &q.Note, &q.RequestedBy, &q.ModifiedBy, &q.Kindle,
		timeCol{&q.CreatedAt}, timeCol{&q.UpdatedAt})
}

// CreateRequest inserts r and sets its ID and timestamps.
func (s *Store) CreateRequest(ctx context.Context, r *Request) error {
	stamp(&r.CreatedAt)
	r.UpdatedAt = r.CreatedAt
	id, err := insert(ctx, s.DB, `INSERT INTO requests(book_id, media_type, status, note, requested_by, modified_by, kindle, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		r.BookID, r.MediaType, r.Status, r.Note, r.RequestedBy, nullID(r.ModifiedBy), r.Kindle,
		formatTime(r.CreatedAt), formatTime(r.UpdatedAt))
	r.ID = id
	return err
}

// GetRequest returns the request with id.
func (s *Store) GetRequest(ctx context.Context, id int64) (*Request, error) {
	return queryOne(ctx, s.DB, scanRequest, `SELECT `+requestCols+` FROM requests WHERE id = ?`, id)
}

// LatestRequest returns the newest request for one media type of a book.
func (s *Store) LatestRequest(ctx context.Context, bookID int64, mt model.MediaType) (*Request, error) {
	return queryOne(ctx, s.DB, scanRequest,
		`SELECT `+requestCols+` FROM requests WHERE book_id = ? AND media_type = ? ORDER BY id DESC LIMIT 1`, bookID, mt)
}

// LatestRequests returns, per book and media type, the newest request.
func (s *Store) LatestRequests(ctx context.Context, bookIDs []int64) (map[int64]map[model.MediaType]Request, error) {
	out := make(map[int64]map[model.MediaType]Request, len(bookIDs))
	if len(bookIDs) == 0 {
		return out, nil
	}
	list, err := idList(bookIDs)
	if err != nil {
		return nil, err
	}
	rows, err := queryAll(ctx, s.DB, scanRequest, `SELECT `+requestCols+` FROM requests WHERE id IN (
		SELECT MAX(id) FROM requests WHERE book_id IN (SELECT value FROM json_each(?)) GROUP BY book_id, media_type)`, list)
	for _, r := range rows {
		if out[r.BookID] == nil {
			out[r.BookID] = make(map[model.MediaType]Request, len(model.MediaTypes))
		}
		out[r.BookID][r.MediaType] = r
	}
	return out, err
}

// ListRequests returns one page of requests, newest first unless f.NeedsAction
// is set, and the total match count.
func (s *Store) ListRequests(ctx context.Context, f RequestFilter) ([]Request, int, error) {
	conds := []string{"1"}
	var args []any
	if f.Status != "" {
		conds = append(conds, "status = ?")
		args = append(args, f.Status)
	}
	if f.RequestedBy != 0 {
		conds = append(conds, "requested_by = ?")
		args = append(args, f.RequestedBy)
	}
	if f.BookID != 0 {
		conds = append(conds, "book_id = ?")
		args = append(args, f.BookID)
	}
	order := "created_at DESC, id DESC"
	if f.NeedsAction {
		conds = append(conds, "status IN ('pending','failed')")
		order = "status = 'failed', created_at, id"
	}
	if f.ExcludeNeedsAction {
		conds = append(conds, "status NOT IN ('pending','failed')")
	}
	where := strings.Join(conds, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM requests WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = -1
	}
	rows, err := queryAll(ctx, s.DB, scanRequest,
		`SELECT `+requestCols+` FROM requests WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
		append(args, limit, f.Offset)...)
	return rows, total, err
}

// CountRequests counts requests by status; requestedBy 0 counts everyone's.
func (s *Store) CountRequests(ctx context.Context, requestedBy int64) (RequestCounts, error) {
	var c RequestCounts
	err := s.DB.QueryRowContext(ctx, `SELECT
		COUNT(*) FILTER (WHERE status = 'pending'),
		COUNT(*) FILTER (WHERE status = 'approved'),
		COUNT(*) FILTER (WHERE status = 'available'),
		COUNT(*) FILTER (WHERE status = 'declined'),
		COUNT(*) FILTER (WHERE status = 'failed'),
		COUNT(*)
		FROM requests WHERE ?1 = 0 OR requested_by = ?1`, requestedBy,
	).Scan(&c.Pending, &c.Approved, &c.Available, &c.Declined, &c.Failed, &c.Total)
	return c, err
}

// UpdateRequest writes status, note and modifier of r.
func (s *Store) UpdateRequest(ctx context.Context, r *Request) error {
	r.UpdatedAt = now()
	return exec1(ctx, s.DB, `UPDATE requests SET status=?, note=?, modified_by=?, updated_at=? WHERE id=?`,
		r.Status, r.Note, nullID(r.ModifiedBy), formatTime(r.UpdatedAt), r.ID)
}

// TransitionRequests moves every request for one media type of a book that is
// in one of the from states to status to.
func (s *Store) TransitionRequests(ctx context.Context, bookID int64, mt model.MediaType, to model.RequestStatus, note string, from ...model.RequestStatus) error {
	list, err := jsonList(from)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE requests SET status=?, note=?, updated_at=?
		WHERE book_id=? AND media_type=? AND status IN (SELECT value FROM json_each(?))`,
		to, note, formatTime(now()), bookID, mt, list)
	return err
}

// DeleteRequest removes a request.
func (s *Store) DeleteRequest(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM requests WHERE id = ?`, id)
}
