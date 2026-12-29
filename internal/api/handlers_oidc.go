package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/config"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/oidc"
	"github.com/notnedm/bookarr/internal/store"
)

// oidcCookie binds a login to the browser that started it, so nobody can be
// signed in to someone else's account by following a prepared callback link.
const oidcCookie = "bookarr_oidc"

// Messages shown on the login page.
const (
	oidcFailed     = "Single sign-on failed"
	oidcExpired    = "Sign-in expired, please try again"
	oidcDenied     = "Sign-in was cancelled or denied"
	oidcNotAllowed = "Your account is not allowed to sign in"
	oidcNoAccount  = "No Bookarr account for this user"
)

var (
	errOIDCNotAllowed = errors.New(oidcNotAllowed)
	errOIDCNoAccount  = errors.New(oidcNoAccount)
)

type oidcHandlers struct {
	s        *Server
	provider *oidc.Provider
	states   oidc.StateStore
	mu       sync.Mutex // keeps concurrent callbacks from creating one account twice
}

func (s *Server) registerOIDCRoutes(mux *http.ServeMux) {
	h := &oidcHandlers{s: s, provider: oidc.New(s.Config.OIDC, cmp.Or(s.HTTPClient, http.DefaultClient))}
	mux.HandleFunc("GET /api/v1/auth/oidc/login", s.requireMethod(config.MethodOIDC, h.login))
	mux.HandleFunc("GET /api/v1/auth/oidc/callback", s.requireMethod(config.MethodOIDC, h.callback))
}

func (h *oidcHandlers) login(w http.ResponseWriter, r *http.Request) {
	redirectURL, err := h.redirectURL(r)
	if err != nil {
		h.reject(w, r, oidcFailed, err)
		return
	}
	state, binding := rand.Text(), rand.Text()
	login := oidc.Login{
		Nonce:       rand.Text(),
		Verifier:    rand.Text() + rand.Text(), // PKCE wants at least 43 characters
		Next:        safeNext(r.URL.Query().Get("next")),
		RedirectURL: redirectURL,
	}
	challenge := sha256.Sum256([]byte(login.Verifier))
	target, err := h.provider.AuthURL(r.Context(), state, login.Nonce,
		base64.RawURLEncoding.EncodeToString(challenge[:]), redirectURL)
	if err != nil {
		h.reject(w, r, oidcFailed, err)
		return
	}
	h.states.Put(state, binding, login)
	setOIDCCookie(w, r, binding)
	http.Redirect(w, r, target, http.StatusFound)
}

func (h *oidcHandlers) callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	var binding string
	if c, err := r.Cookie(oidcCookie); err == nil {
		binding = c.Value
	}
	setOIDCCookie(w, r, "")
	login, ok := h.states.Take(q.Get("state"), binding)
	if !ok {
		h.reject(w, r, oidcExpired, errors.New("unknown state or cookie mismatch"))
		return
	}
	if q.Has("error") {
		h.reject(w, r, oidcDenied, errors.New("the provider returned an error"))
		return
	}
	code := q.Get("code")
	if code == "" {
		h.reject(w, r, oidcFailed, errors.New("callback without code"))
		return
	}
	claims, err := h.provider.Exchange(ctx, code, login.Verifier, login.Nonce, login.RedirectURL)
	if err != nil {
		h.reject(w, r, oidcFailed, err)
		return
	}
	user, err := h.user(ctx, claims)
	switch {
	case errors.Is(err, errOIDCNotAllowed):
		h.reject(w, r, oidcNotAllowed, err)
		return
	case errors.Is(err, errOIDCNoAccount):
		h.reject(w, r, oidcNoAccount, err)
		return
	case err != nil:
		h.reject(w, r, oidcFailed, err)
		return
	}
	token, expires, err := auth.NewSession(ctx, h.s.Store, user.ID)
	if err != nil {
		h.reject(w, r, oidcFailed, err)
		return
	}
	auth.SetCookie(w, r, token, expires)
	http.Redirect(w, r, h.s.Config.URLBase+login.Next, http.StatusFound)
}

