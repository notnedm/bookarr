// Package oidc is the OpenID Connect authorization code client behind SSO
// sign-in: discovery, signing keys, token exchange, ID token verification and
// the store of logins in flight.
package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/config"
)

const (
	maxResponseBytes = 1 << 20
	requestTimeout   = 15 * time.Second
	cacheTTL         = time.Hour   // discovery document and signing keys
	refetchInterval  = time.Minute // between key refetches for unknown kids
)

// Claims is the verified identity of a signed-in user.
type Claims struct {
	Issuer            string
	Subject           string
	Email             string
	EmailVerified     bool
	PreferredUsername string
	Name              string
	Picture           string
	Groups            []string
}

// Provider talks to one OpenID provider. It contacts it on first use.
type Provider struct {
	cfg config.OIDCConfig
	hc  *http.Client
	// post sends credentials: it must not replay them to a redirect target.
	post *http.Client
	now  func() time.Time

	mu        sync.Mutex // guards the caches and serialises their refresh
	meta      metadata
	metaAt    time.Time
	keys      []key
	keysURI   string
	keysAt    time.Time
	refetchAt time.Time
}

type metadata struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

// New returns a provider for cfg that sends its requests through hc.
func New(cfg config.OIDCConfig, hc *http.Client) *Provider {
	post := *hc
	post.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Provider{cfg: cfg, hc: hc, post: &post, now: time.Now}
}

