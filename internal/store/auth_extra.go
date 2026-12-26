package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/notnedm/bookarr/internal/model"
)

// ErrConflict means a row was not created because it clashes with another.
var ErrConflict = errors.New("store: conflict")

// insertUserWhere inserts u if cond holds, in one statement so that concurrent
// callers cannot both pass it. permissions is an SQL expression.
func (s *Store) insertUserWhere(ctx context.Context, u *User, permissions string, permArgs []any, cond string, condArgs ...any) error {
	stamp(&u.CreatedAt)
	u.UpdatedAt = u.CreatedAt
	u.AuthProvider = u.provider()
	args := []any{u.AuthProvider, nullID(u.PlexID), nullString(u.OIDCSubject), u.PasswordHash, u.Username, u.Email, u.Avatar, u.PlexToken}
	args = append(args, permArgs...)
	args = append(args, formatTime(u.CreatedAt), formatTime(u.UpdatedAt))
	args = append(args, condArgs...)
	err := s.DB.QueryRowContext(ctx, `INSERT INTO users(auth_provider, plex_id, oidc_subject, password_hash, username, email, avatar,
			plex_token, permissions, created_at, updated_at)
		SELECT ?,?,?,?,?,?,?,?,`+permissions+`,?,? WHERE `+cond+` RETURNING id, permissions`, args...).Scan(&u.ID, &u.Permissions)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	return err
}

// CreateFirstUser inserts u as the owner with PermAdmin, or returns ErrConflict
// when any user exists.
func (s *Store) CreateFirstUser(ctx context.Context, u *User) error {
	return s.insertUserWhere(ctx, u, "?", []any{model.PermAdmin}, "NOT EXISTS(SELECT 1 FROM users)")
}

// firstIsOwner is the permissions expression giving the first user PermAdmin;
// its arguments are the permissions of a later user and PermAdmin.
const firstIsOwner = "CASE WHEN EXISTS(SELECT 1 FROM users) THEN ? ELSE ? END"

// CreateUserFirstIsOwner inserts u, giving it PermAdmin when it is the first
// user and u.Permissions otherwise.
func (s *Store) CreateUserFirstIsOwner(ctx context.Context, u *User) error {
	return s.insertUserWhere(ctx, u, firstIsOwner, []any{u.Permissions, model.PermAdmin}, "TRUE")
}

// CreateLocalUser is CreateUserFirstIsOwner for the local user u, returning
// ErrConflict when the username (case-insensitive) is taken.
func (s *Store) CreateLocalUser(ctx context.Context, u *User) error {
	u.AuthProvider = ProviderLocal
	return s.insertUserWhere(ctx, u, firstIsOwner, []any{u.Permissions, model.PermAdmin},
		"NOT EXISTS(SELECT 1 FROM users WHERE auth_provider = 'local' AND lower(username) = lower(?))", u.Username)
}

// SetPasswordHash replaces a user's password hash and nothing else.
func (s *Store) SetPasswordHash(ctx context.Context, id int64, hash string) error {
	return exec1(ctx, s.DB, `UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, hash, formatTime(now()), id)
}

// DeleteUserSessions removes a user's sessions except the one with exceptHash
// ("" removes all).
func (s *Store) DeleteUserSessions(ctx context.Context, userID int64, exceptHash string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash != ?`, userID, exceptHash)
	return err
}
