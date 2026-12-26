package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ListeningProgress is a row of listening_progress: one user's place in one
// audiobook.
type ListeningProgress struct {
	UserID    int64
	MediaID   int64
	Position  float64 // seconds from the start of the book
	Finished  bool
	UpdatedAt time.Time // when the position was reached; zero = now
}

const listeningCols = `l.user_id, l.media_id, l.position_seconds, l.finished, l.updated_at`

func listeningDest(p *ListeningProgress) []any {
	return []any{&p.UserID, &p.MediaID, &p.Position, &p.Finished, timeCol{&p.UpdatedAt}}
}

func scanListening(r scanner, p *ListeningProgress) error { return r.Scan(listeningDest(p)...) }

// SaveListeningProgress stores p unless a newer position is already stored, so
// that a late offline write cannot rewind the listener. p is set to what is
// stored afterwards.
func (s *Store) SaveListeningProgress(ctx context.Context, p *ListeningProgress) error {
	stamp(&p.UpdatedAt)
	err := s.DB.QueryRowContext(ctx, `INSERT INTO listening_progress(user_id, media_id, position_seconds, finished, updated_at)
		VALUES(?,?,?,?,?)
		ON CONFLICT(user_id, media_id) DO UPDATE SET position_seconds=excluded.position_seconds,
			finished=excluded.finished, updated_at=excluded.updated_at
			WHERE excluded.updated_at >= listening_progress.updated_at
		RETURNING updated_at`,
		p.UserID, p.MediaID, p.Position, p.Finished, formatTime(p.UpdatedAt)).Scan(timeCol{&p.UpdatedAt})
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	stored, err := s.GetListeningProgress(ctx, p.UserID, p.MediaID)
	if err != nil {
		return err
	}
	*p = *stored
	return nil
}

// GetListeningProgress returns the user's place in a media, or ErrNotFound.
func (s *Store) GetListeningProgress(ctx context.Context, userID, mediaID int64) (*ListeningProgress, error) {
	return queryOne(ctx, s.DB, scanListening,
		`SELECT `+listeningCols+` FROM listening_progress l WHERE l.user_id = ? AND l.media_id = ?`, userID, mediaID)
}

// InProgress is an audiobook a user has started and not finished.
type InProgress struct {
	ListeningProgress
	Book *Book
}

// ListInProgress returns the user's started, unfinished and still available
// audiobooks, most recently listened first.
func (s *Store) ListInProgress(ctx context.Context, userID int64, limit int) ([]InProgress, error) {
	var bookIDs []int64
	out, err := queryAll(ctx, s.DB, func(r scanner, p *InProgress) error {
		var bookID int64
		if err := r.Scan(append(listeningDest(&p.ListeningProgress), &bookID)...); err != nil {
			return err
		}
		bookIDs = append(bookIDs, bookID)
		return nil
	}, `SELECT `+listeningCols+`, m.book_id FROM listening_progress l
		JOIN book_media m ON m.id = l.media_id
		WHERE l.user_id = ? AND l.finished = 0 AND l.position_seconds > 0 AND m.status = 'available'
		ORDER BY l.updated_at DESC, l.media_id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	books, err := s.BooksByIDs(ctx, bookIDs)
	if err != nil {
		return nil, err
	}
	for i := range out {
		// The foreign keys guarantee the book of a listed media exists.
		out[i].Book = books[bookIDs[i]]
	}
	return out, nil
}