// AuthURL returns the authorization endpoint URL that starts a login.
func (p *Provider) AuthURL(ctx context.Context, state, nonce, codeChallenge, redirectURL string) (string, error) {
	meta, err := p.discover(ctx)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(meta.AuthorizationEndpoint)
	if err != nil {
		return "", errors.New("oidc: discovery: invalid authorization endpoint")
	}
	scopes := p.cfg.Scopes
	if !slices.Contains(scopes, "openid") {
		scopes = append([]string{"openid"}, scopes...)
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", p.cfg.ClientID)
	q.Set("redirect_uri", redirectURL)
	q.Set("scope", strings.Join(scopes, " "))
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Exchange redeems code and returns the identity in the verified ID token,
// completed from the userinfo endpoint when the token leaves out the email,
// the username or needed groups. nonce is the one given to AuthURL.
func (p *Provider) Exchange(ctx context.Context, code, verifier, nonce, redirectURL string) (*Claims, error) {
	meta, err := p.discover(ctx)
	if err != nil {
		return nil, err
	}
	tokens, err := p.token(ctx, meta, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {redirectURL},
		"client_id":     {p.cfg.ClientID},
	})
	if err != nil {
		return nil, err
	}
	raw, err := p.verify(ctx, meta, tokens.IDToken, nonce)
	if err != nil {
		return nil, fmt.Errorf("oidc: ID token: %w", err)
	}
	c := &Claims{
		Issuer:            meta.Issuer,
		Subject:           raw.text("sub"),
		Email:             raw.text("email"),
		EmailVerified:     raw.flag("email_verified"),
		PreferredUsername: raw.text("preferred_username"),
		Name:              raw.text("name"),
		Picture:           raw.text("picture"),
		Groups:            raw.list(p.groupsClaim()),
	}
	needGroups := c.Groups == nil && len(p.cfg.AllowedGroups)+len(p.cfg.AdminGroups) > 0
	if (c.Email != "" && c.PreferredUsername != "" && !needGroups) ||
		meta.UserinfoEndpoint == "" || tokens.AccessToken == "" {
		return c, nil
	}
	var info claimSet
	if err := p.getJSON(ctx, meta.UserinfoEndpoint, tokens.AccessToken, &info); err != nil {
		return nil, fmt.Errorf("oidc: userinfo: %w", err)
	}
	if info.text("sub") != c.Subject {
		return nil, errors.New("oidc: userinfo: subject does not match the ID token")
	}
	switch email := info.text("email"); {
	case c.Email == "":
		c.Email, c.EmailVerified = email, info.flag("email_verified")
	case raw["email_verified"] == nil && strings.EqualFold(c.Email, email):
		c.EmailVerified = info.flag("email_verified")
	}
	if c.PreferredUsername == "" {
		c.PreferredUsername = info.text("preferred_username")
	}
	if c.Name == "" {
		c.Name = info.text("name")
	}
	if c.Picture == "" {
		c.Picture = info.text("picture")
	}
	if c.Groups == nil {
		c.Groups = info.list(p.groupsClaim())
	}
	return c, nil
}

func (p *Provider) groupsClaim() string {
	if p.cfg.GroupsClaim == "" {
		return "groups"
	}
	return p.cfg.GroupsClaim
}

// discover returns the provider metadata, cached for cacheTTL.
func (p *Provider) discover(ctx context.Context) (metadata, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.metaAt.IsZero() && p.now().Sub(p.metaAt) < cacheTTL {
		return p.meta, nil
	}
	issuer := strings.TrimSuffix(p.cfg.Issuer, "/")
	var m metadata
	if err := p.getJSON(ctx, issuer+"/.well-known/openid-configuration", "", &m); err != nil {
		return metadata{}, fmt.Errorf("oidc: discovery: %w", err)
	}
	// Only a trailing slash may differ; ID tokens must then match m.Issuer.
	if strings.TrimSuffix(m.Issuer, "/") != issuer {
		return metadata{}, fmt.Errorf("oidc: discovery: issuer %q does not match the configured issuer", m.Issuer)
	}
	for _, endpoint := range []string{m.AuthorizationEndpoint, m.TokenEndpoint, m.JWKSURI} {
		if !strings.HasPrefix(endpoint, "https://") && !strings.HasPrefix(endpoint, "http://") {
			return metadata{}, errors.New("oidc: discovery: document lacks a required endpoint")
		}
	}
	p.meta, p.metaAt = m, p.now()
	return m, nil
}

type tokenResponse struct {
	IDToken     string `json:"id_token"`
	AccessToken string `json:"access_token"`
	Error       string `json:"error"`
}

// token calls the token endpoint, authenticating in the body and, when that is
// refused with 401, with HTTP basic.
func (p *Provider) token(ctx context.Context, meta metadata, form url.Values) (tokenResponse, error) {
	secret := p.cfg.ClientSecret
	if secret != "" {
		form.Set("client_secret", secret)
	}
	status, t, err := p.postToken(ctx, meta.TokenEndpoint, form, false)
	if err == nil && status == http.StatusUnauthorized && secret != "" {
		form.Del("client_secret")
		status, t, err = p.postToken(ctx, meta.TokenEndpoint, form, true)
	}
	switch {
	case err != nil:
		return tokenResponse{}, fmt.Errorf("oidc: token request: %w", err)
	case status != http.StatusOK:
		return tokenResponse{}, fmt.Errorf("oidc: token request: HTTP %d%s", status, errorCode(t.Error))
	case t.IDToken == "":
		return tokenResponse{}, errors.New("oidc: token request: response has no ID token")
	}
	return t, nil
}

func (p *Provider) postToken(ctx context.Context, endpoint string, form url.Values, basic bool) (int, tokenResponse, error) {
	var t tokenResponse
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, t, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic {
		// RFC 6749 §2.3.1: both parts are form-encoded first.
		req.SetBasicAuth(url.QueryEscape(p.cfg.ClientID), url.QueryEscape(p.cfg.ClientSecret))
	}
	resp, err := p.post.Do(req)
	if err != nil {
		return 0, t, err
	}
	defer resp.Body.Close()
	err = decodeLimited(resp.Body, &t)
	if resp.StatusCode != http.StatusOK {
		err = nil // the status is the error; its body need not be JSON
	}
	return resp.StatusCode, t, err
}

// errorCode renders an OAuth error code, dropping anything that is not one so
// that a provider cannot echo request secrets into the log.
func errorCode(code string) string {
	if code == "" || len(code) > 64 || strings.Trim(code, "abcdefghijklmnopqrstuvwxyz_") != "" {
		return ""
	}
	return " (" + code + ")"
}

// getJSON decodes the document at endpoint, sending bearer when not empty.
func (p *Provider) getJSON(ctx context.Context, endpoint, bearer string, dst any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	hc := p.hc
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
		hc = p.post
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return decodeLimited(resp.Body, dst)
}

func decodeLimited(r io.Reader, dst any) error {
	b, err := io.ReadAll(io.LimitReader(r, maxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(b) > maxResponseBytes {
		return errors.New("response is larger than 1 MiB")
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return errors.New("response is not the expected JSON")
	}
	return nil
}
