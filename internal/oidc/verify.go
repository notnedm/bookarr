package oidc

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	_ "crypto/sha256" // registers SHA-256 for crypto.Hash
	_ "crypto/sha512" // registers SHA-384 and SHA-512
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"
)

const clockSkew = 2 * time.Minute

// algorithms are the accepted JWS algorithms: asymmetric only, so neither
// "none" nor an HMAC keyed with public material can pass.
var algorithms = map[string]struct {
	hash  crypto.Hash
	curve elliptic.Curve // nil for RSA
	pss   bool
}{
	"RS256": {hash: crypto.SHA256},
	"RS384": {hash: crypto.SHA384},
	"RS512": {hash: crypto.SHA512},
	"PS256": {hash: crypto.SHA256, pss: true},
	"ES256": {hash: crypto.SHA256, curve: elliptic.P256()},
	"ES384": {hash: crypto.SHA384, curve: elliptic.P384()},
}

// key is a signing key of the provider's JWK set.
type key struct {
	kid, alg string
	public   crypto.PublicKey // *rsa.PublicKey or *ecdsa.PublicKey
}

// fits reports whether k may verify a token signed with alg.
func (k key) fits(alg string) bool {
	if k.alg != "" && k.alg != alg {
		return false
	}
	curve := algorithms[alg].curve
	if pub, ok := k.public.(*ecdsa.PublicKey); ok {
		return pub.Curve == curve
	}
	return curve == nil
}

// claimSet is a decoded set of claims.
type claimSet map[string]json.RawMessage

func (c claimSet) text(name string) (s string) {
	if json.Unmarshal(c[name], &s) != nil {
		return ""
	}
	return s
}

// flag reads a boolean, which some providers send as a string.
func (c claimSet) flag(name string) bool {
	v := string(c[name])
	return v == "true" || v == `"true"`
}

// list reads a string or an array of strings; nil when the claim is absent or
// neither.
func (c claimSet) list(name string) []string {
	var many []string
	if json.Unmarshal(c[name], &many) == nil {
		return many
	}
	if one := c.text(name); one != "" {
		return []string{one}
	}
	return nil
}

func (c claimSet) instant(name string) (time.Time, bool) {
	var n *float64
	if json.Unmarshal(c[name], &n) != nil || n == nil || *n <= 0 || *n > math.MaxInt32*4 {
		return time.Time{}, false
	}
	return time.Unix(int64(*n), 0), true
}

// verify checks the signature and claims of a compact-serialised ID token.
func (p *Provider) verify(ctx context.Context, meta metadata, token, nonce string) (claimSet, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("not a signed JWT")
	}
	var header struct {
		Alg  string          `json:"alg"`
		Kid  string          `json:"kid"`
		Crit json.RawMessage `json:"crit"`
	}
	if err := decodeSegment(parts[0], &header); err != nil {
		return nil, errors.New("malformed header")
	}
	if _, ok := algorithms[header.Alg]; !ok {
		return nil, fmt.Errorf("unsupported algorithm %q", header.Alg)
	}
	if header.Crit != nil {
		return nil, errors.New("unsupported critical header")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errors.New("malformed signature")
	}
	keys, err := p.signingKeys(ctx, meta.JWKSURI, header.Kid, header.Alg)
	if err != nil {
		return nil, err
	}
	signed := token[:len(parts[0])+1+len(parts[1])]
	if !slices.ContainsFunc(keys, func(k key) bool { return checkSignature(k, header.Alg, signed, signature) }) {
		return nil, errors.New("signature verification failed")
	}

	var claims claimSet
	if err := decodeSegment(parts[1], &claims); err != nil {
		return nil, errors.New("malformed claims")
	}
	if claims.text("iss") != meta.Issuer {
		return nil, errors.New("wrong issuer")
	}
	audience := claims.list("aud")
	if !slices.Contains(audience, p.cfg.ClientID) {
		return nil, errors.New("wrong audience")
	}
	if azp := claims.text("azp"); len(audience) > 1 && azp != "" && azp != p.cfg.ClientID {
		return nil, errors.New("wrong authorized party")
	}
	now := p.now()
	if exp, ok := claims.instant("exp"); !ok || !now.Before(exp.Add(clockSkew)) {
		return nil, errors.New("expired")
	}
	if iat, ok := claims.instant("iat"); !ok || iat.After(now.Add(clockSkew)) {
		return nil, errors.New("issued in the future or without issue time")
	}
	if nbf, ok := claims.instant("nbf"); ok && nbf.After(now.Add(clockSkew)) {
		return nil, errors.New("not yet valid")
	}
	if nonce == "" || claims.text("nonce") != nonce {
		return nil, errors.New("wrong nonce")
	}
	if claims.text("sub") == "" {
		return nil, errors.New("no subject")
	}
	return claims, nil
}

