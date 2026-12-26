package api

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/config"
	"github.com/notnedm/bookarr/internal/plex"
	"github.com/notnedm/bookarr/internal/store"
)

// loginMu keeps concurrent PIN checks from creating the same account (or two
// owners).
var loginMu sync.Mutex

var errAccessDenied = errors.New("Access denied: your Plex account doesn't have access to this server")

const (
	maxUsernameLength = 100
	badLogin          = "Invalid username or password"
)

// dummyHash is checked for unknown users so they take as long as wrong
// passwords do. No password matches it.
const dummyHash = "pbkdf2-sha256$600000$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func (s *Server) registerAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/auth/plex/pin", s.requireMethod(config.MethodPlex, s.handleCreatePin))
	mux.HandleFunc("POST /api/v1/auth/plex/pin/{id}/check", s.requireMethod(config.MethodPlex, s.handleCheckPin))
	mux.HandleFunc("POST /api/v1/auth/setup", s.handleSetup)
	mux.HandleFunc("POST /api/v1/auth/local", s.requireMethod(config.MethodLocal, s.handleLocalLogin))
	mux.HandleFunc("POST /api/v1/auth/me/password", s.requireMethod(config.MethodLocal, auth.RequireUser(requireAccount(s.handleChangePassword))))
	mux.HandleFunc("POST /api/v1/auth/logout", auth.RequireUser(s.handleLogout))
	mux.HandleFunc("GET /api/v1/auth/me", auth.RequireUser(requireAccount(func(w http.ResponseWriter, r *http.Request) {
		s.writeUser(w, r, *currentUser(r))
	})))
}

func (s *Server) handleCreatePin(w http.ResponseWriter, r *http.Request) {
	pin, err := s.Plex.CreatePin(r.Context())
	if err != nil {
		s.failUpstream(w, r, "Plex sign-in failed", err)
		return
	}
	setPinCookie(w, r, s.pins.add(pin.ID))
	writeJSON(w, http.StatusOK, struct {
		ID      int64  `json:"id"`
		Code    string `json:"code"`
		AuthURL string `json:"authUrl"`
	}{pin.ID, pin.Code, s.Plex.AuthURL(pin, "")})
}

func (s *Server) handleCheckPin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if c, err := r.Cookie(pinCookie); err != nil || !s.pins.matches(id, c.Value) {
		writeError(w, http.StatusForbidden, "this sign-in was not started in this browser or has expired; try again")
		return
	}
	token, err := s.Plex.CheckPin(ctx, id)
	if err != nil {
		s.failUpstream(w, r, "Plex sign-in failed", err)
		return
	}
	if token == "" {
		writeJSON(w, http.StatusAccepted, map[string]bool{"pending": true})
		return
	}
	account, err := s.Plex.User(ctx, token)
	if err != nil {
		s.failUpstream(w, r, "Plex sign-in failed", err)
		return
	}
	user, err := s.plexLogin(ctx, account, token)
	var upstream *plexAccessError
	switch {
	case errors.Is(err, errAccessDenied):
		writeError(w, http.StatusForbidden, err.Error())
		return
	case errors.As(err, &upstream):
		s.failUpstream(w, r, "Checking Plex server access failed", upstream.err)
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	session, expires, err := auth.NewSession(ctx, s.Store, user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.pins.remove(id)
	setPinCookie(w, r, "")
	auth.SetCookie(w, r, session, expires)
	s.writeUser(w, r, *user)
}

// requireMethod answers 404 while the login method is disabled.
func (s *Server) requireMethod(method string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.Config.MethodEnabled(method) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		h(w, r)
	}
}

// createUserFirstIsOwner inserts u, atomically giving it PermAdmin when no user
// exists yet; otherwise u.Permissions is kept.
func (s *Server) createUserFirstIsOwner(ctx context.Context, u *store.User) error {
	return s.Store.CreateUserFirstIsOwner(ctx, u)
}

// startSession signs u in and writes its DTO.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u store.User) {
	token, expires, err := auth.NewSession(r.Context(), s.Store, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	auth.SetCookie(w, r, token, expires)
	s.writeUser(w, r, u)
}

// newLocalUser validates the fields of a new local account and hashes its
// password, answering the request when it cannot.
func (s *Server) newLocalUser(w http.ResponseWriter, r *http.Request, username, email, password string) (*store.User, bool) {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > maxUsernameLength {
		writeError(w, http.StatusBadRequest, "a username of at most 100 bytes is required")
		return nil, false
	}
	hash, ok := s.hashPassword(w, r, password)
	if !ok {
		return nil, false
	}
	return &store.User{AuthProvider: store.ProviderLocal, Username: username, Email: strings.TrimSpace(email), PasswordHash: hash}, true
}

