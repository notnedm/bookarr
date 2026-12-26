package auth

import (
	"crypto/sha256"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	loginAttempts = 5
	loginWindow   = 15 * time.Minute
	loginEntries  = 4096 // bound on tracked username+IP pairs
)

// LoginLimiter allows five failed logins per username and IP in 15 minutes. It
// tracks a bounded number of pairs. The zero value is ready to use.
type LoginLimiter struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte][]time.Time // attempt times, oldest first
	now     func() time.Time                  // nil = time.Now
}

func loginKey(username, ip string) [sha256.Size]byte {
	return sha256.Sum256([]byte(strings.ToLower(username) + "\x00" + ip))
}

// Attempt registers a login attempt, counting it as a failure until Reset. When
// the pair has used up its attempts it returns false and how long to wait.
// Counting up front keeps parallel requests within the limit.
func (l *LoginLimiter) Attempt(username, ip string) (retryAfter time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.now != nil {
		now = l.now()
	}
	key := loginKey(username, ip)
	times, known := l.entries[key]
	times = slices.DeleteFunc(times, func(t time.Time) bool { return now.Sub(t) >= loginWindow })
	if len(times) >= loginAttempts {
		l.entries[key] = times
		return times[0].Add(loginWindow).Sub(now), false
	}
	if l.entries == nil {
		l.entries = map[[sha256.Size]byte][]time.Time{}
	}
	if !known && len(l.entries) >= loginEntries {
		l.evict(now)
	}
	l.entries[key] = append(times, now)
	return 0, true
}

// Reset forgets the attempts of a pair after a successful login.
func (l *LoginLimiter) Reset(username, ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, loginKey(username, ip))
}

// evict makes room: it drops expired pairs, or else the pair with the fewest
// attempts (oldest first), so spraying new names does not lift a lockout.
func (l *LoginLimiter) evict(now time.Time) {
	var victim [sha256.Size]byte
	var best []time.Time
	for key, times := range l.entries {
		last := times[len(times)-1]
		if now.Sub(last) >= loginWindow {
			delete(l.entries, key)
			continue
		}
		if best == nil || len(times) < len(best) || len(times) == len(best) && last.Before(best[len(best)-1]) {
			victim, best = key, times
		}
	}
	if len(l.entries) >= loginEntries {
		delete(l.entries, victim)
	}
}