func decodeSegment(segment string, dst any) error {
	b, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func checkSignature(k key, alg, signed string, signature []byte) bool {
	a := algorithms[alg]
	h := a.hash.New()
	h.Write([]byte(signed))
	digest := h.Sum(nil)
	switch pub := k.public.(type) {
	case *rsa.PublicKey:
		if a.pss {
			return rsa.VerifyPSS(pub, a.hash, digest, signature, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) == nil
		}
		return rsa.VerifyPKCS1v15(pub, a.hash, digest, signature) == nil
	case *ecdsa.PublicKey:
		// JWS carries r and s concatenated, each the size of the curve.
		size := (pub.Curve.Params().BitSize + 7) / 8
		if len(signature) != 2*size {
			return false
		}
		return ecdsa.Verify(pub, digest, new(big.Int).SetBytes(signature[:size]), new(big.Int).SetBytes(signature[size:]))
	}
	return false
}

// signingKeys returns the keys that may have signed a token with kid and alg.
// The set is cached for cacheTTL and, to follow key rotation, refetched for an
// unknown kid at most once per refetchInterval.
func (p *Provider) signingKeys(ctx context.Context, uri, kid, alg string) ([]key, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	match := func() (out []key) {
		for _, k := range p.keys {
			if (kid == "" || k.kid == kid) && k.fits(alg) {
				out = append(out, k)
			}
		}
		return out
	}
	if p.keys == nil || p.keysURI != uri || p.now().Sub(p.keysAt) >= cacheTTL {
		if err := p.fetchKeys(ctx, uri); err != nil {
			return nil, err
		}
	}
	found := match()
	if len(found) == 0 && p.now().Sub(p.refetchAt) >= refetchInterval {
		p.refetchAt = p.now()
		if err := p.fetchKeys(ctx, uri); err != nil {
			return nil, err
		}
		found = match()
	}
	if len(found) == 0 {
		return nil, errors.New("no matching signing key")
	}
	return found, nil
}

type jwk struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	Crv string `json:"crv"`
	N   string `json:"n"`
	E   string `json:"e"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

// fetchKeys replaces the cached key set. The caller holds p.mu.
func (p *Provider) fetchKeys(ctx context.Context, uri string) error {
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := p.getJSON(ctx, uri, "", &set); err != nil {
		return fmt.Errorf("signing keys: %w", err)
	}
	keys := make([]key, 0, len(set.Keys))
	for _, j := range set.Keys {
		if j.Use != "" && j.Use != "sig" {
			continue
		}
		// Keys of other types or with bad encodings are unusable, not fatal.
		if public := j.publicKey(); public != nil {
			keys = append(keys, key{kid: j.Kid, alg: j.Alg, public: public})
		}
	}
	p.keys, p.keysURI, p.keysAt = keys, uri, p.now()
	return nil
}

func (j jwk) publicKey() crypto.PublicKey {
	number := func(s string) *big.Int {
		b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
		if err != nil || len(b) == 0 {
			return nil
		}
		return new(big.Int).SetBytes(b)
	}
	switch j.Kty {
	case "RSA":
		n, e := number(j.N), number(j.E)
		if n == nil || e == nil || n.BitLen() < 2048 || e.BitLen() > 31 || e.Int64() < 3 {
			return nil
		}
		return &rsa.PublicKey{N: n, E: int(e.Int64())}
	case "EC":
		var curve elliptic.Curve
		switch j.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		default:
			return nil
		}
		x, y := number(j.X), number(j.Y)
		if x == nil || y == nil {
			return nil
		}
		// ecdsa.Verify rejects points that are not on the curve.
		return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}
	}
	return nil
}
