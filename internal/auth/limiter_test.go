package auth

import (
	"strconv"
	"testing"
	"time"
)

func TestLoginLimiter(t *testing.T) {
	clock := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	l := &LoginLimiter{now: func() time.Time { return clock }}
	attempt := func(user, ip string) (time.Duration, bool) { return l.Attempt(user, ip) }

	for i := range 5 {
		if _, ok := attempt("Ann", "1.1.1.1"); !ok {
			t.Fatalf("attempt %d refused", i+1)
		}
		clock = clock.Add(time.Minute)
	}
	if retry, ok := attempt("ann", "1.1.1.1"); ok || retry != 10*time.Minute {
		t.Fatalf("sixth attempt = %v, %v", retry, ok)
	}
	if _, ok := attempt("ann", "2.2.2.2"); !ok {
		t.Error("other IP locked out")
	}
	if _, ok := attempt("bob", "1.1.1.1"); !ok {
		t.Error("other user locked out")
	}

	// Spraying names stays bounded and does not lift the lockout.
	for i := range loginEntries + 100 {
		attempt("spray"+strconv.Itoa(i), "3.3.3.3")
	}
	if len(l.entries) > loginEntries {
		t.Errorf("%d entries", len(l.entries))
	}
	if _, ok := attempt("ann", "1.1.1.1"); ok {
		t.Error("lockout evicted")
	}

	clock = clock.Add(10 * time.Minute) // the first failure leaves the window
	if _, ok := attempt("ann", "1.1.1.1"); !ok {
		t.Error("still locked after the window")
	}
	l.Reset("ANN", "1.1.1.1")
	for range 5 {
		if _, ok := attempt("ann", "1.1.1.1"); !ok {
			t.Fatal("Reset did not clear the count")
		}
	}
}
