// Package store holds the typed repositories over the Bookarr schema. It is
// the only package that writes SQL.
//
// Lookups of a single row, and updates or deletes addressed by id, return
// ErrNotFound when no row matches.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrNotFound is returned when the addressed row does not exist.
var ErrNotFound = errors.New("store: not found")

// Store is the repository set over one database.
type Store struct {
	DB *sql.DB

	// Set once at startup, see SetEnv and SetEnvAPIKey.
	env       map[string][]envField
	envAPIKey string
}

// New returns a Store over db.
func New(db *sql.DB) *Store { return &Store{DB: db} }

type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type scanner interface{ Scan(dest ...any) error }

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func queryAll[T any](ctx context.Context, q querier, scan func(scanner, *T) error, query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func queryOne[T any](ctx context.Context, q querier, scan func(scanner, *T) error, query string, args ...any) (*T, error) {
	var v T
	if err := scan(q.QueryRowContext(ctx, query, args...), &v); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &v, nil
}

// exec1 runs a statement that must affect at least one row.
func exec1(ctx context.Context, q querier, query string, args ...any) error {
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func insert(ctx context.Context, q querier, query string, args ...any) (int64, error) {
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// now is the current time at the precision the database stores.
func now() time.Time { return time.Now().UTC().Truncate(time.Second) }

// stamp fills a zero creation time.
func stamp(t *time.Time) {
	if t.IsZero() {
		*t = now()
	}
}

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func formatTimePtr(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return formatTime(*t)
}

// timeCol scans an RFC 3339 TEXT column into a time.Time.
type timeCol struct{ t *time.Time }

func (c timeCol) Scan(v any) error {
	s, ok := v.(string)
	if !ok {
		return fmt.Errorf("store: time column has type %T", v)
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return err
	}
	*c.t = t
	return nil
}

// nullTimeCol scans a nullable RFC 3339 TEXT column into a *time.Time.
type nullTimeCol struct{ t **time.Time }

func (c nullTimeCol) Scan(v any) error {
	if v == nil {
		*c.t = nil
		return nil
	}
	var t time.Time
	if err := (timeCol{&t}).Scan(v); err != nil {
		return err
	}
	*c.t = &t
	return nil
}

// jsonCol scans a JSON TEXT column into dst; an empty string leaves dst as is.
type jsonCol struct{ dst any }

func (c jsonCol) Scan(v any) error {
	s, ok := v.(string)
	if !ok {
		return fmt.Errorf("store: JSON column has type %T", v)
	}
	if s == "" {
		return nil
	}
	return json.Unmarshal([]byte(s), c.dst)
}

// jsonList encodes a slice column, storing nil as "[]".
func jsonList[T any](v []T) (string, error) {
	if len(v) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal(v)
	return string(b), err
}

// idList encodes ids for use with "IN (SELECT value FROM json_each(?))", which
// takes any number of values through a single bind parameter.
func idList[T int64 | string](ids []T) (string, error) { return jsonList(ids) }

// nullID maps the zero id to NULL for nullable foreign keys.
func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}
