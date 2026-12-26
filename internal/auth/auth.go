// Package auth implements sessions, API key access and permission middleware.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// SessionCookie is the name of the browser session cookie.
const SessionCookie = "bookarr_session"

const sessionTTL = 30 * 24 * time.Hour

type ctxKey struct{}

// NewSession signs userID in: it creates a session, records the sign-in and
// returns the session's secret token. Only a hash of the token is stored.
func NewSession(ctx context.Context, st *store.Store, userID int64) (token string, expires time.Time, err error) {
	var b [32]byte
	rand.Read(b[:]) // never fails
	token = base64.RawURLEncoding.EncodeToString(b[:])
	expires = time.Now().UTC().Add(sessionTTL).Truncate(time.Second)
	err = st.CreateSession(ctx, store.Session{TokenHash: hashToken(token), UserID: userID, ExpiresAt: expires})
	if err != nil {
		return "", time.Time{}, err
	}
	// The session stands even if recording the sign-in fails.
	if err := st.TouchLogin(ctx, userID); err != nil {
		slog.WarnContext(ctx, "auth: recording sign-in", "user", userID, "error", err)
	}
	return token, expires, nil
}

// DeleteSession invalidates the session identified by token.
func DeleteSession(ctx context.Context, st *store.Store, token string) error {
	return st.DeleteSession(ctx, hashToken(token))
}

// PurgeExpired removes expired sessions.
func PurgeExpired(ctx context.Context, st *store.Store) error {
	return st.DeleteExpiredSessions(ctx)
}

// IsSystem reports whether u is the principal the API key acts as before an
// owner exists. It has no users row, so its ID must never be stored as a
// reference to one.
func IsSystem(u *store.User) bool { return u.ID == 0 }

// Middleware resolves the X-Api-Key header, ?apikey= parameter or session
// cookie into the request's user. The API key acts as the owner, or as a
// system administrator while there is none. Requests without valid credentials
// pass through anonymously. Session requests record the user's last activity.
func Middleware(st *store.Store) func(http.Handler) http.Handler {
	var seen seenThrottle
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u, session, err := resolve(r, st)
			if err != nil {
				slog.ErrorContext(r.Context(), "auth: resolving user", "error", err)
				writeError(w, http.StatusInternalServerError, "internal server error")
				return
			}
			if u != nil {
				if session && seen.allow(u.ID, time.Now()) {
					touchSeen(r.Context(), st, u.ID)
				}
				r = r.WithContext(WithUser(r.Context(), u))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// resolve returns a nil user for anonymous requests; session reports that the
// user came from a session cookie rather than the API key.
func resolve(r *http.Request, st *store.Store) (u *store.User, session bool, err error) {
	ctx := r.Context()
	key := r.Header.Get("X-Api-Key")
	if key == "" && strings.Contains(r.URL.RawQuery, "apikey=") {
		key = r.URL.Query().Get("apikey")
	}
	if key != "" {
		want, err := st.APIKey(ctx)
		if err != nil {
			return nil, false, err
		}
		if want != "" && subtle.ConstantTimeCompare([]byte(key), []byte(want)) == 1 {
			u, err := st.Owner(ctx)
			if errors.Is(err, store.ErrNotFound) {
				return &store.User{Username: "api", AuthProvider: store.ProviderLocal, Permissions: model.PermAdmin}, false, nil
			}
			return u, false, err
		}
	}
	if c, err := r.Cookie(SessionCookie); err == nil && c.Value != "" {
		u, err = found(st.SessionUser(ctx, hashToken(c.Value)))
		return u, u != nil && err == nil, err
	}
	return nil, false, nil
}

func found(u *store.User, err error) (*store.User, error) {
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return u, err
}

// WithUser returns a context carrying u as the authenticated user.
func WithUser(ctx context.Context, u *store.User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

// UserFrom returns the authenticated user, if any.
func UserFrom(ctx context.Context) (*store.User, bool) {
	u, ok := ctx.Value(ctxKey{}).(*store.User)
	return u, ok
}

// RequireUser rejects anonymous requests with 401.
func RequireUser(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := UserFrom(r.Context()); !ok {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		h(w, r)
	}
}

// Require rejects anonymous requests with 401 and users lacking perm with 403.
func Require(perm model.Permission, h http.HandlerFunc) http.HandlerFunc {
	return RequireUser(func(w http.ResponseWriter, r *http.Request) {
		if u, _ := UserFrom(r.Context()); !u.Permissions.Has(perm) {
			writeError(w, http.StatusForbidden, "permission denied")
			return
		}
		h(w, r)
	})
}

// SetCookie sets the session cookie.
func SetCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, cookie(r, token, expires))
}

// ClearCookie removes the session cookie.
func ClearCookie(w http.ResponseWriter, r *http.Request) {
	c := cookie(r, "", time.Unix(0, 0))
	c.MaxAge = -1
	http.SetCookie(w, c)
}

func cookie(r *http.Request, value string, expires time.Time) *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookie,
		Value:    value,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	}
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
