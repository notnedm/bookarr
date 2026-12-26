package store

import (
	"context"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// Auth providers of a user (users.auth_provider).
const (
	ProviderPlex  = "plex"
	ProviderLocal = "local"
	ProviderOIDC  = "oidc"
)

// User is a row of users.
type User struct {
	ID           int64
	AuthProvider string // ProviderPlex | ProviderLocal | ProviderOIDC
	PlexID       int64  // 0 = none (stored NULL)
	OIDCSubject  string // "<issuer>|<sub>"; "" = none (stored NULL)
	PasswordHash string // local users only
	Username     string
	Email        string
	Avatar       string
	PlexToken    string
	Permissions  model.Permission
	CreatedAt    time.Time
	UpdatedAt    time.Time
	LastLoginAt  *time.Time // nil = never
	LastSeenAt   *time.Time // nil = never
}

// UserWithCount is a user and the number of requests they have made.
type UserWithCount struct {
	User
	RequestCount int
}

const userCols = `u.id, u.auth_provider, COALESCE(u.plex_id, 0), COALESCE(u.oidc_subject, ''), u.password_hash,
	u.username, u.email, u.avatar, u.plex_token, u.permissions, u.created_at, u.updated_at,
	u.last_login_at, u.last_seen_at`

func userDest(u *User) []any {
	return []any{&u.ID, &u.AuthProvider, &u.PlexID, &u.OIDCSubject, &u.PasswordHash, &u.Username, &u.Email, &u.Avatar,
		&u.PlexToken, &u.Permissions, timeCol{&u.CreatedAt}, timeCol{&u.UpdatedAt},
		nullTimeCol{&u.LastLoginAt}, nullTimeCol{&u.LastSeenAt}}
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (u *User) provider() string {
	if u.AuthProvider == "" {
		return ProviderPlex
	}
	return u.AuthProvider
}

func scanUser(r scanner, u *User) error { return r.Scan(userDest(u)...) }

// CreateUser inserts u and sets its ID and timestamps.
func (s *Store) CreateUser(ctx context.Context, u *User) error {
	stamp(&u.CreatedAt)
	u.UpdatedAt = u.CreatedAt
	u.AuthProvider = u.provider()
	id, err := insert(ctx, s.DB, `INSERT INTO users(auth_provider, plex_id, oidc_subject, password_hash, username, email, avatar,
			plex_token, permissions, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		u.AuthProvider, nullID(u.PlexID), nullString(u.OIDCSubject), u.PasswordHash, u.Username, u.Email, u.Avatar,
		u.PlexToken, u.Permissions, formatTime(u.CreatedAt), formatTime(u.UpdatedAt))
	u.ID = id
	return err
}

// GetLocalUser returns the local user with username (case-insensitive).
func (s *Store) GetLocalUser(ctx context.Context, username string) (*User, error) {
	return queryOne(ctx, s.DB, scanUser,
		`SELECT `+userCols+` FROM users u WHERE u.auth_provider = 'local' AND lower(u.username) = lower(?)`, username)
}

// GetUserByOIDCSubject returns the user linked to an OIDC "<issuer>|<sub>".
func (s *Store) GetUserByOIDCSubject(ctx context.Context, subject string) (*User, error) {
	return queryOne(ctx, s.DB, scanUser, `SELECT `+userCols+` FROM users u WHERE u.oidc_subject = ?`, subject)
}

// GetUserByEmail returns the oldest user with email (case-insensitive).
func (s *Store) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	return queryOne(ctx, s.DB, scanUser,
		`SELECT `+userCols+` FROM users u WHERE email != '' AND lower(u.email) = lower(?) ORDER BY u.id LIMIT 1`, email)
}

// GetUser returns the user with id.
func (s *Store) GetUser(ctx context.Context, id int64) (*User, error) {
	return queryOne(ctx, s.DB, scanUser, `SELECT `+userCols+` FROM users u WHERE u.id = ?`, id)
}

// GetUserByPlexID returns the user linked to a Plex account.
func (s *Store) GetUserByPlexID(ctx context.Context, plexID int64) (*User, error) {
	return queryOne(ctx, s.DB, scanUser, `SELECT `+userCols+` FROM users u WHERE u.plex_id = ?`, plexID)
}

// Owner returns the owner: the lowest-id user holding PermAdmin.
func (s *Store) Owner(ctx context.Context) (*User, error) {
	return queryOne(ctx, s.DB, scanUser,
		`SELECT `+userCols+` FROM users u WHERE u.permissions & ? != 0 ORDER BY u.id LIMIT 1`, model.PermAdmin)
}

// UsersByIDs returns the existing users among ids, keyed by id.
func (s *Store) UsersByIDs(ctx context.Context, ids []int64) (map[int64]User, error) {
	out := make(map[int64]User, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	list, err := idList(ids)
	if err != nil {
		return nil, err
	}
	users, err := queryAll(ctx, s.DB, scanUser,
		`SELECT `+userCols+` FROM users u WHERE u.id IN (SELECT value FROM json_each(?))`, list)
	for _, u := range users {
		out[u.ID] = u
	}
	return out, err
}

// ListUsers returns every user with their request count, oldest first.
func (s *Store) ListUsers(ctx context.Context) ([]UserWithCount, error) {
	return queryAll(ctx, s.DB, func(r scanner, u *UserWithCount) error {
		return r.Scan(append(userDest(&u.User), &u.RequestCount)...)
	}, `SELECT `+userCols+`, (SELECT COUNT(*) FROM requests q WHERE q.requested_by = u.id)
		FROM users u ORDER BY u.id`)
}

// CountUsers returns the number of users.
func (s *Store) CountUsers(ctx context.Context) (n int, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// UpdateUser writes every mutable column of u.
func (s *Store) UpdateUser(ctx context.Context, u *User) error {
	u.UpdatedAt = now()
	u.AuthProvider = u.provider()
	return exec1(ctx, s.DB, `UPDATE users SET auth_provider=?, plex_id=?, oidc_subject=?, password_hash=?, username=?, email=?,
			avatar=?, plex_token=?, permissions=?, updated_at=? WHERE id=?`,
		u.AuthProvider, nullID(u.PlexID), nullString(u.OIDCSubject), u.PasswordHash, u.Username, u.Email, u.Avatar,
		u.PlexToken, u.Permissions, formatTime(u.UpdatedAt), u.ID)
}

// TouchLogin records a successful sign-in, which also counts as activity.
func (s *Store) TouchLogin(ctx context.Context, userID int64) error {
	at := formatTime(now())
	return exec1(ctx, s.DB, `UPDATE users SET last_login_at=?, last_seen_at=? WHERE id=?`, at, at, userID)
}

// TouchSeen records an authenticated request of the user.
func (s *Store) TouchSeen(ctx context.Context, userID int64) error {
	return exec1(ctx, s.DB, `UPDATE users SET last_seen_at=? WHERE id=?`, formatTime(now()), userID)
}

// DeleteUser removes a user along with their sessions and requests.
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM users WHERE id = ?`, id)
}
