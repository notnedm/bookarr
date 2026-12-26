package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"
	"sync"
	"time"
)

// pinCookie binds a Plex PIN to the browser that created it: without it,
// anyone who learns or guesses a PIN id could collect the session once its
// owner has claimed it.
const (
	pinCookie = "bookarr_pin"
	pinTTL    = 10 * time.Minute
	maxPins   = 1000
)

type pinEntry struct {
	nonce   [sha256.Size]byte // hash of the cookie value
	expires time.Time
}

// pinStore is the bounded set of PINs waiting to be claimed. The zero value is
// ready to use.
type pinStore struct {
	mu   sync.Mutex
	pins map[int64]pinEntry
}

// add registers id and returns the nonce its checks must present.
func (p *pinStore) add(id int64) string {
	nonce := rand.Text()
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pins == nil {
		p.pins = make(map[int64]pinEntry)
	}
	if _, ok := p.pins[id]; !ok && len(p.pins) >= maxPins {
		var oldest int64
		var oldestExpires time.Time
		for k, e := range p.pins {
			switch {
			case !now.Before(e.expires):
				delete(p.pins, k)
			case oldestExpires.IsZero() || e.expires.Before(oldestExpires):
				oldest, oldestExpires = k, e.expires
			}
		}
		if len(p.pins) >= maxPins {
			delete(p.pins, oldest)
		}
	}
	p.pins[id] = pinEntry{sha256.Sum256([]byte(nonce)), now.Add(pinTTL)}
	return nonce
}

// matches reports whether nonce belongs to the unexpired PIN id.
func (p *pinStore) matches(id int64, nonce string) bool {
	sum := sha256.Sum256([]byte(nonce))
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.pins[id]
	return ok && time.Now().Before(e.expires) && subtle.ConstantTimeCompare(sum[:], e.nonce[:]) == 1
}

func (p *pinStore) remove(id int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.pins, id)
}

// setPinCookie stores nonce in the browser; "" clears the cookie.
func setPinCookie(w http.ResponseWriter, r *http.Request, nonce string) {
	c := &http.Cookie{
		Name:     pinCookie,
		Value:    nonce,
		Path:     "/",
		MaxAge:   int(pinTTL / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	}
	if nonce == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}
