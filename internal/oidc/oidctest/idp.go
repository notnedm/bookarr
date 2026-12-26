// Package oidctest is an in-process OpenID provider for tests.
package oidctest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Credentials of the one registered client.
const (
	ClientID     = "bookarr"
	ClientSecret = "s3cret/+="
)

var b64 = base64.RawURLEncoding

// IdP is a fake provider. Set its fields before the requests they affect.
type IdP struct {
	URL string // the issuer

	// Alg signs ID tokens (default RS256).
	Alg string
	// Claims are merged into every ID token; a nil value removes a claim.
	Claims map[string]any
	// Userinfo is served by the userinfo endpoint; when nil, the claims of the
	// last ID token are.
	Userinfo map[string]any
	// BasicOnly refuses client credentials in the token request body.
	BasicOnly bool

	mu          sync.Mutex
	t           testing.TB
	rsa         *rsa.PrivateKey
	ec256, e384 *ecdsa.PrivateKey
	kidSuffix   int
	grants      map[string]url.Values // code → authorization request
	issued      map[string]any        // claims of the last ID token
	keyFetches  int
	nextCode    int
}

// New starts a provider that stops with the test.
func New(t testing.TB) *IdP {
	t.Helper()
	p := &IdP{t: t, grants: map[string]url.Values{}}
	p.Rotate()
	var err error
	if p.ec256, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		t.Fatal(err)
	}
	if p.e384, err = ecdsa.GenerateKey(elliptic.P384(), rand.Reader); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]string{
			"issuer":                 p.URL,
			"authorization_endpoint": p.URL + "/authorize",
			"token_endpoint":         p.URL + "/token",
			"userinfo_endpoint":      p.URL + "/userinfo",
			"jwks_uri":               p.URL + "/jwks",
		})
	})
	mux.HandleFunc("GET /jwks", p.jwks)
	mux.HandleFunc("POST /token", p.token)
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer access-token" {
			reply(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
			return
		}
		info := p.Userinfo
		if info == nil {
			info = p.issued
		}
		reply(w, http.StatusOK, info)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	p.URL = srv.URL
	return p
}

// Rotate replaces the RSA signing key, under a new kid.
func (p *IdP) Rotate() {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		p.t.Fatal(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rsa = k
	p.kidSuffix++
}

// KeyFetches is the number of times the key set was served.
func (p *IdP) KeyFetches() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.keyFetches
}

// Authorize plays the user approving the authorization request at authURL and
// returns the code and state the provider would redirect back with.
func (p *IdP) Authorize(authURL string) (code, state string) {
	p.t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		p.t.Fatal(err)
	}
	q := u.Query()
	if u.Path != "/authorize" || q.Get("response_type") != "code" || q.Get("client_id") != ClientID ||
		q.Get("code_challenge_method") != "S256" || q.Get("state") == "" || q.Get("nonce") == "" {
		p.t.Fatalf("bad authorization request %s", authURL)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextCode++
	code = "code-" + strconv.Itoa(p.nextCode)
	p.grants[code] = q
	return code, q.Get("state")
}

// Sign returns a JWT of claims signed with alg. "none" and "HS256" produce the
// forgeries a verifier must refuse.
func (p *IdP) Sign(alg string, claims map[string]any) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sign(alg, claims)
}

func (p *IdP) kid(alg string) string {
	switch alg {
	case "ES256":
		return "ec256"
	case "ES384":
		return "ec384"
	}
	return "rsa-" + strconv.Itoa(p.kidSuffix)
}

