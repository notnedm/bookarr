package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// HistoryEvent is a row of history.
type HistoryEvent struct {
	ID          int64
	BookID      int64
	MediaID     int64
	MediaType   model.MediaType
	Event       string
	SourceTitle string
	Data        map[string]any
	UserID      int64
	CreatedAt   time.Time
}

// HistoryFilter selects history events; zero values do not filter.
type HistoryFilter struct {
	Event  string
	BookID int64
	Limit  int // <= 0 = no limit
	Offset int
}

const historyCols = `id, book_id, media_id, media_type, event, source_title, data, user_id, created_at`

func scanHistory(r scanner, h *HistoryEvent) error {
	return r.Scan(&h.ID, &h.BookID, &h.MediaID, &h.MediaType, &h.Event, &h.SourceTitle, jsonCol{&h.Data},
		&h.UserID, timeCol{&h.CreatedAt})
}

// AddHistory inserts h and sets its ID.
func (s *Store) AddHistory(ctx context.Context, h *HistoryEvent) error {
	data := []byte("{}")
	if len(h.Data) > 0 {
		var err error
		if data, err = json.Marshal(h.Data); err != nil {
			return err
		}
	}
	stamp(&h.CreatedAt)
	id, err := insert(ctx, s.DB, `INSERT INTO history(book_id, media_id, media_type, event, source_title, data, user_id, created_at)
		VALUES(?,?,?,?,?,?,?,?)`,
		h.BookID, h.MediaID, h.MediaType, h.Event, h.SourceTitle, string(data), h.UserID, formatTime(h.CreatedAt))
	h.ID = id
	return err
}

// ListHistory returns one page of events, newest first, and the total match
// count.
func (s *Store) ListHistory(ctx context.Context, f HistoryFilter) ([]HistoryEvent, int, error) {
	where := "1"
	var args []any
	if f.Event != "" {
		where += " AND event = ?"
		args = append(args, f.Event)
	}
	if f.BookID != 0 {
		where += " AND book_id = ?"
		args = append(args, f.BookID)
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM history WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = -1
	}
	rows, err := queryAll(ctx, s.DB, scanHistory,
		`SELECT `+historyCols+` FROM history WHERE `+where+` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`,
		append(args, limit, f.Offset)...)
	return rows, total, err
}