// user maps a verified identity to a Bookarr account: by subject, then by
// verified email when linking is on, else a new account when allowed. The first
// account of all, the owner, is created even when auto-creation is off.
func (h *oidcHandlers) user(ctx context.Context, c *oidc.Claims) (*store.User, error) {
	cfg := h.s.Config.OIDC
	member := func(groups []string) bool {
		return slices.ContainsFunc(c.Groups, func(g string) bool { return slices.Contains(groups, g) })
	}
	if len(cfg.AllowedGroups) > 0 && !member(cfg.AllowedGroups) {
		return nil, errOIDCNotAllowed
	}
	var admin model.Permission
	if member(cfg.AdminGroups) {
		admin = model.PermAdmin
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	subject := c.Issuer + "|" + c.Subject
	u, err := h.s.Store.GetUserByOIDCSubject(ctx, subject)
	if errors.Is(err, store.ErrNotFound) && cfg.LinkByEmail && c.EmailVerified && c.Email != "" {
		u, err = h.s.Store.GetUserByEmail(ctx, c.Email)
	}
	switch {
	case err == nil:
		u.OIDCSubject = subject
		u.Permissions |= admin
		// Linked Plex and local accounts keep their own profile: a local
		// username is what its owner signs in with.
		if u.AuthProvider == store.ProviderOIDC {
			u.Username = cmp.Or(c.PreferredUsername, c.Name, c.Email, u.Username)
			u.Email = cmp.Or(c.Email, u.Email)
			u.Avatar = cmp.Or(c.Picture, u.Avatar)
		}
		return u, h.s.Store.UpdateUser(ctx, u)
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	general, err := h.s.Store.General(ctx)
	if err != nil {
		return nil, err
	}
	u = &store.User{
		AuthProvider: store.ProviderOIDC,
		OIDCSubject:  subject,
		Username:     cmp.Or(c.PreferredUsername, c.Name, c.Email, c.Subject),
		Email:        c.Email,
		Avatar:       c.Picture,
		Permissions:  general.DefaultPermissions | admin,
	}
	if cfg.AutoCreateUsers {
		return u, h.s.createUserFirstIsOwner(ctx, u)
	}
	err = h.s.Store.CreateFirstUser(ctx, u)
	if errors.Is(err, store.ErrConflict) {
		err = errOIDCNoAccount
	}
	return u, err
}

// reject logs why a sign-in failed and returns the browser to the login page
// with a message that reveals nothing about the cause beyond msg.
func (h *oidcHandlers) reject(w http.ResponseWriter, r *http.Request, msg string, err error) {
	h.s.Logger.Warn("OIDC sign-in failed", "error", err)
	http.Redirect(w, r, h.s.Config.URLBase+"/login?error="+url.QueryEscape(msg), http.StatusFound)
}

// redirectURL is the callback URL registered with the provider: configured, or
// built on the application URL's origin, or on the one the browser used.
func (h *oidcHandlers) redirectURL(r *http.Request) (string, error) {
	if u := h.s.Config.OIDC.RedirectURL; u != "" {
		return u, nil
	}
	general, err := h.s.Store.General(r.Context())
	if err != nil {
		return "", err
	}
	var origin string
	if u, err := url.Parse(general.ApplicationURL); err == nil && u.Scheme != "" && u.Host != "" {
		origin = u.Scheme + "://" + u.Host
	} else {
		origin = requestOrigin(r)
	}
	return origin + h.s.Config.URLBase + "/api/v1/auth/oidc/callback", nil
}

// requestOrigin is the scheme and host the client used.
func requestOrigin(r *http.Request) string {
	// A chain of proxies appends to these headers; the first is the client's.
	forwarded := func(name string) string {
		v, _, _ := strings.Cut(r.Header.Get(name), ",")
		return strings.TrimSpace(v)
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(forwarded("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + cmp.Or(forwarded("X-Forwarded-Host"), r.Host)
}

// safeNext returns next when it is a path within the app, else "/". Browsers
// read "\" as "/" and drop control characters, so neither may appear.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsRune(next, '\\') ||
		strings.ContainsFunc(next, unicode.IsControl) {
		return "/"
	}
	if _, err := url.Parse(next); err != nil {
		return "/"
	}
	return next
}

// setOIDCCookie stores binding in the browser; "" clears the cookie.
func setOIDCCookie(w http.ResponseWriter, r *http.Request, binding string) {
	c := &http.Cookie{
		Name:     oidcCookie,
		Value:    binding,
		Path:     "/",
		MaxAge:   int(oidc.StateTTL / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode, // the callback is a cross-site navigation
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	}
	if binding == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}
