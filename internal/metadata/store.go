package metadata

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"time"
)

// Store is the persistent second-level cache behind the in-memory one.
// Implementations must be safe for concurrent use; a failed Set may be ignored.
type Store interface {
	Get(ctx context.Context, key string) ([]byte, bool)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration)
}

// cacheClass is the namespace and lifetime of a cached provider response.
type cacheClass struct {
	name string
	ttl  time.Duration
}

var (
	// classWork covers work details and their cross-provider enrichment.
	classWork     = cacheClass{"get", 7 * 24 * time.Hour}
	classSeries   = cacheClass{"series", 7 * 24 * time.Hour}
	classAuthor   = cacheClass{"author", 7 * 24 * time.Hour}
	classSearch   = cacheClass{"search", 6 * time.Hour}
	classSubject  = cacheClass{"subject", 24 * time.Hour}
	classTrending = cacheClass{"trending", time.Hour}
)

// cacheVersion changes when stored values stop being readable.
const cacheVersion = "v1"

// SetStore adds the persistent cache; nil removes it.
func (s *Service) SetStore(st Store) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.store = st
}

// generation fingerprints a configuration. Entries are keyed by it, so changed
// provider settings never reuse old answers, also across restarts.
func generation(cfg Config) string {
	b, _ := json.Marshal(cfg) // strings and bools cannot fail
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// cacheKey identifies r. URL and credentials are hashed: they carry API keys.
func cacheKey(r request, gen string) string {
	h := sha256.New()
	for _, part := range []string{gen, r.url, string(r.body), r.auth} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return cacheVersion + ":" + r.class.name + ":" + hex.EncodeToString(h.Sum(nil))
}

// Stored values are prefixed with their expiry (Unix nanoseconds), so that
// promoting an entry to memory does not extend its life.
const expiryLen = 8

// lookup returns the cached body of key from memory, else from the store.
func (s *Service) lookup(ctx context.Context, st Store, key string) ([]byte, bool) {
	now := s.now()
	if data, ok := s.cache.get(key, now); ok {
		return data, true
	}
	if st == nil {
		return nil, false
	}
	v, ok := st.Get(ctx, key)
	if !ok || len(v) < expiryLen {
		return nil, false
	}
	expires := time.Unix(0, int64(binary.BigEndian.Uint64(v)))
	if !now.Before(expires) {
		return nil, false
	}
	s.cache.put(key, v[expiryLen:], expires)
	return v[expiryLen:], true
}

// remember caches a successful response in both levels.
func (s *Service) remember(ctx context.Context, st Store, key string, data []byte, ttl time.Duration) {
	expires := s.now().Add(ttl)
	s.cache.put(key, data, expires)
	if st == nil {
		return
	}
	v := make([]byte, expiryLen, expiryLen+len(data))
	binary.BigEndian.PutUint64(v, uint64(expires.UnixNano()))
	// The response is paid for; keep it even if the caller has gone away.
	st.Set(context.WithoutCancel(ctx), key, append(v, data...), ttl)
}