func (p *IdP) sign(alg string, claims map[string]any) string {
	header, _ := json.Marshal(map[string]string{"alg": alg, "kid": p.kid(alg), "typ": "JWT"})
	body, err := json.Marshal(claims)
	if err != nil {
		p.t.Error(err)
	}
	signed := b64.EncodeToString(header) + "." + b64.EncodeToString(body)
	hash := map[string]crypto.Hash{"RS384": crypto.SHA384, "ES384": crypto.SHA384, "RS512": crypto.SHA512}[alg]
	var digest []byte
	switch hash {
	case crypto.SHA384:
		d := sha512.Sum384([]byte(signed))
		digest = d[:]
	case crypto.SHA512:
		d := sha512.Sum512([]byte(signed))
		digest = d[:]
	default:
		hash = crypto.SHA256
		d := sha256.Sum256([]byte(signed))
		digest = d[:]
	}
	var sig []byte
	switch alg {
	case "RS256", "RS384", "RS512":
		sig, err = rsa.SignPKCS1v15(rand.Reader, p.rsa, hash, digest)
	case "PS256":
		sig, err = rsa.SignPSS(rand.Reader, p.rsa, hash, digest, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
	case "ES256", "ES384":
		k := p.ec256
		if alg == "ES384" {
			k = p.e384
		}
		size := (k.Curve.Params().BitSize + 7) / 8
		var r, s *big.Int
		if r, s, err = ecdsa.Sign(rand.Reader, k, digest); err == nil {
			sig = append(r.FillBytes(make([]byte, size)), s.FillBytes(make([]byte, size))...)
		}
	case "HS256":
		sig = digest
	}
	if err != nil {
		p.t.Error(err)
	}
	return signed + "." + b64.EncodeToString(sig)
}

func (p *IdP) jwks(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keyFetches++
	ec := func(kid, crv string, k *ecdsa.PrivateKey) map[string]string {
		size := (k.Curve.Params().BitSize + 7) / 8
		return map[string]string{"kty": "EC", "use": "sig", "kid": kid, "crv": crv,
			"x": b64.EncodeToString(k.X.FillBytes(make([]byte, size))),
			"y": b64.EncodeToString(k.Y.FillBytes(make([]byte, size)))}
	}
	reply(w, http.StatusOK, map[string]any{"keys": []map[string]string{
		{"kty": "RSA", "use": "sig", "kid": p.kid("RS256"),
			"n": b64.EncodeToString(p.rsa.N.Bytes()),
			"e": b64.EncodeToString(big.NewInt(int64(p.rsa.E)).Bytes())},
		ec("ec256", "P-256", p.ec256),
		ec("ec384", "P-384", p.e384),
	}})
}

func (p *IdP) token(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fail := func(status int, code string) { reply(w, status, map[string]string{"error": code}) }
	id, secret := r.PostFormValue("client_id"), r.PostFormValue("client_secret")
	if user, pass, ok := r.BasicAuth(); ok {
		id, _ = url.QueryUnescape(user)
		secret, _ = url.QueryUnescape(pass)
	} else if p.BasicOnly {
		fail(http.StatusUnauthorized, "invalid_client")
		return
	}
	if id != ClientID || secret != ClientSecret {
		fail(http.StatusUnauthorized, "invalid_client")
		return
	}
	code := r.PostFormValue("code")
	grant, ok := p.grants[code]
	delete(p.grants, code)
	challenge := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
	if !ok || r.PostFormValue("grant_type") != "authorization_code" ||
		r.PostFormValue("redirect_uri") != grant.Get("redirect_uri") ||
		b64.EncodeToString(challenge[:]) != grant.Get("code_challenge") {
		fail(http.StatusBadRequest, "invalid_grant")
		return
	}
	now := time.Now().Unix()
	claims := map[string]any{
		"iss": p.URL, "aud": ClientID, "sub": "alice", "nonce": grant.Get("nonce"),
		"iat": now, "exp": now + 300,
		"preferred_username": "alice", "email": "alice@example.com", "email_verified": true,
	}
	for k, v := range p.Claims {
		if v == nil {
			delete(claims, k)
		} else {
			claims[k] = v
		}
	}
	alg := p.Alg
	if alg == "" {
		alg = "RS256"
	}
	p.issued = claims
	reply(w, http.StatusOK, map[string]string{
		"access_token": "access-token", "token_type": "Bearer", "id_token": p.sign(alg, claims),
	})
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