// hashPassword validates and hashes a new password, answering the request when
// it cannot.
func (s *Server) hashPassword(w http.ResponseWriter, r *http.Request, password string) (string, bool) {
	if err := auth.ValidatePassword(password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return "", false
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		s.fail(w, r, err)
		return "", false
	}
	return hash, true
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	const done = "setup has already been completed"
	// Onboarding belongs to the local default flow; with Plex or OIDC first, the
	// first successful sign-in becomes the owner.
	if !s.Config.MethodEnabled(config.MethodLocal) || s.Config.Auth.Method != config.MethodLocal {
		writeError(w, http.StatusForbidden, "setup is not available")
		return
	}
	users, err := s.Store.CountUsers(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if users > 0 {
		writeError(w, http.StatusConflict, done)
		return
	}
	var body struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !readBody(w, r, &body) {
		return
	}
	u, ok := s.newLocalUser(w, r, body.Username, body.Email, body.Password)
	if !ok {
		return
	}
	switch err := s.Store.CreateFirstUser(r.Context(), u); {
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, done)
	case err != nil:
		s.fail(w, r, err)
	default:
		s.startSession(w, r, *u)
	}
}

// limitLogin counts a password attempt, answering 429 when there are too many.
func (s *Server) limitLogin(w http.ResponseWriter, username, ip string) bool {
	retry, ok := s.logins.Attempt(username, ip)
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int((retry+time.Second-1)/time.Second)))
		writeError(w, http.StatusTooManyRequests, "too many failed attempts; try again later")
	}
	return ok
}

func (s *Server) handleLocalLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readBody(w, r, &body) {
		return
	}
	username, ip := strings.TrimSpace(body.Username), clientIP(r)
	if !s.limitLogin(w, username, ip) {
		return
	}
	u, err := s.Store.GetLocalUser(r.Context(), username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	hash := dummyHash
	if u != nil {
		hash = u.PasswordHash
	}
	if !auth.CheckPassword(hash, body.Password) || u == nil {
		writeError(w, http.StatusUnauthorized, badLogin)
		return
	}
	s.logins.Reset(username, ip)
	s.startSession(w, r, *u)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !readBody(w, r, &body) {
		return
	}
	u := currentUser(r)
	if u.AuthProvider != store.ProviderLocal {
		writeError(w, http.StatusBadRequest, "only local accounts have a password")
		return
	}
	ip := clientIP(r)
	if !s.limitLogin(w, u.Username, ip) {
		return
	}
	if !auth.CheckPassword(u.PasswordHash, body.CurrentPassword) {
		// Not 401: the session itself is fine.
		writeError(w, http.StatusBadRequest, "the current password is incorrect")
		return
	}
	s.logins.Reset(u.Username, ip)
	hash, ok := s.hashPassword(w, r, body.NewPassword)
	if !ok {
		return
	}
	s.setPassword(w, r, u.ID, hash)
}

// setPassword stores a new password hash and ends the user's sessions, keeping
// the caller's own.
func (s *Server) setPassword(w http.ResponseWriter, r *http.Request, userID int64, hash string) {
	keep := ""
	if c, err := r.Cookie(auth.SessionCookie); err == nil && userID == currentUser(r).ID {
		keep = c.Value
	}
	if err := s.Store.SetPasswordHash(r.Context(), userID, hash); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := auth.DeleteOtherSessions(r.Context(), s.Store, userID, keep); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// clientIP is the peer address. Behind a proxy on a private or loopback address
// it is the hop that proxy appended to X-Forwarded-For; earlier entries are
// client controlled.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if peer = peer.Unmap(); peer.IsPrivate() || peer.IsLoopback() {
		if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
			last := values[len(values)-1]
			if hop, err := netip.ParseAddr(strings.TrimSpace(last[strings.LastIndexByte(last, ',')+1:])); err == nil {
				return hop.Unmap().String()
			}
		}
	}
	return peer.String()
}

// plexAccessError marks a plex.tv failure inside plexLogin.
type plexAccessError struct{ err error }

func (e *plexAccessError) Error() string { return e.err.Error() }

// plexLogin resolves a Plex account to a user, creating it when allowed.
func (s *Server) plexLogin(ctx context.Context, account plex.User, token string) (*store.User, error) {
	loginMu.Lock()
	defer loginMu.Unlock()

	name := cmp.Or(account.Username, account.Title, account.Email)
	u, err := s.Store.GetUserByPlexID(ctx, account.ID)
	if err == nil {
		u.Username, u.Email, u.Avatar, u.PlexToken = name, account.Email, account.Thumb, token
		return u, s.Store.UpdateUser(ctx, u)
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}

	u = &store.User{PlexID: account.ID, Username: name, Email: account.Email, Avatar: account.Thumb, PlexToken: token}
	// The first user needs no server access. Losing that race to another login
	// method falls through to the access checks.
	if err := s.Store.CreateFirstUser(ctx, u); !errors.Is(err, store.ErrConflict) {
		return u, err
	}

	general, err := s.Store.General(ctx)
	if err != nil {
		return nil, err
	}
	settings, err := s.Store.Plex(ctx)
	if err != nil {
		return nil, err
	}
	if !general.NewPlexUserAccess || settings.MachineID == "" {
		return nil, errAccessDenied
	}
	allowed, err := s.Plex.HasServerAccess(ctx, token, settings.MachineID)
	if err != nil {
		return nil, &plexAccessError{err}
	}
	if !allowed {
		return nil, errAccessDenied
	}
	u.Permissions = general.DefaultPermissions
	return u, s.createUserFirstIsOwner(ctx, u)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookie); err == nil && c.Value != "" {
		if err := auth.DeleteSession(r.Context(), s.Store, c.Value); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	auth.ClearCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}
