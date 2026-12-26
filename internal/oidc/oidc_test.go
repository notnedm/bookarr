package oidc

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/config"
	"github.com/notnedm/bookarr/internal/oidc/oidctest"
)

const (
	redirect = "https://books.example/api/v1/auth/oidc/callback"
	verifier = "0123456789012345678901234567890123456789012"
)

func newProvider(idp *oidctest.IdP) *Provider {
	return New(config.OIDCConfig{Issuer: idp.URL, ClientID: oidctest.ClientID, ClientSecret: oidctest.ClientSecret},
		http.DefaultClient)
}

// signIn runs one authorization and code exchange.
func signIn(t *testing.T, p *Provider, idp *oidctest.IdP) (*Claims, error) {
	t.Helper()
	sum := sha256.Sum256([]byte(verifier))
	u, err := p.AuthURL(context.Background(), "state", "nonce", base64.RawURLEncoding.EncodeToString(sum[:]), redirect)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := idp.Authorize(u)
	return p.Exchange(context.Background(), code, verifier, "nonce", redirect)
}

func TestExchangeAlgorithms(t *testing.T) {
	idp := oidctest.New(t)
	p := newProvider(idp)
	for _, alg := range []string{"RS256", "RS384", "RS512", "PS256", "ES256", "ES384"} {
		idp.Alg = alg
		c, err := signIn(t, p, idp)
		if err != nil {
			t.Fatalf("%s: %v", alg, err)
		}
		if c.Subject != "alice" || c.Issuer != idp.URL || c.Email != "alice@example.com" || !c.EmailVerified {
			t.Fatalf("%s: claims = %+v", alg, c)
		}
	}
	for _, alg := range []string{"none", "HS256"} {
		idp.Alg = alg
		if _, err := signIn(t, p, idp); err == nil {
			t.Errorf("%s token accepted", alg)
		}
	}
}

func TestClaimChecks(t *testing.T) {
	idp := oidctest.New(t)
	p := newProvider(idp)
	now := time.Now().Unix()
	for i, tc := range []struct {
		claims map[string]any
		ok     bool
	}{
		{map[string]any{"nonce": "other"}, false},
		{map[string]any{"nonce": nil}, false},
		{map[string]any{"aud": "someone-else"}, false},
		{map[string]any{"iss": idp.URL + "/other"}, false},
		{map[string]any{"exp": now - 600}, false},
		{map[string]any{"exp": nil}, false},
		{map[string]any{"exp": now - 60}, true}, // within the skew
		{map[string]any{"iat": now + 600}, false},
		{map[string]any{"sub": nil}, false},
		{map[string]any{"aud": []string{oidctest.ClientID, "api"}, "azp": "api"}, false},
		{map[string]any{"aud": []string{oidctest.ClientID, "api"}, "azp": oidctest.ClientID}, true},
	} {
		idp.Claims = tc.claims
		if _, err := signIn(t, p, idp); (err == nil) != tc.ok {
			t.Errorf("case %s %v: error = %v", strconv.Itoa(i), tc.claims, err)
		}
	}
}

func TestKeyRotation(t *testing.T) {
	idp := oidctest.New(t)
	p := newProvider(idp)
	now := time.Now()
	p.now = func() time.Time { return now }
	mustSignIn := func(ok bool, fetches int) {
		t.Helper()
		if _, err := signIn(t, p, idp); (err == nil) != ok {
			t.Fatalf("sign-in error = %v, want success %v", err, ok)
		}
		if got := idp.KeyFetches(); got != fetches {
			t.Fatalf("key fetches = %d, want %d", got, fetches)
		}
	}
	mustSignIn(true, 1)
	mustSignIn(true, 1)
	idp.Rotate()
	mustSignIn(true, 2) // unknown kid refetches
	idp.Rotate()
	mustSignIn(false, 2) // but not twice within a minute
	now = now.Add(refetchInterval)
	mustSignIn(true, 3)
}

func TestBasicAuthFallbackAndUserinfo(t *testing.T) {
	idp := oidctest.New(t)
	idp.BasicOnly = true
	idp.Claims = map[string]any{"email": nil, "email_verified": nil, "preferred_username": nil}
	idp.Userinfo = map[string]any{"sub": "alice", "email": "a@example.com", "email_verified": "true",
		"preferred_username": "al", "groups": "readers"}
	p := newProvider(idp)
	c, err := signIn(t, p, idp)
	if err != nil {
		t.Fatal(err)
	}
	if c.Email != "a@example.com" || !c.EmailVerified || c.PreferredUsername != "al" || !slices.Equal(c.Groups, []string{"readers"}) {
		t.Fatalf("claims = %+v", c)
	}
	idp.Userinfo["sub"] = "mallory"
	if _, err := signIn(t, p, idp); err == nil {
		t.Fatal("userinfo of another subject accepted")
	}
}

func TestStateStore(t *testing.T) {
	var s StateStore
	s.Put("a", "browser", Login{Next: "/x"})
	if _, ok := s.Take("a", "other"); ok {
		t.Fatal("state taken by another browser")
	}
	if l, ok := s.Take("a", "browser"); !ok || l.Next != "/x" {
		t.Fatalf("take = %+v %v", l, ok)
	}
	if _, ok := s.Take("a", "browser"); ok {
		t.Fatal("state used twice")
	}
	for i := range maxStates + 10 {
		s.Put(strconv.Itoa(i), "b", Login{})
	}
	if len(s.entries) != maxStates {
		t.Fatalf("%d entries, want %d", len(s.entries), maxStates)
	}
}
