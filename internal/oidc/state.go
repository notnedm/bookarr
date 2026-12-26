package oidc

import (
	"crypto/sha256"
	"crypto/subtle"
	"sync"
	"time"
)

const (
	// StateTTL is how long a started login may take.
	StateTTL  = 10 * time.Minute
	maxStates = 1000
)

// Login is what the server remembers about a login in flight.
type Login struct {
	Nonce       string
	Verifier    string // PKCE code verifier
	Next        string // where to send the browser afterwards
	RedirectURL string // redirect_uri sent to the provider
}

type stateEntry struct {
	login   Login
	binding [sha256.Size]byte // hash of the browser's cookie value
	expires time.Time
}

// StateStore is the bounded set of logins in flight, keyed by the state
// parameter and bound to the browser that started each. The zero value is
// ready to use.
type StateStore struct {
	mu      sync.Mutex
	entries map[string]stateEntry
}

// Put remembers login under state for the browser holding binding.
func (s *StateStore) Put(state, binding string, login Login) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]stateEntry)
	}
	if len(s.entries) >= maxStates {
		var oldest string
		var oldestExpires time.Time
		for k, e := range s.entries {
			switch {
			case !now.Before(e.expires):
				delete(s.entries, k)
			case oldestExpires.IsZero() || e.expires.Before(oldestExpires):
				oldest, oldestExpires = k, e.expires
			}
		}
		if len(s.entries) >= maxStates {
			delete(s.entries, oldest)
		}
	}
	s.entries[state] = stateEntry{login, sha256.Sum256([]byte(binding)), now.Add(StateTTL)}
}

// Take consumes the login stored under state. It fails, leaving the entry, when
// binding belongs to another browser.
func (s *StateStore) Take(state, binding string) (Login, bool) {
	sum := sha256.Sum256([]byte(binding))
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[state]
	if !ok || subtle.ConstantTimeCompare(sum[:], e.binding[:]) != 1 {
		return Login{}, false
	}
	delete(s.entries, state)
	return e.login, time.Now().Before(e.expires)
}
