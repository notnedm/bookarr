package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// Scopes of a hidden_books row (ARCHITECTURE §20.5). Users only hide; the
// sensitive marks are admin marks and always apply to everyone.
const (
	ScopeHidden    = "hidden"
	ScopeSensitive = "sensitive"
	ScopeAllowed   = "allowed"
)

// HiddenBook is a row of hidden_books.
type HiddenBook struct {
	ID        int64             `json:"id"`
	UserID    int64             `json:"-"` // 0 = everyone
	Scope     string            `json:"scope"`
	ForeignID string            `json:"foreignId"`
	Title     string            `json:"title"`
	Authors   []model.AuthorRef `json:"authors"`
	CoverURL  string            `json:"coverUrl"`
	CreatedAt time.Time         `json:"createdAt"`
}

// HiddenMark is what hidden_books says about one book, for one user.
type HiddenMark struct {
	Mine      bool // hidden by the user
	Everyone  bool // hidden for everyone
	Sensitive bool // marked sensitive by an admin
	Allowed   bool // marked not sensitive by an admin
}

// matchKey names a book independently of the provider record: normalised title
// and first author surname. It is "" when either is missing.
func matchKey(title string, authors []model.AuthorRef) string {
	t := normalizeWords(strings.ReplaceAll(stripBracketSuffix(title), "&", " and "))
	a := surname(authors)
	if t == "" || a == "" {
		return ""
	}
	return t + "|" + a
}

const hiddenCols = `id, COALESCE(user_id, 0), scope, foreign_id, title, authors, cover_url, created_at`

func scanHidden(r scanner, h *HiddenBook) error {
	return r.Scan(&h.ID, &h.UserID, &h.Scope, &h.ForeignID, &h.Title, jsonCol{&h.Authors}, &h.CoverURL, timeCol{&h.CreatedAt})
}

// AddHidden stores h, replacing the entry of the same owner, scope and foreign
// id, and fills h.ID and h.CreatedAt. The sensitive and allowed marks undo each
// other.
func (s *Store) AddHidden(ctx context.Context, h *HiddenBook) error {
	if h.Authors == nil {
		h.Authors = []model.AuthorRef{}
	}
	authors, err := jsonList(h.Authors)
	if err != nil {
		return err
	}
	key := matchKey(h.Title, h.Authors)
	var user any
	if h.UserID != 0 {
		user = h.UserID
	}
	stamp(&h.CreatedAt)
	opposite := map[string]string{ScopeSensitive: ScopeAllowed, ScopeAllowed: ScopeSensitive}[h.Scope]
	return s.tx(ctx, func(tx *sql.Tx) error {
		if opposite != "" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM hidden_books WHERE user_id IS NULL AND scope = ?
				AND (foreign_id = ? OR (match_key != '' AND match_key = ?))`, opposite, h.ForeignID, key); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, `INSERT INTO hidden_books(user_id, scope, foreign_id, match_key, title, authors, cover_url, created_at)
			VALUES(?,?,?,?,?,?,?,?)
			ON CONFLICT(COALESCE(user_id, 0), scope, foreign_id) DO UPDATE SET match_key=excluded.match_key,
				title=excluded.title, authors=excluded.authors, cover_url=excluded.cover_url
			RETURNING id, created_at`,
			user, h.Scope, h.ForeignID, key, h.Title, authors, h.CoverURL, formatTime(h.CreatedAt)).Scan(&h.ID, timeCol{&h.CreatedAt})
	})
}

// ListHidden returns the entries of userID (0 = everyone), newest first. With a
// foreignID only the entries covering that book are returned, including those
// made under another provider's record of it.
func (s *Store) ListHidden(ctx context.Context, userID int64, foreignID, title string, authors []model.AuthorRef) ([]HiddenBook, error) {
	query, args := `SELECT `+hiddenCols+` FROM hidden_books WHERE COALESCE(user_id, 0) = ?`, []any{userID}
	if foreignID != "" {
		key := matchKey(title, authors)
		query += ` AND (foreign_id = ? OR (match_key != '' AND match_key = ?))`
		args = append(args, foreignID, key)
	}
	return queryAll(ctx, s.DB, scanHidden, query+` ORDER BY created_at DESC, id DESC`, args...)
}

// GetHidden returns one entry, or ErrNotFound.
func (s *Store) GetHidden(ctx context.Context, id int64) (*HiddenBook, error) {
	return queryOne(ctx, s.DB, scanHidden, `SELECT `+hiddenCols+` FROM hidden_books WHERE id = ?`, id)
}

// DeleteHidden removes one entry, or returns ErrNotFound.
func (s *Store) DeleteHidden(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM hidden_books WHERE id = ?`, id)
}

// HiddenMarks returns, in the order of books, what userID's entries and the
// everyone entries say about each. It runs one query.
func (s *Store) HiddenMarks(ctx context.Context, userID int64, books []model.BookDTO) ([]HiddenMark, error) {
	marks := make([]HiddenMark, len(books))
	if len(books) == 0 {
		return marks, nil
	}
	ids := make([]string, len(books))
	keys := make([]string, len(books))
	for i := range books {
		ids[i] = books[i].ForeignID
		keys[i] = matchKey(books[i].Title, books[i].Authors)
	}
	idList, err := jsonList(ids)
	if err != nil {
		return nil, err
	}
	// An empty key matches nothing.
	keyList, err := jsonList(slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return k == "" }))
	if err != nil {
		return nil, err
	}
	type row struct {
		userID                int64
		scope, foreignID, key string
	}
	rows, err := queryAll(ctx, s.DB, func(r scanner, v *row) error {
		return r.Scan(&v.userID, &v.scope, &v.foreignID, &v.key)
	}, `SELECT COALESCE(user_id, 0), scope, foreign_id, match_key FROM hidden_books
		WHERE (user_id IS NULL OR user_id = ?)
		AND (foreign_id IN (SELECT value FROM json_each(?)) OR match_key IN (SELECT value FROM json_each(?)))`,
		userID, idList, keyList)
	if err != nil {
		return nil, err
	}
	for _, v := range rows {
		for i := range marks {
			if v.foreignID != ids[i] && (v.key == "" || v.key != keys[i]) {
				continue
			}
			switch {
			case v.scope == ScopeSensitive:
				marks[i].Sensitive = true
			case v.scope == ScopeAllowed:
				marks[i].Allowed = true
			case v.userID == 0:
				marks[i].Everyone = true
			default:
				marks[i].Mine = true
			}
		}
	}
	return marks, nil
}
